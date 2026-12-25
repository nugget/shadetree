package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/store"
)

// A source can document a weekend before anyone identifies the car. Keep
// the same evidence as it gains a car, a trailer and a change of plans.
func TestSharedEvent(t *testing.T) {
	t.Parallel()
	h, db, viewer, writer := historyFixture(t)
	if _, err := db.Exec(t.Context(), "UPDATE users SET role='viewer' WHERE username='tech'"); err != nil {
		t.Fatal(err)
	}
	const plan = `{"kind":"track_day","name":"Club weekend","location":"Example Raceway","planned_start_on":"2099-01-01","planned_finish_on":"2099-01-02"`
	get := func(path string) string {
		t.Helper()
		return request(t, h, 200, "GET", path, viewer, "", "").Body.String()
	}
	request(t, h, 401, "GET", eventsPath, "", "", "")
	request(t, h, 400, "GET", eventsPath+"?offset=-1", viewer, "", "")
	request(t, h, 403, "POST", eventsPath, viewer, testKey, plan+"}")
	id := createdID(t, h, eventsPath, writer, testKey, plan+"}")
	path := eventsPath + "/" + id
	if !strings.Contains(get(eventsPath), id) || !strings.Contains(get(path), `"vehicles":[]`) || strings.Contains(get(fleetPath+"/"+carID+"/events"), id) {
		t.Fatal("plan must appear only in the fleet until a vehicle is known")
	}
	if !strings.Contains(get(path), `"location":"Example Raceway"`) {
		t.Fatal("lost the venue")
	}
	file := sendFile(t, h, 201, writer, workKey(10), "file", "schedule")
	link := createdID(t, h, attachmentPath, writer, workKey(11), `{"media_id":"`+file+`","event_id":"`+id+`"}`)
	mediaVehicle := func() string {
		t.Helper()
		return request(t, h, 200, "GET", mediaPath+"/"+file, viewer, "", "").Header().Get("X-Shadetree-Vehicle-ID")
	}
	request(t, h, 401, "GET", path+"/media-attachments", "", "", "")
	request(t, h, 404, "GET", eventsPath+"/"+testKey+"/media-attachments", viewer, "", "")
	if !strings.Contains(get(path+"/media-attachments"), link) || mediaVehicle() != "" || strings.Contains(get(attachmentList), link) {
		t.Fatal("unassigned event evidence must be available at fleet level")
	}
	trailer := createdID(t, h, fleetPath, writer, workKey(12), `{"display_name":"Trailer","vehicle_type":"trailer"}`)
	const car = `{"vehicle_id":"` + carID + `","planned":true,"notes":"Check pads"}`
	tow := `{"vehicle_id":"` + trailer + `","planned":true}`
	lineup := func(rows ...string) string { return plan + `,"vehicles":[` + strings.Join(rows, ",") + "]}" }
	tag := workTag(t, h, path, writer)
	request(t, h, 204, "PUT", path, writer, tag, lineup(car))
	if mediaVehicle() != carID {
		t.Fatal("expected a single vehicle for the file")
	}
	request(t, h, 412, "PUT", path, writer, tag, lineup(tow))
	request(t, h, 204, "PUT", path, writer, workTag(t, h, path, writer), lineup(tow, car))
	if mediaVehicle() != "" {
		t.Fatal("shared file selected one vehicle")
	}
	for _, v := range []string{carID, trailer} {
		base := fleetPath + "/" + v
		history := get(base + "/events")
		if strings.Count(history, id) != 1 || !strings.Contains(history, carID) || !strings.Contains(history, trailer) ||
			strings.Count(get(base+"/media-attachments"), link) != 1 || !strings.Contains(get(base+"/activity"), file) {
			t.Fatal("incomplete shared history")
		}
	}
	if !strings.Contains(get(path), car) || strings.Count(get(eventsPath), id) != 1 {
		t.Fatal("lost participant details or duplicated the fleet event")
	}
	// Preparation remains tied to the original car even if it stays home.
	note := createdID(t, h, logbookPath, writer, workKey(13), dayNote+`,"event_id":"`+id+`","body":"Inspected pads"}`)
	tag = workTag(t, h, path, writer)
	request(t, h, 422, "PUT", path, writer, tag, lineup(tow))
	if workTag(t, h, path, writer) != tag {
		t.Fatal("partial edit on failed removal")
	}
	absent := strings.Replace(car, `"planned":true`, `"planned":true,"attended":false`, 1)
	request(t, h, 204, "PUT", path, writer, tag, lineup(absent))
	if mediaVehicle() != carID || strings.Contains(get(fleetPath+"/"+trailer+"/events"), id) || !strings.Contains(get(path), absent) || !strings.Contains(get(logbookPath+"/"+note), id) {
		t.Fatal("lost preparation or kept the removed trailer")
	}
	activity := get(activityPath)
	if !strings.Contains(activity, `"detail":"Planned · track_day"`) || strings.Contains(activity, "Example Raceway") {
		t.Fatal("vehicle activity should summarize the event dates and kind")
	}
	request(t, h, 422, "POST", logbookPath, writer, workKey(14), strings.Replace(dayNote, carID, trailer, 1)+`,"event_id":"`+id+`"}`)
	request(t, h, 204, "PUT", path, writer, workTag(t, h, path, writer), lineup(absent, tow))
	if mediaVehicle() != "" || strings.Count(get(fleetPath+"/"+trailer+"/media-attachments"), link) != 1 {
		t.Fatal("relink lost or duplicated evidence")
	}
	if again := createdID(t, h, eventsPath, writer, testKey, plan+"}"); again != id {
		t.Fatal("retry lost the original plan")
	}
}

func TestEventVehicleReadings(t *testing.T) {
	t.Parallel()
	h, _, member, admin := adminFixture(t)
	add := func(i int, path, body string) string {
		t.Helper()
		return createdID(t, h, path, member, workKey(i), body)
	}
	one := add(1, readingPath, standalone)
	two := add(2, readingPath, strings.Replace(standalone, carID, otherID, 1))
	first := add(3, fillPath, minimalFill+"}")
	second := add(4, fillPath, strings.Replace(minimalFill, carID, otherID, 1)+"}")
	const details = `{"name":"Track test","kind":"track_day","started_on":"2026-01-01","finished_on":"2026-01-01","vehicles":[`
	car := `{"vehicle_id":"` + carID + `","attended":true,"odometer_readings":[{"odometer_reading_id":"` + one + `","role":"start"}]}`
	other := `{"vehicle_id":"` + otherID + `","planned":false,"attended":true,"odometer_readings":[{"odometer_reading_id":"` + two + `","role":"finish"}]}`
	body := details + other + "," + car + "]}"
	for _, bad := range []string{details + car + "," + car + "]}", strings.Replace(body, two, one, 1), strings.Replace(body, carID, testKey, 1)} {
		request(t, h, 422, "POST", eventsPath, member, workKey(5), bad)
	}
	id := add(5, eventsPath, body)
	path := eventsPath + "/" + id
	read := func(url string) string {
		t.Helper()
		return request(t, h, 200, "GET", url, member, "", "").Body.String()
	}
	data := read(path)
	if !strings.Contains(data, other) || !strings.Contains(data, car) || strings.Index(data, car) > strings.Index(data, other) {
		t.Fatal("participants must be ordered by vehicle with independent checkpoints")
	}
	tag := workTag(t, h, path, member)
	request(t, h, 204, "PUT", path, member, tag, data)
	if workTag(t, h, path, member) != tag {
		t.Fatal("unchanged replacement changed tag")
	}
	for _, pair := range []struct{ vehicle, reading string }{{carID, one}, {otherID, two}} {
		var result store.ActivityPage
		if err := json.Unmarshal([]byte(read(fleetPath+"/"+pair.vehicle+"/activity")), &result); err != nil {
			t.Fatal(err)
		}
		seen := 0
		for _, row := range result.Activity {
			if row.Kind == "event" && row.ID.String() == id && row.ReadingID != nil && row.ReadingID.String() == pair.reading {
				seen++
			}
			if row.Kind == "odometer" {
				t.Fatal("duplicated a same-day reading")
			}
		}
		if seen != 1 {
			t.Fatal("missing vehicle checkpoint on shared event")
		}
	}
	fills := read(path + "/fuel-fills")
	if strings.Count(fills, first) != 1 || strings.Count(fills, second) != 1 {
		t.Fatal("expected both vehicles' purchases")
	}
	// Plans and confirmed absences never claim fuel from an overlapping trip.
	for _, flags := range []string{`"planned":true`, `"planned":true,"attended":false`} {
		replacement := details + car + `,{"vehicle_id":"` + otherID + `",` + flags + `}]}`
		request(t, h, 204, "PUT", path, member, tag, replacement)
		tag = workTag(t, h, path, member)
		if strings.Contains(read(path+"/fuel-fills"), second) {
			t.Fatal("matched fuel from a vehicle without attendance")
		}
	}
	request(t, h, 204, "PUT", path, member, tag, details+"]}")
	for _, meter := range []string{one, two} {
		url := readingPath + "/" + meter
		request(t, h, 204, "DELETE", url, admin, workTag(t, h, url, admin), "")
	}
	request(t, h, 422, "PUT", path, member, workTag(t, h, path, member), body)
	request(t, h, 204, "DELETE", path, admin, workTag(t, h, path, admin), "")
	if strings.Contains(read(eventsPath), id) {
		t.Fatal("withdrawn event in fleet list")
	}
}

func TestFleetEventPages(t *testing.T) {
	t.Parallel()
	h, db, user, _ := historyFixture(t)
	const path = eventsPath + "?offset=50"
	if _, err := db.Exec(t.Context(), `INSERT INTO events (kind,name,planned_start_on)
        SELECT 'track_day','Day '||n,DATE '2099-01-01'+n FROM generate_series(1,51) n`); err != nil {
		t.Fatal(err)
	}
	page := func(url string) eventsResponse {
		t.Helper()
		var p eventsResponse
		if err := json.Unmarshal(request(t, h, 200, "GET", url, user, "", "").Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	start, end := page(eventsPath), page(path)
	if len(start.Events) != 50 || start.NextOffset == nil || *start.NextOffset != 50 || start.Events[0].Name != "Day 51" ||
		len(end.Events) != 1 || end.NextOffset != nil || end.Events[0].Name != "Day 1" {
		t.Fatal("lost fleet plans across pages")
	}
}

// The trip can include an HPDE without the support vehicle driving on track.
// Measurements belong to a particular event and vehicle even on shared dates.
func TestTripWithTrackDay(t *testing.T) {
	t.Parallel()
	h, _, member, admin := adminFixture(t)
	const road = `{"kind":"road_trip","name":"Weekend","started_on":"2026-01-01","finished_on":"2026-01-04","vehicles":[
        {"vehicle_id":"` + carID + `","attended":true},{"vehicle_id":"` + otherID + `","attended":true}]}`
	const track = eventVehicle + `"kind":"track_day","name":"HPDE","started_on":"2026-01-02","finished_on":"2026-01-03"}`
	tripID := createdID(t, h, eventsPath, member, workKey(1), road)
	trackID := createdID(t, h, eventsPath, member, workKey(2), track)
	trackURL := eventsPath + "/" + trackID
	metric := createdID(t, h, metricsPath, member, workKey(3), quantity)
	sample := sampleDay + `"event_id":"` + trackID + `","readings":[{"metric_id":"` + metric + `","value":10,"unit":"ppm"}]}`
	request(t, h, 422, "POST", setsPath, member, workKey(4), strings.Replace(sample, carID, otherID, 1))
	set := createdID(t, h, setsPath, member, workKey(4), sample)
	data, _ := readSet(t, h, setsPath+"/"+set, member)
	if data.EventID == nil || data.EventID.String() != trackID || data.VehicleID.String() != carID {
		t.Fatal("lost the specific event or vehicle")
	}
	tag := workTag(t, h, trackURL, member)
	request(t, h, 422, "PUT", trackURL, member, tag, strings.Replace(track, carID, otherID, 1))
	tripURL := eventsPath + "/" + tripID
	request(t, h, 204, "DELETE", tripURL, admin, workTag(t, h, tripURL, admin), "")
	if tag != workTag(t, h, trackURL, member) {
		t.Fatal("withdrawing a trip affected an overlapping event")
	}
}
