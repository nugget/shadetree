package api

import (
	"encoding/json"
	"strings"
	"testing"
)

const (
	eventsPath   = "/api/v1/events"
	logbookPath  = "/api/v1/logbook-entries"
	eventVehicle = `{"vehicles":[{"vehicle_id":"` + carID + `"}],`
	tripPlan     = eventVehicle + `"name":"Winter tour","kind":"road_trip","planned_start_on":"2026-01-01","planned_finish_on":"2026-01-02"`
	trackPlan    = eventVehicle + `"name":"Club day","kind":"track_day","planned_start_on":"2026-01-15"}`
	dayNote      = workVehicle + `"occurred_on":"2026-01-02"`
	moveHistory  = `{"vehicle_id":"` + otherID + `"}`
)

func eventBoundaries(start, finish string) string {
	return `,"odometer_readings":[{"odometer_reading_id":"` + start + `","role":"start"},{"odometer_reading_id":"` + finish + `","role":"finish"}]`
}

func TestEventDatesAndFills(t *testing.T) {
	t.Parallel()
	h, db, member, admin := adminFixture(t)
	first := createdID(t, h, readingPath, member, workKey(1), standalone)
	last := createdID(t, h, readingPath, member, workKey(2), workVehicle+`"observed_on":"2026-01-04","reading":200,"unit":"mi"}`)
	checkpoints := eventBoundaries(first, last)
	for i, day := range []string{"01", "02", "04", "05"} {
		createdID(t, h, fillPath, member, workKey(i+3), strings.Replace(minimalFill, "01-01", "01-"+day, 1)+`,"cost":42.50}`)
	}
	createdID(t, h, fillPath, member, workKey(7), strings.NewReplacer(carID, otherID, "01-01", "01-02").Replace(minimalFill)+"}")
	id := createdID(t, h, eventsPath, member, workKey(8), tripPlan+"}")
	path := eventsPath + "/" + id
	fills := func(suffix string, days ...string) {
		t.Helper()
		res := request(t, h, 200, "GET", path+"/fuel-fills"+suffix, member, "", "")
		var list fillsResponse
		if err := json.Unmarshal(res.Body.Bytes(), &list); err != nil || len(list.Fills) != len(days) || list.NextOffset != nil {
			t.Fatalf("expected %d matching fills, got %s, %v", len(days), res.Body, err)
		}
		for i, f := range list.Fills {
			if f.FilledOn.Time.Format("2006-01-02") != "2026-01-"+days[i] || f.VehicleID.String() != carID || f.UnitPrice == nil {
				t.Fatalf("wrong fill for day %s", days[i])
			}
		}
	}
	fills("")
	started := tripPlan + `,"started_on":"2026-01-02"`
	request(t, h, 204, "PUT", path, member, workTag(t, h, path, member), started+"}")
	fills("")
	completed := strings.Replace(started, `}]`, checkpoints+`}]`, 1) + `,"finished_on":"2026-01-04","notes":"Extra day"}`
	request(t, h, 204, "PUT", path, admin, workTag(t, h, path, member), completed)
	fills("", "04", "02")
	fills("?offset=1", "02")
	fills("?offset=2")
	var ok bool
	err := db.QueryRow(t.Context(), `SELECT kind='road_trip' AND name='Winter tour' AND planned_start_on='2026-01-01'
        AND planned_finish_on='2026-01-02' AND started_on='2026-01-02' AND finished_on='2026-01-04' AND e.notes='Extra day'
        AND i.odometer_reading_id=$2 AND o.odometer_reading_id=$3 AND e.added_by<>e.changed_by
        FROM events e JOIN event_odometer_readings i ON i.event_id=e.id AND i.role='start'
        JOIN event_odometer_readings o ON o.event_id=e.id AND o.role='finish' WHERE e.id=$1`, id, first, last).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("event fields or attribution changed: %v", err)
	}
	for _, meter := range []string{first, last} {
		url := readingPath + "/" + meter
		request(t, h, 422, "DELETE", url, admin, workTag(t, h, url, admin), "")
	}
	tag := workTag(t, h, path, member)
	request(t, h, 422, "PUT", path, member, tag, `{"kind":"road_trip","name":"Winter tour"}`)
	request(t, h, 422, "PUT", path, member, tag, strings.Replace(completed, carID, otherID, 1))
	request(t, h, 204, "PUT", path, member, tag, strings.Replace(completed, "01-04", "01-02", 1))
	fills("", "02")
	request(t, h, 412, "DELETE", path, admin, tag, "")
	request(t, h, 204, "DELETE", path, admin, workTag(t, h, path, admin), "")
	request(t, h, 404, "GET", path+"/fuel-fills", member, "", "")
	if id != createdID(t, h, eventsPath, member, workKey(8), tripPlan+"}") {
		t.Fatal("withdrawal lost event receipt")
	}
	if strings.Count(request(t, h, 200, "GET", fillList, member, "", "").Body.String(), "filled_on") != 4 {
		t.Fatal("event altered fuel history")
	}
	request(t, h, 204, "DELETE", readingPath+"/"+last, admin, workTag(t, h, readingPath+"/"+last, admin), "")
}

func TestTrackFollowUp(t *testing.T) {
	t.Parallel()
	h, db, member, admin := adminFixture(t)
	id := createdID(t, h, eventsPath, member, workKey(1), trackPlan)
	path := eventsPath + "/" + id
	link := `"event_id":"` + id + `",`
	report := workVehicle + link + `"event_phase":"pre","summary":"Check pads","due_on":"2026-01-12"`
	pre := createdID(t, h, squawkPath, member, workKey(2), report+"}")
	preURL := squawkPath + "/" + pre
	preTag := workTag(t, h, preURL, member)
	request(t, h, 422, "PATCH", preURL, member, preTag, `{"kind":"reassignment","notes":"Move","vehicle_id":"`+otherID+`"}`)
	finished := eventVehicle + `"name":"Club day","kind":"track_day","planned_start_on":"2026-01-31","started_on":"2026-01-31","finished_on":"2026-01-31"}`
	request(t, h, 204, "PUT", path, member, workTag(t, h, path, member), finished)
	if workTag(t, h, preURL, member) != preTag {
		t.Fatal("finishing event changed pre-event squawk")
	}
	tag := workTag(t, h, path, member)
	request(t, h, 422, "DELETE", path, admin, tag, "")
	request(t, h, 422, "PUT", path, member, tag, strings.Replace(finished, carID, otherID, 1))
	post := createdID(t, h, squawkPath, member, workKey(3), workVehicle+link+`"event_phase":"post","summary":"Measure after unloading"}`)
	queue := request(t, h, 200, "GET", squawkPath, member, "", "").Body.String()
	if strings.Count(queue, id) != 2 || !strings.Contains(queue, `"event_phase":"pre"`) || !strings.Contains(queue, `"event_phase":"post"`) ||
		!strings.Contains(queue, `"due_on":"2026-01-12"`) {
		t.Fatal("lost event phase or independent deadline")
	}
	metric := createdID(t, h, metricsPath, member, workKey(4), `{"name":"Pad thickness","result_kind":"numeric"}`)
	var pads []string
	for _, position := range []string{"left_front", "right_front", "left_rear", "right_rear"} {
		pads = append(pads, `{"metric_id":"`+metric+`","position":"`+position+`","value":6.20,"unit":"mm"}`)
	}
	panel := sampleDay + link + `"readings":[` + strings.Join(pads, ",") + "]}"
	request(t, h, 422, "POST", setsPath, member, workKey(5), strings.Replace(panel, carID, otherID, 1))
	set := createdID(t, h, setsPath, member, workKey(5), panel)
	setURL := setsPath + "/" + set
	saved, stamp := readSet(t, h, setURL, member)
	if saved.EventID == nil || saved.EventID.String() != id || len(saved.Readings) != 4 {
		t.Fatal("lost delayed pad check")
	}
	var ok bool
	err := db.QueryRow(t.Context(), `SELECT q.event_phase='post' AND s.observed_on=e.finished_on+3
        FROM squawks q JOIN events e ON q.event_id=e.id JOIN measurement_sets s ON s.event_id=e.id
        WHERE q.id=$1 AND s.id=$2`, post, set).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("lost explicit links: %v", err)
	}
	for _, sq := range []string{pre, post} {
		url := squawkPath + "/" + sq
		request(t, h, 204, "PUT", url, member, workTag(t, h, url, member), simpleReport+`,"reason":"Unlink event"}`)
	}
	request(t, h, 422, "DELETE", path, admin, tag, "")
	saved.EventID = nil
	request(t, h, 204, "PUT", setURL, member, stamp, setJSON(t, saved))
	request(t, h, 204, "DELETE", path, admin, tag, "")
	request(t, h, 422, "POST", setsPath, member, workKey(6), panel)
	request(t, h, 422, "PUT", preURL, member, workTag(t, h, preURL, member), report+`,"reason":"Relink"}`)
	request(t, h, 422, "POST", logbookPath, member, workKey(7), workVehicle+link+`"occurred_on":"2026-01-31"}`)
	request(t, h, 200, "GET", setURL, member, "", "")
}

func TestLogbookEvidence(t *testing.T) {
	t.Parallel()
	h, db, member, admin := adminFixture(t)
	ctx := t.Context()
	var author string
	if err := db.QueryRow(ctx, "INSERT INTO users(username) VALUES('contributor') RETURNING id::text").Scan(&author); err != nil {
		t.Fatal(err)
	}
	event := createdID(t, h, eventsPath, member, workKey(1), tripPlan+"}")
	meter := createdID(t, h, readingPath, member, workKey(2), standalone)
	photo := createdID(t, h, logbookPath, member, workKey(3), dayNote+"}")
	note := dayNote + `,"occurred_at":"2026-01-02T23:45:00-08:00","event_id":"` + event + `","odometer_reading_id":"` + meter + `","author_id":"` + author + `","title":"First trip","body":"**Day two**"}`
	id := createdID(t, h, logbookPath, member, workKey(4), note)
	path := logbookPath + "/" + id
	trip := eventsPath + "/" + event
	tag := workTag(t, h, path, member)
	request(t, h, 409, "POST", logbookPath, member, workKey(4), dayNote+"}")
	request(t, h, 422, "PATCH", path, member, tag, moveHistory)
	request(t, h, 422, "DELETE", trip, admin, workTag(t, h, trip, admin), "")
	request(t, h, 422, "DELETE", readingPath+"/"+meter, admin, workTag(t, h, readingPath+"/"+meter, admin), "")
	if _, err := db.Exec(ctx, "UPDATE users SET disabled=now() WHERE id=$1", author); err != nil {
		t.Fatal(err)
	}
	request(t, h, 422, "POST", logbookPath, member, workKey(5), note)
	edit := strings.NewReplacer("First trip", "Winter tour", "Day two", "Arrival").Replace(note)
	request(t, h, 204, "PUT", path, admin, tag, edit)
	var ok bool
	err := db.QueryRow(ctx, `SELECT occurred_on='2026-01-02' AND occurred_at='2026-01-03T07:45:00Z' AND time_zone='-08:00'
        AND title='Winter tour' AND body='**Arrival**' AND author_id=$2 AND event_id=$3 AND odometer_reading_id=$4
        AND author_id<>added_by AND changed_by<>added_by AND author_id<>changed_by FROM logbook_entries WHERE id=$1`, id, author, event, meter).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("logbook fields or attribution changed: %v", err)
	}
	if id != createdID(t, h, logbookPath, member, workKey(4), note) {
		t.Fatal("lost receipt with inferred zone")
	}
	list := fleetPath + "/" + carID + "/logbook-entries"
	var page logbookResponse
	if err := json.Unmarshal(request(t, h, 200, "GET", list, member, "", "").Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Entries) != 2 || page.Entries[0].ID.String() != id || page.Entries[0].Body != "**Arrival**" ||
		page.Entries[0].TimeZone == nil || *page.Entries[0].TimeZone != "-08:00" || page.Entries[1].ID.String() != photo ||
		page.Entries[1].EventID != nil || page.Entries[1].AuthorID != nil {
		t.Fatal("lost timed or standalone entry")
	}
	request(t, h, 412, "DELETE", path, admin, tag, "")
	request(t, h, 204, "DELETE", path, admin, workTag(t, h, path, admin), "")
	request(t, h, 404, "GET", path, member, "", "")
	request(t, h, 204, "DELETE", readingPath+"/"+meter, admin, workTag(t, h, readingPath+"/"+meter, admin), "")
	// One file can document both the trip and a standalone photo entry.
	file := sendFile(t, h, 201, member, workKey(6), "file", "synthetic")
	for i, target := range []struct{ field, id, route string }{
		{"event_id", event, eventsPath}, {"logbook_entry_id", photo, logbookPath},
	} {
		body := `{"media_id":"` + file + `","` + target.field + `":"` + target.id + `","caption":"View"}`
		link := createdID(t, h, attachmentPath, member, workKey(7+i), body)
		url := attachmentPath + "/" + link
		etag := workTag(t, h, url, member)
		request(t, h, 422, "PUT", url, member, etag, strings.Replace(body, target.id, otherID, 1))
		request(t, h, 204, "PUT", url, member, etag, strings.Replace(body, "View", "Scenery", 1))
		history := request(t, h, 200, "GET", fleetPath+"/"+carID+"/media-attachments", member, "", "").Body.String()
		if !strings.Contains(history, link) || !strings.Contains(history, target.id) || !strings.Contains(history, "Scenery") {
			t.Fatal("lost attachment")
		}
		record := target.route + "/" + target.id
		request(t, h, 204, "DELETE", record, admin, workTag(t, h, record, admin), "")
		request(t, h, 404, "GET", url, member, "", "")
		request(t, h, 422, "POST", attachmentPath, member, workKey(10+i), body)
		request(t, h, 200, "GET", mediaPath+"/"+file+"/content", member, "", "")
	}
}

func TestEventValidation(t *testing.T) {
	t.Parallel()
	h, db, member, admin := adminFixture(t)
	trip := createdID(t, h, eventsPath, member, workKey(1), trackPlan)
	link := `,"event_id":"` + trip + `"`
	other := func(s string) string { return strings.Replace(s, carID, otherID, 1) }
	meter := createdID(t, h, readingPath, member, workKey(2), standalone)
	reading := `"` + meter + `"}`
	for _, bad := range []struct{ url, body string }{
		{eventsPath, eventVehicle + `"name":"Missing kind"}`},
		{eventsPath, eventVehicle + `"name":" ","kind":"show"}`},
		{eventsPath, tripPlan + `,"started_on":"2026-04-02","finished_on":"2026-04-01"}`},
		{eventsPath, tripPlan + `,"started_on":"infinity"}`},
		{eventsPath, strings.Replace(tripPlan, "01-01", "01-03", 1) + "}"},
		{eventsPath, strings.Replace(other(tripPlan), `}]`, `,"odometer_readings":[{"role":"start","odometer_reading_id":`+reading+`]}]`, 1) + "}"},
		{eventsPath, strings.Replace(other(tripPlan), `}]`, `,"odometer_readings":[{"role":"finish","odometer_reading_id":`+reading+`]}]`, 1) + "}"},
		{logbookPath, other(dayNote) + `,"odometer_reading_id":` + reading},
		{logbookPath, other(dayNote) + link + "}"},
		{logbookPath, workVehicle + `"body":"No date"}`},
		{logbookPath, dayNote + `,"occurred_at":"2026-01-04T00:00:00Z"}`},
		{logbookPath, dayNote + `,"time_zone":"invalid"}`},
		{squawkPath, other(simpleReport) + link + "}"},
		{squawkPath, simpleReport + `,"event_phase":"post"}`},
		{squawkPath, simpleReport + link + `,"event_phase":"during"}`},
	} {
		request(t, h, 422, "POST", bad.url, member, workKey(3), bad.body)
	}
	id := createdID(t, h, squawkPath, member, workKey(3), simpleReport+link+"}")
	url := squawkPath + "/" + id
	request(t, h, 204, "PUT", url, member, workTag(t, h, url, member), simpleReport+link+`,"event_phase":"pre","reason":"Add phase"}`)
	if _, err := db.Exec(t.Context(), "UPDATE users SET role='viewer' WHERE username='tech'"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{fleetPath + "/" + carID + "/events", fleetPath + "/" + carID + "/logbook-entries", eventsPath + "/" + trip + "/fuel-fills", eventsPath + "/" + trip + "/odometer-readings"} {
		request(t, h, 200, "GET", path, member, "", "")
		request(t, h, 400, "GET", path+"?offset=-1", member, "", "")
		request(t, h, 404, "GET", strings.NewReplacer(carID, workKey(99), trip, workKey(99)).Replace(path), member, "", "")
	}
	request(t, h, 403, "POST", eventsPath, member, workKey(1), trackPlan)
	request(t, h, 200, "GET", eventsPath+"/"+trip, admin, "", "")
}

// The same fill may appear in two overlapping events. Only explicit links
// prevent correction of the vehicle on an event.
func TestEventHistory(t *testing.T) {
	t.Parallel()
	h, _, member, admin := adminFixture(t)
	body := eventVehicle + `"kind":"club_meeting","name":"Welcome"}`
	undated := createdID(t, h, eventsPath, member, workKey(1), body)
	planned := createdID(t, h, eventsPath, member, workKey(2), trackPlan)
	trip := createdID(t, h, eventsPath, member, workKey(3), tripPlan+`,"started_on":"2026-01-01","finished_on":"2026-01-03"}`)
	show := eventVehicle + `"kind":"show","name":"Show","planned_start_on":"2026-02-01","started_on":"2026-01-02","finished_on":"2026-01-02"}`
	sameDay := createdID(t, h, eventsPath, member, workKey(4), show)
	var page eventsResponse
	list := fleetPath + "/" + carID + "/events"
	if err := json.Unmarshal(request(t, h, 200, "GET", list, member, "", "").Body.Bytes(), &page); err != nil || len(page.Events) != 4 || page.NextOffset != nil {
		t.Fatalf("event list: %v", err)
	}
	for i, id := range []string{planned, sameDay, trip, undated} {
		if page.Events[i].ID.String() != id {
			t.Fatalf("event order at %d", i)
		}
	}
	fill := createdID(t, h, fillPath, member, workKey(5), strings.Replace(minimalFill, "01-01", "01-02", 1)+"}")
	for _, id := range []string{sameDay, trip} {
		purchases := request(t, h, 200, "GET", eventsPath+"/"+id+"/fuel-fills", member, "", "")
		if !strings.Contains(purchases.Body.String(), fill) {
			t.Fatal("missing overlapping fill")
		}
	}
	url := eventsPath + "/" + sameDay
	request(t, h, 204, "PUT", url, member, workTag(t, h, url, member), strings.Replace(show, carID, otherID, 1))
	if strings.Contains(request(t, h, 200, "GET", url+"/fuel-fills", member, "", "").Body.String(), fill) {
		t.Fatal("moved event kept unrelated fill")
	}
	purchase := fillPath + "/" + fill
	request(t, h, 204, "DELETE", purchase, admin, workTag(t, h, purchase, admin), "")
	if strings.Contains(request(t, h, 200, "GET", eventsPath+"/"+trip+"/fuel-fills", member, "", "").Body.String(), fill) {
		t.Fatal("withdrawn fill still visible")
	}
}
