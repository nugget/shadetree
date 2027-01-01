package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/store"
)

const (
	activityPath = fleetPath + "/" + carID + "/activity"
	overviewPath = fleetPath + "/" + carID + "/overview"
)

func activityPage(t *testing.T, h http.Handler, token, query string) store.ActivityPage {
	t.Helper()
	var result store.ActivityPage
	r := request(t, h, 200, "GET", activityPath+query, token, "", "")
	if err := json.Unmarshal(r.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestVehicleActivity(t *testing.T) {
	t.Parallel()
	h, db, viewer, member := historyFixture(t)
	if _, err := db.Exec(t.Context(), "UPDATE users SET role='viewer' WHERE username='tech'"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{activityPath, overviewPath} {
		request(t, h, 401, "GET", path, "", "", "")
		request(t, h, 404, "GET", strings.Replace(path, carID, testKey, 1), viewer, "", "")
		request(t, h, 400, "GET", path+"?unknown=1", viewer, "", "")
		request(t, h, 400, "GET", path, viewer, "", "{}")
	}
	for _, q := range []string{"?kind=", "?year=0", "?year=-100", "?kind=visit", "?year=0000", "?offset=-1", "?sort=random", "?kind=work&kind=fuel"} {
		request(t, h, 400, "GET", activityPath+q, viewer, "", "")
	}
	if result := activityPage(t, h, viewer, ""); result.Activity == nil || result.Counts == nil || len(result.Activity) > 0 {
		t.Fatal("expected empty activity and counts")
	}
	add := func(i int, path, body string) string {
		t.Helper()
		return createdID(t, h, path, member, workKey(i), body)
	}
	add(1, fillPath, minimalFill+`,"odometer":{"reading":0,"unit":"mi"},"cost":0,"currency":"CAD"}`)
	add(2, workPath, simpleVisit+`,"completed_on":"2025-02-01"}`)
	add(3, eventsPath, trackPlan)
	add(4, logbookPath, dayNote+`,"body":"Unstructured note"}`)
	add(5, squawkPath, simpleReport+"}")
	add(6, readingPath, strings.Replace(standalone, "2026-01-01", "2024-10-11", 1))
	add(7, readingPath, strings.Replace(standalone, carID, otherID, 1))
	metric := add(8, metricsPath, quantity)
	set := add(9, setsPath, sampleDay+`"readings":[{"metric_id":"`+metric+`","value":0,"unit":"ppm"}]}`)
	data, _ := readSet(t, h, setsPath+"/"+set, member)
	media := sendFile(t, h, 201, member, workKey(10), "file", thumbnailPNG(t))
	add(11, attachmentPath, `{"media_id":"`+media+`","measurement_id":"`+data.Readings[0].ID.String()+`"}`)
	all := activityPage(t, h, viewer, "")
	if all.PreviousOffset != nil {
		t.Fatal("first page has a previous offset")
	}
	for offset, want := range map[int]int{1: 0, store.HistoryPageSize: 0, store.HistoryPageSize + 7: 7} {
		page := activityPage(t, h, viewer, "?offset="+strconv.Itoa(offset))
		if page.PreviousOffset == nil || *page.PreviousOffset != want {
			t.Errorf("offset %d should link to %d", offset, want)
		}
	}
	if len(all.Activity) != 7 || len(all.Counts) != 7 || all.Activity[0].Heading != "Concentration · 0 ppm" ||
		len(all.Activity[0].MediaIDs) != 1 || all.Activity[0].MediaIDs[0].String() != media || all.Activity[6].Day != nil {
		t.Fatal("missing measurement evidence, duplicate odometer or incorrect dates")
	}
	if page := activityPage(t, h, viewer, "?kind=fuel&year=2026"); len(page.Activity) != 1 || len(page.Counts) != 7 ||
		page.Activity[0].Reading == nil || page.Activity[0].Cost == nil || page.Activity[0].Volume == nil {
		t.Fatal("filter changed coverage or dropped a zero")
	}
	for query, kind := range map[string]string{"?sort=oldest": "odometer", "?year=undated": "squawk", "?sort=added": "measurement", "?offset=1": "event"} {
		if got := activityPage(t, h, viewer, query); len(got.Activity) == 0 || got.Activity[0].Kind != kind {
			t.Errorf("wrong order for %s", query)
		}
	}
	if _, err := db.Exec(t.Context(), `UPDATE measurement_sets SET deleted=now() WHERE vehicle_id=$1`, carID); err != nil {
		t.Fatal(err)
	}
	if len(activityPage(t, h, viewer, "?kind=measurement").Activity) != 0 {
		t.Fatal("withdrawn measurement visible")
	}
}

func TestVehicleOverview(t *testing.T) {
	t.Parallel()
	h, _, member, _ := historyFixture(t)
	get := func() store.Overview {
		t.Helper()
		var result store.Overview
		if err := json.Unmarshal(request(t, h, 200, "GET", overviewPath, member, "", "").Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	createdID(t, h, readingPath, member, workKey(1), standalone)
	createdID(t, h, workPath, member, workKey(2), simpleVisit+`,"completed_on":"2025-02-01"}`)
	createdID(t, h, workPath, member, workKey(3), simpleVisit+`,"started_on":"2026-01-01"}`)
	createdID(t, h, squawkPath, member, workKey(4), simpleReport+"}")
	createdID(t, h, squawkPath, member, workKey(5), strings.Replace(simpleReport, carID, otherID, 1)+"}")
	id := createdID(t, h, squawkPath, member, workKey(6), simpleReport+`,"impact":"grounded","restriction":"Check brakes"}`)
	path := squawkPath + "/" + id
	request(t, h, 204, "PATCH", path, member, workTag(t, h, path, member), `{"kind":"closure","disposition":"repaired","notes":"Repair confirmed"}`)
	view := get()
	if view.Reading == nil || view.LastWorkOn == nil || view.LastWorkOn.Time.Year() != 2025 ||
		view.LastWorkSummary != "Inspection" || len(view.Squawks) != 2 ||
		!view.Squawks[0].Held() || view.Squawks[0].Closed == nil {
		t.Fatal("incorrect meter, work date or active queue")
	}
	request(t, h, 204, "PATCH", path, member, workTag(t, h, path, member), `{"kind":"release","notes":"Checked"}`)
	createdID(t, h, readingPath, member, workKey(7),
		strings.Replace(standalone, `"reading":0`, `"reading":9,"observed_at":"2026-01-01T09:00:00Z"`, 1))
	if view = get(); view.Reading != nil || len(view.Squawks) != 1 || view.Squawks[0].VehicleImpact != nil {
		t.Fatal("ambiguous meter or released hold still shown")
	}
}

func TestOverviewWorkCounts(t *testing.T) {
	t.Parallel()
	h, _, member, admin := adminFixture(t)
	check := func(open, inProgress int) {
		t.Helper()
		// Both counts must be present even when there are no open visits.
		view := store.Overview{OpenWorkCount: -1, InProgressWorkCount: -1}
		if err := json.Unmarshal(request(t, h, 200, "GET", overviewPath, member, "", "").Body.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		if view.OpenWorkCount != open || view.InProgressWorkCount != inProgress {
			t.Fatalf("got %d open and %d in progress, want %d and %d", view.OpenWorkCount, view.InProgressWorkCount, open, inProgress)
		}
	}
	const started = simpleVisit + `,"started_on":"2025-01-02"}`
	createdID(t, h, workPath, member, workKey(1), simpleVisit+`,"started_on":"2025-01-01","completed_on":"2025-01-02"}`)
	createdID(t, h, workPath, member, workKey(2), strings.Replace(started, carID, otherID, 1))
	check(0, 0)
	createdID(t, h, workPath, member, workKey(3), simpleVisit+"}")
	check(1, 0)
	id := createdID(t, h, workPath, member, workKey(4), started)
	createdID(t, h, workPath, member, workKey(5), started)
	createdID(t, h, workPath, member, workKey(6), simpleVisit+"}")
	check(4, 2)
	path := workPath + "/" + id
	request(t, h, 204, "DELETE", path, admin, workTag(t, h, path, admin), "")
	check(3, 1)
}

func TestOverviewRegistrationWarning(t *testing.T) {
	t.Parallel()
	h, db, viewer, member := historyFixture(t)
	if _, err := db.Exec(t.Context(), `UPDATE users SET role='viewer' WHERE username='tech';
		UPDATE vehicles SET plate='EXAMPLE';
		UPDATE site_settings SET registration_warning_days=0`); err != nil {
		t.Fatal(err)
	}
	get := func() store.Overview {
		t.Helper()
		var result store.Overview
		path := fleetPath + "/" + otherID + "/overview"
		if err := json.Unmarshal(request(t, h, 200, "GET", path, viewer, "", "").Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	if view := get(); view.RenewBy != nil || view.RemindOn != nil || view.RegistrationWarningDays != nil {
		t.Fatal("plate number alone produced a registration reminder")
	}
	createdID(t, h, registrationPath, member, workKey(1),
		termInput+`"starts_on":"2025-01-01","expires_on":"2099-12-31"}`)
	if view := get(); view.RegistrationWarningDays == nil || *view.RegistrationWarningDays != 0 || view.RemindOn != nil {
		t.Fatal("lost the workshop's deadline-only warning")
	}
	createdID(t, h, registrationPath, member, workKey(2),
		termInput+`"starts_on":"2100-01-01","expires_on":"2100-12-31","remind_on":"2100-11-01"}`)
	view := get()
	if view.CurrentExpiresOn == nil || view.CurrentExpiresOn.Time.Year() != 2099 ||
		view.RenewBy == nil || view.RenewBy.Time.Year() != 2100 || view.RegistrationWarningDays != nil ||
		view.RemindOn == nil || view.RemindOn.Time.Format(time.DateOnly) != "2100-11-01" {
		t.Fatal("expected the confirmed renewal's own reminder")
	}
}

func TestActivityEvidenceAndDates(t *testing.T) {
	t.Parallel()
	h, db, member, _ := historyFixture(t)
	reading := createdID(t, h, readingPath, member, workKey(1), standalone)
	fill := createdID(t, h, fillPath, member, workKey(2), strings.Replace(minimalFill, "2026-01-01", "2025-12-31", 1)+`,"odometer_reading_id":"`+reading+`"}`)
	createdID(t, h, expensePath, member, workKey(3), workVehicle+`"incurred_on":"2026-01-02","description":"Entry fee","cost":0}`)
	createdID(t, h, registrationPath, member, workKey(4), workVehicle+`"expires_on":"2026-01-03"}`)
	a := makeAssembly(t, h, member, 5, "Winter", "")
	createdID(t, h, changesPath, member, workKey(8), wheelSwap(4, "", a.fitted("left_front")))
	original := sendFile(t, h, 201, member, workKey(9), "file", thumbnailPNG(t))
	createdID(t, h, attachmentPath, member, workKey(10), `{"media_id":"`+original+`","odometer_reading_id":"`+reading+`"}`)
	createdID(t, h, attachmentPath, member, workKey(11), `{"media_id":"`+original+`","fuel_fill_id":"`+fill+`"}`)
	rows := activityPage(t, h, member, "").Activity
	want := []string{"wheels", "registration", "expense", "odometer", "fuel"}
	if len(rows) != len(want) {
		t.Fatalf("got %d activities, want %d", len(rows), len(want))
	}
	for i, kind := range want {
		if rows[i].Kind != kind {
			t.Errorf("row %d has kind %q, want %q", i, rows[i].Kind, kind)
		}
	}
	if len(rows[3].MediaIDs) != 1 || len(rows[4].MediaIDs) != 1 || rows[4].ObservedOn == nil ||
		rows[4].ObservedOn.Time.Year() != 2026 || rows[4].Day == nil || rows[4].Day.Time.Year() != 2025 {
		t.Fatal("lost reading date or duplicated evidence")
	}
	if _, err := db.Exec(t.Context(), "UPDATE media SET deleted=now() WHERE id=$1", original); err != nil {
		t.Fatal(err)
	}
	for _, row := range activityPage(t, h, member, "").Activity {
		if len(row.MediaIDs) > 0 {
			t.Fatal("withdrawn file visible")
		}
	}
}
