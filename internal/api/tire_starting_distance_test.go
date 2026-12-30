package api

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
)

func TestTireStartingDistance(t *testing.T) {
	t.Parallel()
	h, _, member, _ := historyFixture(t)
	const zero = `{"name":"Track","starting_distance":0.00,"starting_distance_unit":"mi","starting_distance_source":"New at purchase"}`
	for _, invalid := range []string{
		strings.Replace(zero, "0.00", "null", 1),
		strings.Replace(zero, "0.00", "-0.0001", 1),
		strings.Replace(zero, "0.00", "0.00001", 1),
		strings.Replace(zero, "0.00", "10000000000", 1),
		strings.Replace(zero, "0.00", `"NaN"`, 1),
		strings.Replace(zero, "0.00", `"Infinity"`, 1),
		strings.Replace(zero, `"mi"`, "null", 1),
		strings.Replace(zero, `"mi"`, `"meters"`, 1),
		strings.Replace(zero, `"New at purchase"`, "null", 1),
		strings.Replace(zero, `"New at purchase"`, `" \t "`, 1),
	} {
		request(t, h, 422, "POST", tiresPath, member, workKey(1), invalid)
	}
	id := createdID(t, h, tiresPath, member, workKey(1), zero)
	path := tiresPath + "/" + id
	check := func(body string) string {
		t.Helper()
		rec := request(t, h, 200, "GET", path, member, "", "")
		list := request(t, h, 200, "GET", tiresPath, member, "", "")
		if strings.TrimSpace(rec.Body.String()) != body || !strings.Contains(list.Body.String(), body[1:]) {
			t.Fatal("tire or tire list lost distance precision, unit or source")
		}
		return rec.Header().Get("ETag")
	}
	tag := check(zero)
	checkMileage(t, h, member, id, "0.0000", false, false)
	const used = `{"name":"Track","starting_distance":123.450,"starting_distance_unit":"km","starting_distance_source":"Previous owner's log"}`
	request(t, h, 409, "POST", tiresPath, member, workKey(1), used)
	request(t, h, 204, "PUT", path, member, tag, used)
	next := check(used)
	checkMileage(t, h, member, id, "76.7083", false, false)
	request(t, h, 412, "PUT", path, member, tag, zero)
	request(t, h, 204, "PUT", path, member, next, `{"name":"Track"}`)
	checkMileage(t, h, member, id, "", true, false)
}

func TestTireStartingDistanceAcrossInstallations(t *testing.T) {
	t.Parallel()
	h, _, member, _ := historyFixture(t)
	a := makeAssembly(t, h, member, 1, "Track", "")
	path := tiresPath + "/" + a.tire
	tire := request(t, h, 200, "GET", path, member, "", "")
	withPrior := strings.TrimSuffix(strings.TrimSpace(tire.Body.String()), "}") +
		`,"starting_distance":100.0001,"starting_distance_unit":"mi","starting_distance_source":"Track log"}`
	request(t, h, 204, "PUT", path, member, tire.Header().Get("ETag"), withPrior)
	change := func(day int, reading, position string) {
		t.Helper()
		meter := ""
		if reading != "" {
			body := workVehicle + fmt.Sprintf(`"observed_on":"2026-01-%02d","reading":%s,"unit":"mi"}`, day, reading)
			meter = createdID(t, h, readingPath, member, workKey(100+day), body)
		}
		createdID(t, h, changesPath, member, workKey(10+day), wheelSwap(day, meter, position))
	}
	const remove = `{"position":"front","remove":true}`
	change(1, "5", a.fitted("front"))
	checkMileage(t, h, member, a.tire, "100.0001", true, true)
	change(2, "5.0001", remove)
	checkMileage(t, h, member, a.tire, "100.0002", false, false)
	// Separately rounding the starting distance and the first period gives 160.9348 km.
	if !strings.Contains(request(t, h, 200, "GET", mileagePath, member, "", "").Body.String(), `"known_km":160.9347`) {
		t.Fatal("rounded before combining prior and measured distance")
	}
	change(3, "20", a.fitted("front"))
	change(4, "30", remove)
	checkMileage(t, h, member, a.tire, "110.0002", false, false)
	change(5, "", a.fitted("front"))
	change(6, "40", remove)
	checkMileage(t, h, member, a.tire, "110.0002", true, false)
}

func TestTireStartingDistanceConstraints(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	app := dbtest.OpenPool(t, a.AppURL)
	if err := database.Migrate(ctx, app, fixtureLogger(t)); err != nil {
		t.Fatal(err)
	}
	owner := dbtest.OpenPool(t, a.OwnerURL)
	const insert = `INSERT INTO tires(name,starting_distance,starting_distance_unit,starting_distance_source)
        VALUES ('Example',$1::text::numeric,$2,$3)`
	for _, row := range [][]any{
		{nil, "mi", "Log"}, {"0", "mi", nil}, {"0", "mi", " "}, {"1", "m", "Log"},
		{"-1", "mi", "Log"}, {"10000000000", "km", "Log"}, {"0.00001", "mi", "Log"},
		{"NaN", "mi", "Log"}, {"Infinity", "mi", "Log"},
	} {
		_, err := owner.Exec(ctx, insert, row...)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
			t.Fatalf("expected a check constraint for %v, got %v", row, err)
		}
	}
	if _, err := owner.Exec(ctx, insert, "9999999999.9999", "km", "Log"); err != nil {
		t.Fatal(err)
	}
	var ok bool
	if err := app.QueryRow(ctx, `SELECT t.starting_distance=9999999999.9999 AND t.starting_distance_unit='km'
        AND t.starting_distance_source='Log' AND m.known_km=t.starting_distance AND NOT m.incomplete
        FROM tires t JOIN tire_mileage m ON m.tire_id=t.id`).Scan(&ok); err != nil || !ok {
		t.Fatalf("restricted login could not read the supported distance: %v", err)
	}
}
