package api

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestWheelMileageBounds(t *testing.T) {
	t.Parallel()
	h, _, member, _ := adminFixture(t)
	a := makeAssembly(t, h, member, 1, "Street", "")
	start := wheelMeter(t, h, member, 1, 100)
	end := wheelMeter(t, h, member, 2, 110)
	install := func(day int) string { return wheelSwap(day, start, a.fitted("left_front")) }
	change := changesPath + "/" + createdID(t, h, changesPath, member, workKey(5), install(3))
	replace := func(path, body string) {
		t.Helper()
		request(t, h, 204, "PUT", path, member, workTag(t, h, path, member), body)
	}
	check := func(installed, measured bool) {
		t.Helper()
		var page installationsResponse
		if err := json.Unmarshal(request(t, h, 200, "GET", installationsPath, member, "", "").Body.Bytes(), &page); err != nil || len(page.Installations) != 1 {
			t.Fatalf("expected one installation: %v", err)
		}
		entry := page.Installations[0]
		if entry.FromReadingID == nil || entry.FromReadingID.String() != start || entry.ThroughReadingID == nil || entry.ThroughReadingID.String() != end {
			t.Fatal("lost the linked readings")
		}
		if (entry.DistanceKM != nil) != measured {
			t.Fatalf("expected measured=%v, got %v", measured, entry.DistanceKM)
		}
		miles := ""
		if measured {
			miles = "10.0000"
		}
		checkMileage(t, h, member, a.tire, miles, !measured, installed)
	}

	// Both readings predate installation. A later observation alone cannot
	// repair an installation reading that is still outside the period.
	check(true, false)
	last := readingPath + "/" + end
	replace(last, workVehicle+`"observed_on":"2026-01-04","reading":110,"unit":"mi"}`)
	check(true, false)
	replace(change, install(1))
	check(true, true)
	remove := wheelSwap(3, end, `{"position":"left_front","remove":true}`)
	removal := changesPath + "/" + createdID(t, h, changesPath, member, workKey(6), remove)
	check(false, false)
	replace(last, workVehicle+`"observed_on":"2026-01-03","observed_at":"2026-01-03T13:00:00Z","reading":110,"unit":"mi"}`)
	check(false, true)
	replace(removal, withSwapTime(remove, "2026-01-03T12:00:00Z"))
	check(false, false)
	replace(removal, withSwapTime(remove, "2026-01-03T13:00:00Z"))
	check(false, true)
	// When one reading is date-only, still check the other reading
	// against both timed boundaries on the same day.
	replace(change, withSwapTime(install(1), "2026-01-01T12:00:00Z"))
	replace(last, workVehicle+`"observed_on":"2026-01-01","observed_at":"2026-01-01T11:00:00Z","reading":110,"unit":"mi"}`)
	check(false, false)
	replace(last, workVehicle+`"observed_on":"2026-01-03","reading":110,"unit":"mi"}`)
	replace(readingPath+"/"+start, workVehicle+`"observed_on":"2026-01-03","observed_at":"2026-01-03T14:00:00Z","reading":100,"unit":"mi"}`)
	check(false, false)
	replace(readingPath+"/"+start, workVehicle+`"observed_on":"2026-01-01","observed_at":"2026-01-01T11:59:59Z","reading":100,"unit":"mi"}`)
	check(false, false)
	replace(readingPath+"/"+start, workVehicle+`"observed_on":"2026-01-01","observed_at":"2026-01-01T12:00:00Z","reading":100,"unit":"mi"}`)
	check(false, true)
}

func withSwapTime(body, at string) string {
	return strings.Replace(body, `"performed_on":`, `"performed_at":"`+at+`","performed_on":`, 1)
}

func TestWheelTransferTimes(t *testing.T) {
	t.Parallel()
	h, _, member, _ := adminFixture(t)
	a := makeAssembly(t, h, member, 1, "Street", "")
	createdID(t, h, changesPath, member, workKey(4), wheelSwap(1, "", a.fitted("left_front")))
	remove := wheelSwap(2, "", `{"position":"left_front","remove":true}`)
	atSix := withSwapTime(remove, "2026-01-02T18:00:00Z")
	old := changesPath + "/" + createdID(t, h, changesPath, member, workKey(5), atSix)
	install := strings.Replace(wheelSwap(2, "", a.fitted("left_front")), carID, otherID, 1)
	early := withSwapTime(install, "2026-01-02T09:00:00Z")
	request(t, h, 422, "POST", changesPath, member, workKey(6), early)
	checkMileage(t, h, member, a.tire, "", true, false)
	// Equal instants are a valid handoff, even with different offsets.
	next := changesPath + "/" + createdID(t, h, changesPath, member, workKey(6), withSwapTime(install, "2026-01-02T12:00:00-06:00"))
	tag := workTag(t, h, old, member)
	request(t, h, 422, "PUT", old, member, tag, withSwapTime(remove, "2026-01-02T18:00:01Z"))
	request(t, h, 422, "PUT", next, member, workTag(t, h, next, member), early)
	// When one endpoint has only a day, the same-day transfer stays possible.
	request(t, h, 204, "PUT", old, member, tag, remove)
	request(t, h, 204, "PUT", next, member, workTag(t, h, next, member), early)
	request(t, h, 422, "PUT", old, member, workTag(t, h, old, member), atSix)
}

func TestCorrectSwapAfterTransfer(t *testing.T) {
	t.Parallel()
	h, _, member, admin := adminFixture(t)
	outgoing := makeAssembly(t, h, member, 1, "Street", "")
	wrong := makeAssembly(t, h, member, 4, "Track", "")
	right := makeAssembly(t, h, member, 7, "Rain", "")
	rear := makeAssembly(t, h, member, 13, "Rear", "")
	start := wheelMeter(t, h, member, 1, 100)
	end := wheelMeter(t, h, member, 2, 150)
	createdID(t, h, changesPath, member, workKey(10), wheelSwap(1, start, outgoing.fitted("left_front"), rear.fitted("left_rear")))
	path := changesPath + "/" + createdID(t, h, changesPath, member, workKey(11), wheelSwap(2, end, wrong.fitted("left_front"), `{"position":"left_rear","remove":true}`))
	checkMileage(t, h, member, rear.tire, "50.0000", false, false)
	second := strings.Replace(wheelSwap(3, "", outgoing.fitted("right_front")), carID, otherID, 1)
	createdID(t, h, changesPath, member, workKey(12), second)
	// Correct the incoming front wheel and drop the mistaken rear
	// removal. Only the rear wheel should return to its old position.
	request(t, h, 204, "PUT", path, member, workTag(t, h, path, member), wheelSwap(2, end, right.fitted("left_front")))
	checkMileage(t, h, member, rear.tire, "50.0000", false, true)
	checkMileage(t, h, member, outgoing.tire, "50.0000", true, true)
	checkMileage(t, h, member, wrong.tire, "", true, false)
	checkMileage(t, h, member, right.tire, "", true, true)

	// An explicit removal still closes the same outgoing period. Omitting
	// that position or withdrawing the swap would actually bring it back.
	empty := wheelSwap(2, end, `{"position":"left_front","remove":true}`)
	request(t, h, 204, "PUT", path, member, workTag(t, h, path, member), empty)
	tag := workTag(t, h, path, member)
	request(t, h, 422, "PUT", path, member, tag, wheelSwap(2, end, right.fitted("right_rear")))
	request(t, h, 422, "DELETE", path, admin, tag, "")
	checkMileage(t, h, member, outgoing.tire, "50.0000", true, true)
	checkMileage(t, h, member, right.tire, "", true, false)
}
