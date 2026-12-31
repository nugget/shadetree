package api

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestVehicleInitialWheelSet(t *testing.T) {
	t.Parallel()
	h, db, member, _ := adminFixture(t)
	ctx := t.Context()
	const profile = `{"display_name":"Example"}`
	id := createdID(t, h, fleetPath, member, testKey, profile)
	if got := createdID(t, h, fleetPath, member, testKey, profile); got != id {
		t.Fatal("retry returned a different vehicle")
	}
	var ok bool
	err := db.QueryRow(ctx, `SELECT count(*)=1 AND bool_and(s.name='Road wheels' AND s.description IS NULL
		AND s.acquired_on IS NULL AND s.added_by=v.added_by AND w.id IS NULL)
		FROM vehicles v JOIN wheel_sets s ON s.vehicle_id=v.id LEFT JOIN wheels w ON w.wheel_set_id=s.id
		WHERE v.id=$1`, id).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("expected a single attributed set with no inferred layout: %v", err)
	}
	for i, positions := range [][]string{
		{"front", "rear"},
		{"left_front", "right_front", "left_rear", "right_rear"},
		{"left_front", "right_front", "left_rear_inner", "left_rear_outer", "right_rear_inner", "right_rear_outer"},
		{"front", "rear", "sidecar"},
	} {
		key := workKey(i + 2)
		body := `{"display_name":"Example","initial_wheel_set":{"name":"Factory wheels","description":"Orange OEM",` +
			`"acquired_on":"2018-01-02","positions":["` + strings.Join(positions, `","`) + `"]}}`
		id := createdID(t, h, fleetPath, member, key, body)
		if got := createdID(t, h, fleetPath, member, key, body); got != id {
			t.Fatal("retry returned a different vehicle")
		}
		request(t, h, 409, "POST", fleetPath, member, key, strings.Replace(body, "Orange", "Red", 1))
		path := fleetPath + "/" + id
		resp := request(t, h, 200, "GET", path, member, "", "")
		if strings.TrimSpace(resp.Body.String()) != profile {
			t.Fatal("initial set leaked into the editable profile")
		}
		request(t, h, 400, "PUT", path, member, resp.Header().Get("ETag"), body)
		var rims []string
		err := db.QueryRow(ctx, `SELECT count(DISTINCT s.id)=1
			AND bool_and(s.name='Factory wheels' AND s.description='Orange OEM' AND s.acquired_on='2018-01-02'
				AND s.added_by=v.added_by AND w.added_by=v.added_by AND i.id IS NULL AND m.id IS NULL),
			array_agg(w.name || '/' || w.preferred_position ORDER BY w.name)
			FROM vehicles v JOIN wheel_sets s ON s.vehicle_id=v.id LEFT JOIN wheels w ON w.wheel_set_id=s.id
			LEFT JOIN wheel_installations i ON i.wheel_id=w.id LEFT JOIN tire_mountings m ON m.wheel_id=w.id
			WHERE v.id=$1`, id).Scan(&ok, &rims)
		var want []string
		for j, position := range positions {
			want = append(want, fmt.Sprintf("Wheel %d/%s", j+1, position))
		}
		if err != nil || !ok || !slices.Equal(rims, want) {
			t.Fatalf("initial set valid = %t, rims = %v, want %v, error %v", ok, rims, want, err)
		}
	}
}

func TestVehicleInitialWheelSetRollback(t *testing.T) {
	t.Parallel()
	h, db, member, _ := adminFixture(t)
	const start = `{"display_name":"New vehicle","initial_wheel_set":`
	for _, set := range []string{
		`{"name":" "}`,
		`{"name":"Stock","positions":["front","front"]}`,
		`{"name":"Stock","positions":["Front"]}`,
		`{"name":"Stock","acquired_on":"9999-12-31"}`,
		// PostgreSQL rejects the set after the profile insert.
		`{"name":"Stock","description":"invalid\u0000"}`,
	} {
		request(t, h, 422, "POST", fleetPath, member, testKey, start+set+"}")
	}
	var count int
	err := db.QueryRow(t.Context(), "SELECT count(*) FROM vehicles WHERE display_name='New vehicle'").Scan(&count)
	if err != nil || count != 0 {
		t.Fatalf("expected no partial vehicles, got %d, error %v", count, err)
	}
	createdID(t, h, fleetPath, member, testKey, start+`{"name":"Stock"}}`)
}

func TestVehicleReactivationWheelSet(t *testing.T) {
	t.Parallel()
	h, db, member, _ := adminFixture(t)
	for i, active := range []string{`{"display_name":"Returning"}`, `{"display_name":"Returning","retired_on":"9999-01-01"}`} {
		id := createdID(t, h, fleetPath, member, workKey(i+1), `{"display_name":"Returning","retired_on":"2020-01-01"}`)
		path := fleetPath + "/" + id
		var setID string
		if err := db.QueryRow(t.Context(), "SELECT id::text FROM wheel_sets WHERE vehicle_id=$1", id).Scan(&setID); err != nil {
			t.Fatal(err)
		}
		setPath := wheelSetsPath + "/" + setID
		sold := `{"vehicle_id":"` + id + `","name":"Original","disposed_on":"2020-01-01","disposition":"sold"}`
		tag := workTag(t, h, path, member)
		request(t, h, 204, "PUT", setPath, member, workTag(t, h, setPath, member), sold)
		request(t, h, 204, "PUT", path, member, tag, `{"display_name":"Returning","retired_on":"2021-01-01"}`)
		var count int
		err := db.QueryRow(t.Context(), "SELECT count(*) FROM wheel_sets WHERE vehicle_id=$1", id).Scan(&count)
		if err != nil || count != 1 {
			t.Fatalf("retirement edit created equipment: %v", err)
		}
		request(t, h, 204, "PUT", path, member, workTag(t, h, path, member), active)
		var ok bool
		err = db.QueryRow(t.Context(), `SELECT count(*)=2
			AND count(*) FILTER (WHERE id=$2 AND disposed_on='2020-01-01' AND disposition='sold')=1
			AND count(*) FILTER (WHERE id<>$2 AND name='Road wheels' AND deleted IS NULL AND disposed_on IS NULL)=1
			FROM wheel_sets WHERE vehicle_id=$1`, id, setID).Scan(&ok)
		if err != nil || !ok {
			t.Fatalf("reactivation lost the sale or failed to create a new set: %v", err)
		}
	}
}
