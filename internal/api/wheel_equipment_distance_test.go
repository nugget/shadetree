package api

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/store"
)

func equippedRim(t *testing.T, wheels []store.EquippedWheel, id string) store.EquippedWheel {
	t.Helper()
	for _, w := range wheels {
		if w.WheelID.String() == id {
			return w
		}
	}
	t.Fatal("missing wheel")
	return store.EquippedWheel{}
}

func wheelNumber(t *testing.T, n *pgtype.Numeric) string {
	t.Helper()
	if n == nil {
		return ""
	}
	value, err := n.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	return string(value)
}

func checkRimDistance(t *testing.T, w store.EquippedWheel, miles, km string, incomplete bool) {
	t.Helper()
	mi, metric := wheelNumber(t, w.WheelKnownMiles), wheelNumber(t, w.WheelKnownKM)
	if mi != miles || metric != km || w.WheelIncomplete != incomplete {
		t.Fatalf("rim distance %q mi, %q km, incomplete %t, want %q mi, %q km, incomplete %t",
			mi, metric, w.WheelIncomplete, miles, km, incomplete)
	}
}

func TestWheelEquipmentContinuousFit(t *testing.T) {
	t.Parallel()
	h, _, member, _ := historyFixture(t)
	set := createdID(t, h, wheelSetsPath, member, workKey(1), workVehicle+`"name":"Road"}`)
	a := makeAssembly(t, h, member, 2, "A", set)
	b := makeAssembly(t, h, member, 5, "B", set)
	spare := makeAssembly(t, h, member, 8, "Spare", "")
	swap := func(day, miles int, positions ...string) string {
		t.Helper()
		reading := wheelMeter(t, h, member, day, miles)
		return createdID(t, h, changesPath, member, workKey(10+day), wheelSwap(day, reading, positions...))
	}
	start := swap(1, 0, a.fitted("front"), b.fitted("rear"))
	rotation := swap(2, 25, b.fitted("front"), a.fitted("rear"))
	_, version := equipmentState(t, h, member)
	replace := fmt.Sprintf(`{"action":"replace","performed_on":"2026-01-03","reading":50,"unit":"mi",
		"items":[{"wheel_id":%q,"tire_name":"Used","starting_distance":700,
		"starting_distance_unit":"mi","starting_distance_source":"Track log"}]}`, a.wheel)
	submitEquipment(t, h, member, version, 13, 204, replace)
	wheelMeter(t, h, member, 4, 100)
	rows, _ := equipmentState(t, h, member)
	if len(rows) != 2 {
		t.Fatalf("got %d wheels after rotation and replacement", len(rows))
	}
	for _, w := range rows {
		if w.FittedChangeID == nil || w.FittedChangeID.String() != start || w.FittedSince == nil ||
			w.FittedSince.Time.Format(time.DateOnly) != "2026-01-01" || wheelNumber(t, w.FittedReading) != "0.0000" ||
			w.FittedUnit == nil || *w.FittedUnit != "mi" {
			t.Fatal("rotation or tire replacement changed when the rim went on")
		}
		checkRimDistance(t, w, "100.0000", "160.9344", false)
	}
	w := equippedRim(t, rows, a.wheel)
	if w.InstalledOn == nil || w.InstalledOn.Time.Format(time.DateOnly) != "2026-01-03" ||
		wheelNumber(t, w.Reading) != "50.0000" || w.TireMountingID == nil || wheelNumber(t, w.KnownMiles) != "750.0000" {
		t.Fatal("replacement lost the current installation or its tire's separate distance")
	}
	a.mount = w.TireMountingID.String()
	if id := equippedRim(t, rows, b.wheel).InstalledChangeID; id == nil || id.String() != rotation {
		t.Fatal("partial replacement changed the other rim's installation")
	}
	swap(5, 150, spare.fitted("rear"))
	rows, _ = equipmentState(t, h, member)
	w = equippedRim(t, rows, a.wheel)
	checkRimDistance(t, w, "150.0000", "241.4016", false)
	if w.FittedChangeID != nil || w.FittedSince != nil || w.FittedReading != nil || w.FittedUnit != nil {
		t.Fatal("stored rim still appears fitted")
	}
	back := swap(7, 220, a.fitted("rear"))
	wheelMeter(t, h, member, 8, 250)
	rows, _ = equipmentState(t, h, member)
	w = equippedRim(t, rows, a.wheel)
	if w.FittedChangeID == nil || w.FittedChangeID.String() != back || w.FittedSince == nil ||
		w.FittedSince.Time.Format(time.DateOnly) != "2026-01-07" || wheelNumber(t, w.FittedReading) != "220.0000" {
		t.Fatal("return from storage did not start a new fitting")
	}
	checkRimDistance(t, w, "180.0000", "289.6819", false)
	checkRimDistance(t, equippedRim(t, rows, b.wheel), "250.0000", "402.3360", false)
}

func TestWheelEquipmentWithoutKnownTires(t *testing.T) {
	t.Parallel()
	h, _, member, _ := historyFixture(t)
	set := createdID(t, h, wheelSetsPath, member, workKey(1), workVehicle+`"name":"Road"}`)
	id := createdID(t, h, wheelsPath, member, workKey(2), `{"name":"A","wheel_set_id":"`+set+`"}`)
	const remove = `{"position":"front","remove":true}`
	install := `{"position":"front","wheel_id":"` + id + `"}`
	get := func() store.EquippedWheel {
		t.Helper()
		rows, _ := equipmentState(t, h, member)
		return equippedRim(t, rows, id)
	}
	checkRimDistance(t, get(), "", "", true)
	meter := wheelMeter(t, h, member, 1, 5)
	createdID(t, h, changesPath, member, workKey(3), wheelSwap(1, meter, install))
	createdID(t, h, changesPath, member, workKey(4), wheelSwap(1, meter, remove))
	checkRimDistance(t, get(), "0.0000", "0.0000", false)
	back := createdID(t, h, changesPath, member, workKey(5), wheelSwap(1, meter, install))
	w := get()
	if w.FittedChangeID == nil || w.FittedChangeID.String() != back {
		t.Fatal("same-day storage linked separate fittings")
	}
	checkRimDistance(t, w, "0.0000", "0.0000", true)

	// Two periods of 0.0001 mi round to 0.0003 km in total, 0.0004 if rounded separately.
	change := func(day int, vehicle, reading, origin, position string) {
		t.Helper()
		body := fmt.Sprintf(`{"vehicle_id":%q,"observed_on":"2026-01-%02d","unit":"mi","reading":%s,"origin":%q}`, vehicle, day, reading, origin)
		meter := createdID(t, h, readingPath, member, workKey(10+day), body)
		createdID(t, h, changesPath, member, workKey(20+day), strings.Replace(wheelSwap(day, meter, position), carID, vehicle, 1))
	}
	change(2, carID, "5.0001", "observed", remove)
	change(3, otherID, "10", "reported", install)
	w = get()
	if !w.Elsewhere || w.FittedChangeID != nil || w.FittedSince != nil || w.FittedReading != nil || w.FittedUnit != nil {
		t.Fatal("the other vehicle's fitting appeared here")
	}
	change(4, otherID, "10.0001", "reported", remove)
	checkRimDistance(t, get(), "0.0002", "0.0003", false)
	change(5, carID, "15", "synthetic", install)
	w = get()
	if w.FittedSince == nil || w.FittedReading != nil || w.FittedUnit != nil {
		t.Fatal("expected the recorded date without a synthetic reading")
	}
	change(6, carID, "50", "observed", remove)
	checkRimDistance(t, get(), "0.0002", "0.0003", true)
}
