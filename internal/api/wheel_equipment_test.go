package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/store"
)

const equipmentPath = fleetPath + "/" + carID + "/wheel-equipment"

func equipmentState(t *testing.T, h http.Handler, token string) ([]store.EquippedWheel, string) {
	t.Helper()
	rec := request(t, h, 200, "GET", equipmentPath, token, "", "")
	var state store.WheelEquipment
	if err := json.Unmarshal(rec.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	version := rec.Header().Get("ETag")
	if version == "" || state.Wheels == nil {
		t.Fatal("missing snapshot or version")
	}
	return state.Wheels, version
}

func submitEquipment(t *testing.T, h http.Handler, token, tag string, key, status int, body string) {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), "POST", equipmentPath, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Idempotency-Key", workKey(key))
	if tag != "" {
		r.Header.Set("If-Match", tag)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != status {
		t.Fatalf("equipment %d returned %d, want %d: %s", key, rec.Code, status, rec.Body)
	}
}

func TestWholeWheelSets(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		positions []string
	}{
		{"bike", []string{"front", "rear"}},
		{"car", []string{"left_front", "right_front", "left_rear", "right_rear"}},
		{"dually", []string{"left_front", "right_front", "left_rear_inner", "left_rear_outer", "right_rear_inner", "right_rear_outer"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _, member, _ := adminFixture(t)
			n := len(tc.positions)
			var road, winter []string
			for i, p := range tc.positions {
				road = append(road, fmt.Sprintf(`{"wheel_name":"Road %d","position":%q,"tire_name":"Road tire","wheel_size":"17x6","tire_size":"Example"}`, i, p))
				winter = append(winter, fmt.Sprintf(`{"wheel_name":"Winter %d","tire_name":"Snow"}`, i))
			}
			create := `{"action":"create","set_name":"Road","performed_on":"2026-01-01","reading":0,"unit":"mi","items":[` + strings.Join(road, ",") + "]}"
			stored := `{"action":"create","set_name":"Winter","items":[` + strings.Join(winter, ",") + "]}"
			_, initial := equipmentState(t, h, member)
			submitEquipment(t, h, member, "", 1, 428, create)
			submitEquipment(t, h, member, initial, 1, 204, create)
			submitEquipment(t, h, member, initial, 2, 412, stored)
			submitEquipment(t, h, member, initial, 1, 409, stored)
			_, tag := equipmentState(t, h, member)
			submitEquipment(t, h, member, tag, 2, 204, stored)
			submitEquipment(t, h, member, initial, 1, 204, create)
			rows, tag := equipmentState(t, h, member)
			if len(rows) != 2*n {
				t.Fatalf("got %d wheels", len(rows))
			}
			var incoming, back []string
			for i, p := range tc.positions {
				a, b := rows[i], rows[n+i]
				if *a.Position != p || a.Reading == nil || *a.WheelSize != "17x6" || b.Position != nil || b.TireMountingID == nil {
					t.Fatal("incorrect stored or fitted assembly")
				}
				incoming = append(incoming, fmt.Sprintf(`{"wheel_id":%q,"position":%q}`, b.WheelID.String(), p))
				back = append(back, fmt.Sprintf(`{"wheel_id":%q,"position":%q}`, a.WheelID.String(), p))
			}
			swap := func(day int, parts []string) string {
				return fmt.Sprintf(`{"action":"install","performed_on":"2026-01-0%d","reading":%d,"unit":"mi","items":[%s]}`, day, 100*(day-1), strings.Join(parts, ","))
			}
			submitEquipment(t, h, member, tag, 3, 422, swap(2, incoming[1:]))
			submitEquipment(t, h, member, tag, 3, 204, swap(2, incoming))
			next, tag := equipmentState(t, h, member)
			if next[0].Position != nil || *next[0].LastPosition != tc.positions[0] || *next[0].TireMountingID != *rows[0].TireMountingID {
				t.Fatal("storage lost the mounting or last position")
			}
			submitEquipment(t, h, member, tag, 4, 204, swap(3, back))
			changes := activityPage(t, h, member, "?kind=wheels").Activity
			if len(changes) != 3 || changes[0].Heading != "Road" || changes[1].Heading != "Winter" || changes[2].Heading != "Road" {
				t.Fatal("wheel history lost the incoming set for a swap")
			}
			wheelMeter(t, h, member, 4, 300)
			for i := range n {
				checkMileage(t, h, member, rows[i].TireID.String(), "200.0000", false, true)
				checkMileage(t, h, member, rows[n+i].TireID.String(), "100.0000", false, false)
			}
			before, tag := equipmentState(t, h, member)
			replace := fmt.Sprintf(`{"action":"replace","performed_on":"2026-01-05","reading":400,"unit":"mi","retire":true,"items":[{"wheel_id":%q,"tire_name":"New tire"}]}`, rows[0].WheelID.String())
			submitEquipment(t, h, member, tag, 5, 204, replace)
			changed, _ := equipmentState(t, h, member)
			if *changed[0].TireID == *rows[0].TireID || *changed[1].InstalledChangeID != *before[1].InstalledChangeID {
				t.Fatal("replacement affected the wrong positions")
			}
			checkMileage(t, h, member, rows[0].TireID.String(), "300.0000", false, false)
			if !strings.Contains(request(t, h, 200, "GET", tiresPath+"/"+rows[0].TireID.String(), member, "", "").Body.String(), "retired_on") {
				t.Fatal("old tire was not retired")
			}
		})
	}
}

func TestWheelStorageAndRollback(t *testing.T) {
	t.Parallel()
	h, db, member, _ := adminFixture(t)
	_, tag := equipmentState(t, h, member)
	request(t, h, 401, "GET", equipmentPath, "", "", "")
	request(t, h, 404, "GET", fleetPath+"/"+workKey(88)+"/wheel-equipment", member, "", "")
	create := `{"action":"create","set_name":"Rain","items":[{"wheel_name":"A"},{"wheel_name":"B"}]}`
	// A failure after creating the set, wheels, reading and checkpoint must undo all of them.
	invalid := `{"action":"create","set_name":"Rain","performed_on":"2026-01-01","mounted_on":"2026-01-02","reading":100,"unit":"km","items":[{"wheel_name":"A","tire_name":"Rain","position":"front"}]}`
	submitEquipment(t, h, member, tag, 1, 422, invalid)
	var total int
	if err := db.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM wheel_sets)+(SELECT count(*) FROM tires)+(SELECT count(*) FROM odometer_readings)+(SELECT count(*) FROM wheel_changes)`).Scan(&total); err != nil || total != 0 {
		t.Fatalf("rollback left %d records, %v", total, err)
	}
	submitEquipment(t, h, member, tag, 1, 204, create)
	rims, tag := equipmentState(t, h, member)
	if len(rims) != 2 || rims[0].TireID != nil {
		t.Fatal("unexpected mounting")
	}
	ids := []any{rims[0].WheelID.String(), rims[1].WheelID.String()}
	mount := fmt.Sprintf(`{"action":"mount","mounted_on":"2026-01-01","items":[{"wheel_id":%q,"tire_name":"Rain"},{"wheel_id":%q,"tire_name":"Rain"}]}`, ids...)
	submitEquipment(t, h, member, tag, 2, 204, mount)
	mounted, tag := equipmentState(t, h, member)
	install := fmt.Sprintf(`{"action":"install","performed_on":"2026-01-02","items":[{"wheel_id":%q,"position":"front"},{"wheel_id":%q,"position":"rear"}]}`, ids...)
	submitEquipment(t, h, member, tag, 3, 204, install)
	_, tag = equipmentState(t, h, member)
	remove := fmt.Sprintf(`{"action":"remove","performed_on":"2026-01-03","items":[{"wheel_id":%q},{"wheel_id":%q}]}`, ids...)
	dismount := strings.Replace(remove, "remove", "dismount", 1)
	submitEquipment(t, h, member, tag, 4, 422, dismount)
	submitEquipment(t, h, member, tag, 4, 204, remove)
	_, tag = equipmentState(t, h, member)
	submitEquipment(t, h, member, tag, 5, 204, dismount)
	bare, _ := equipmentState(t, h, member)
	if bare[0].TireID != nil || bare[1].TireID != nil {
		t.Fatal("current mountings after dismount")
	}
	checkMileage(t, h, member, mounted[0].TireID.String(), "", true, false)
}

func TestWheelEquipmentScope(t *testing.T) {
	t.Parallel()
	h, _, member, _ := adminFixture(t)
	set := createdID(t, h, wheelSetsPath, member, workKey(1), workVehicle+`"name":"Street"}`)
	a := makeAssembly(t, h, member, 2, "A", set)
	b := makeAssembly(t, h, member, 5, "B", set)
	spare := makeAssembly(t, h, member, 8, "Spare", "")
	unrelated := makeAssembly(t, h, member, 11, "Other", "")
	createdID(t, h, changesPath, member, workKey(14), wheelSwap(1, "", a.fitted("front"), spare.fitted("rear")))
	rows, previous := equipmentState(t, h, member)
	if len(rows) != 3 || *rows[2].Position != "rear" || rows[2].WheelSetID != nil {
		t.Fatal("missing spare or unrelated wheel in snapshot")
	}
	createdID(t, h, changesPath, member, workKey(15), strings.Replace(wheelSwap(1, "", b.fitted("rear")), carID, otherID, 1))
	rows, version := equipmentState(t, h, member)
	if !rows[1].Elsewhere || rows[1].Position != nil || version == previous {
		t.Fatal("missed wheel in use on another vehicle")
	}
	for _, id := range []string{b.wheel, unrelated.wheel, a.wheel} {
		body := fmt.Sprintf(`{"action":"dismount","performed_on":"2026-01-03","items":[{"wheel_id":%q}]}`, id)
		submitEquipment(t, h, member, version, 16, 422, body)
	}
	replace := fmt.Sprintf(`{"action":"replace","performed_on":"2026-01-03","items":[{"wheel_id":%q,"tire_name":"New"}]}`, a.wheel)
	submitEquipment(t, h, member, previous, 16, 412, replace)
	submitEquipment(t, h, member, version, 16, 204, replace)
}

func TestWheelEquipmentValidation(t *testing.T) {
	t.Parallel()
	h, _, member, _ := adminFixture(t)
	_, version := equipmentState(t, h, member)
	for _, op := range []string{
		`{"action":"create","set_name":"Street","items":[]}`,
		`{"action":"create","set_name":"Street","items":[{"wheel_name":"A","position":"Front"}]}`,
		`{"action":"create","set_name":"Street","performed_on":"2026-01-01","items":[{"wheel_name":"A","position":"front"},{"wheel_name":"B","position":"front"}]}`,
		`{"action":"create","set_name":"Street","items":[{"wheel_name":"A","tire_name":"Race"},{"wheel_name":"B"}]}`,
		`{"action":"create","set_name":"Street","items":[{"wheel_name":"A"}],"reading":0,"unit":"mi"}`,
		`{"action":"create","set_name":"Street","items":[{"wheel_name":"A","tire_name":"Race"}],"mounted_on":"2999-01-01"}`,
		`{"action":"create","set_name":"Street","performed_on":"2026-01-01","items":[{"wheel_name":"A","position":"front"}],"reading":-1,"unit":"mi"}`,
		`{"action":"install","performed_on":"2026-01-01","items":[{"position":"front"}]}`,
		`{"action":"mount","items":[{"wheel_id":"00000000-0000-0000-0000-000000000091","tire_name":"Test"}],"retire":true}`,
	} {
		submitEquipment(t, h, member, version, 1, 422, op)
	}
}
