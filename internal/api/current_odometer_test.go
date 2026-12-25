package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/store"
)

// A single archive drives all three readers. Add evidence out of order
// and withdraw it just as an operator correcting an import would.
func TestCurrentOdometer(t *testing.T) {
	t.Parallel()
	h, db, member, admin := adminFixture(t)
	if _, err := db.Exec(t.Context(), "UPDATE vehicles SET retired_on=NULL WHERE id=$1", carID); err != nil {
		t.Fatal(err)
	}
	add := func(key int, path, body string) string {
		t.Helper()
		return createdID(t, h, path, member, workKey(key), body)
	}
	a := makeAssembly(t, h, member, 1, "Street", "")
	start := wheelMeter(t, h, member, 1, 1000)
	add(4, changesPath, wheelSwap(1, start, a.fitted("left_front")))
	service := add(5, servicesPath, `{"name":"Inspection"}`)
	rule := add(6, schedulesPath, workVehicle+`"service_id":"`+service+`","source":"owner","enabled":true,
		"distance_unit":"mi","schedule_kind":"one_time","first_distance":45214}`)

	check := func(want int64, status string) {
		t.Helper()
		var view store.Overview
		if err := json.Unmarshal(request(t, h, 200, "GET", overviewPath, member, "", "").Body.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		r := fleetReminders(t, h, member)[rule]
		if r.Status != status {
			t.Fatalf("reminder status %q, want %q", r.Status, status)
		}
		for name, value := range map[string]*pgtype.Numeric{"overview": view.Reading, "reminder": r.Reading} {
			if value == nil && status == "unknown" {
				continue
			}
			if value == nil || status == "unknown" {
				t.Fatalf("%s reading %v, want status %s", name, value, status)
			}
			got, err := value.Int64Value()
			if err != nil || !got.Valid || got.Int64 != want {
				t.Fatalf("%s reading %v, want %d mi: %v", name, got, want, err)
			}
		}
		miles := ""
		if status != "unknown" {
			miles = fmt.Sprintf("%d.0000", want-1000)
		}
		checkMileage(t, h, member, a.tire, miles, status == "unknown", true)
	}

	// A duplicate installation reading alone cannot establish mileage.
	add(7, readingPath, workVehicle+`"observed_on":"2026-01-01","reading":1000,"unit":"mi"}`)
	checkMileage(t, h, member, a.tire, "", true, true)
	wheelMeter(t, h, member, 2, 2000)
	// Existing archives can contain dates that new entries now reject.
	if _, err := db.Exec(t.Context(), `INSERT INTO odometer_readings(vehicle_id,observed_on,reading,unit)
		VALUES ($1,'2062-01-01',2100,'mi')`, carID); err != nil {
		t.Fatal(err)
	}
	check(2000, "upcoming")
	// Neither a newer reconstruction nor a synthetic finish on the same
	// day can displace the observed meter or serve as ordering evidence.
	add(30, readingPath, workVehicle+`"observed_on":"2026-01-05","reading":85000,"unit":"mi","origin":"synthetic","observed_at":"2026-01-05T12:00:00Z"}`)
	check(2000, "upcoming")
	add(9, readingPath, workVehicle+`"observed_on":"2026-01-02","reading":2000,"unit":"mi"}`)
	check(2000, "upcoming")

	out := wheelMeter(t, h, member, 3, 45214)
	in := add(10, readingPath, workVehicle+`"observed_on":"2026-01-03","reading":45210,"unit":"mi"}`)
	check(45214, "due")
	syntheticFinish := add(31, readingPath, workVehicle+`"observed_on":"2026-01-03","reading":45220,"unit":"mi","origin":"synthetic"}`)
	add(32, eventsPath, strings.Replace(tripPlan, `}]`, eventBoundaries(out, syntheticFinish)+`}]`, 1)+"}")
	check(45214, "due")
	links := `,"odometer_in_id":"` + in + `","odometer_out_id":"` + out + `"}`
	job := workPath + "/" + add(11, workPath, simpleVisit+`,"started_on":"2026-01-03","completed_on":"2026-01-03"`+links)
	check(45214, "due")
	// Correct the checkout below the intake. Explicit order wins over
	// magnitude until the visit itself is withdrawn.
	path := readingPath + "/" + out
	request(t, h, 204, "PUT", path, member, workTag(t, h, path, member),
		workVehicle+`"observed_on":"2026-01-03","reading":45200,"unit":"mi"}`)
	check(45200, "upcoming")
	request(t, h, 204, "DELETE", job, admin, workTag(t, h, job, admin), "")
	check(45210, "upcoming")
	add(12, eventsPath, strings.Replace(tripPlan, `}]`, eventBoundaries(in, out)+`}]`, 1)+`,"started_on":"2026-01-03","finished_on":"2026-01-03"}`)
	check(45200, "upcoming")

	// A time does not put a third reading after the event's checkout.
	add(13, readingPath, workVehicle+`"observed_on":"2026-01-03","observed_at":"2026-01-03T15:00:00Z","reading":45230,"unit":"mi"}`)
	check(0, "unknown")
	add(14, readingPath, workVehicle+`"observed_on":"2026-01-04","observed_at":"2026-01-04T12:30:00-06:00","reading":45250,"unit":"mi"}`)
	add(15, readingPath, workVehicle+`"observed_on":"2026-01-04","observed_at":"2026-01-04T18:00:00Z","reading":45280,"unit":"mi"}`)
	check(45250, "overdue")
	add(16, readingPath, workVehicle+`"observed_on":"2026-01-04","observed_at":"2026-01-04T18:30:00Z","reading":45260,"unit":"mi"}`)
	check(0, "unknown")

	// A number alone cannot settle a tie across units.
	wheelMeter(t, h, member, 5, 45270)
	add(17, readingPath, workVehicle+`"observed_on":"2026-01-05","reading":72860,"unit":"km"}`)
	check(0, "unknown")

	// Crossing the date line puts the later instant on the earlier local
	// day. Only that instant competes with the date-only observation.
	checkout := add(18, readingPath, workVehicle+`"observed_on":"2026-01-07","observed_at":"2026-01-07T00:30:00+14:00","reading":45300,"unit":"mi"}`)
	add(19, readingPath, workVehicle+`"observed_on":"2026-01-06","observed_at":"2026-01-06T23:00:00-12:00","reading":45400,"unit":"mi"}`)
	check(45400, "overdue")

	// The visit puts intake before checkout, which precedes the later
	// instant even though the calendar says January 7 at the shop.
	intake := wheelMeter(t, h, member, 7, 45290)
	check(45290, "overdue")
	add(20, workPath, simpleVisit+`,"started_on":"2026-01-07","completed_on":"2026-01-07",`+
		`"odometer_in_id":"`+intake+`","odometer_out_id":"`+checkout+`"}`)
	check(45400, "overdue")
	wheelMeter(t, h, member, 6, 45350)
	check(0, "unknown")

	// A date-only checkout can settle a same-day tie. Once the same
	// instant is also reported on January 9, a January 8 checkout cannot
	// settle the conflict between the two timed observations.
	arrival := add(21, readingPath, workVehicle+`"observed_on":"2026-01-08","observed_at":"2026-01-08T13:00:00Z","reading":45500,"unit":"mi"}`)
	departure := wheelMeter(t, h, member, 8, 45600)
	add(22, eventsPath, strings.Replace(tripPlan, `}]`, eventBoundaries(arrival, departure)+`}]`, 1)+
		`,"started_on":"2026-01-08","finished_on":"2026-01-08"}`)
	check(45600, "overdue")
	add(23, readingPath, workVehicle+`"observed_on":"2026-01-09","observed_at":"2026-01-09T03:00:00+14:00","reading":45700,"unit":"mi"}`)
	check(0, "unknown")
}
