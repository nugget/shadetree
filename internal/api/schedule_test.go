package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/store"
)

const (
	schedulesPath = "/api/v1/service-schedules"
	scheduleList  = fleetPath + "/" + carID + "/service-schedules"
	remindersPath = "/api/v1/service-reminders"
)

func fleetReminders(t *testing.T, h http.Handler, token string) map[string]store.ServiceReminder {
	t.Helper()
	body := request(t, h, 200, "GET", remindersPath, token, "", "").Body.Bytes()
	var page store.ReminderPage
	if err := json.Unmarshal(body, &page); err != nil || page.Reminders == nil {
		t.Fatalf("missing reminders: %v", err)
	}
	items := map[string]store.ServiceReminder{}
	for _, r := range page.Reminders {
		if !r.ServiceScheduleID.Valid || r.DisplayName != "Car" || r.VehicleID.String() != carID || r.ServiceName == "" || !r.AsOf.Valid {
			t.Fatal("missing reminder context")
		}
		items[r.ServiceScheduleID.String()] = r
	}
	if len(items) != len(page.Reminders) {
		t.Fatal("duplicate reminder")
	}
	return items
}

func TestScheduleAPI(t *testing.T) {
	t.Parallel()
	h, db, member, admin := adminFixture(t)
	service := createdID(t, h, servicesPath, member, workKey(1), `{"name":"Check brakes"}`)
	body := workVehicle + `"service_id":"` + service + `","source":"owner","schedule_kind":"rolling","interval_months":12,"interval_distance":7500.1250,"distance_unit":"mi"}`
	id := createdID(t, h, schedulesPath, member, workKey(2), body)
	path := schedulesPath + "/" + id
	before := request(t, h, 200, "GET", path, member, "", "")
	if !strings.Contains(before.Body.String(), `"enabled":false`) || !strings.Contains(before.Body.String(), "7500.1250") {
		t.Fatal("lost opt-in default or decimal precision")
	}
	if _, err := db.Exec(t.Context(), "UPDATE vehicles SET retired_on=NULL WHERE id=$1", carID); err != nil {
		t.Fatal(err)
	}
	if len(fleetReminders(t, h, member)) != 0 {
		t.Fatal("disabled rule visible")
	}
	tag := before.Header().Get("ETag")
	edit := workVehicle + `"service_id":"` + service + `","source":"manufacturer","schedule_kind":"fixed","first_months":6,"first_distance":1500.5,"interval_months":24,"interval_distance":9000.25,"distance_unit":"km","anchor_on":"2024-01-31","enabled":true,"notes":"Manual"}`
	request(t, h, 409, "POST", schedulesPath, member, workKey(2), edit)
	request(t, h, 422, "PUT", path, member, tag, strings.Replace(edit, carID, otherID, 1))
	request(t, h, 422, "PUT", path, member, tag, strings.Replace(edit, service, otherID, 1))
	request(t, h, 204, "PUT", path, admin, tag, edit)
	request(t, h, 412, "PUT", path, admin, tag, body)
	request(t, h, 412, "DELETE", path, admin, tag, "")
	saved := request(t, h, 200, "GET", path, member, "", "")
	if got := strings.TrimSpace(saved.Body.String()); got != strings.NewReplacer("1500.5", "1500.5000", "9000.25", "9000.2500").Replace(edit) {
		t.Fatalf("unexpected replacement %s", got)
	}
	if createdID(t, h, schedulesPath, member, workKey(2), body) != id {
		t.Fatal("lost receipt")
	}
	if _, err := db.Exec(t.Context(), "UPDATE users SET role='viewer' WHERE username='tech'"); err != nil {
		t.Fatal(err)
	}
	for _, url := range []string{remindersPath, scheduleList, path} {
		request(t, h, 401, "GET", url, "", "", "")
		request(t, h, 400, "GET", url+"?unexpected=1", member, "", "")
		request(t, h, 200, "GET", url, member, "", "")
	}
	if r := fleetReminders(t, h, member)[id]; r.DueOn == nil || r.DueOn.Time.Format("2006-01-02") != "2024-07-31" || r.DueOdometer == nil {
		t.Fatal("incomplete first limits")
	}
	file := sendFile(t, h, 201, admin, workKey(3), "file", "synthetic schedule")
	link := `{"media_id":"` + file + `","service_schedule_id":"` + id + `","caption":"Section 3"}`
	linkID := createdID(t, h, attachmentPath, admin, workKey(4), link)
	linkPath := attachmentPath + "/" + linkID
	request(t, h, 204, "PUT", linkPath, admin, workTag(t, h, linkPath, member), strings.Replace(link, "Section 3", "Section 4", 1))
	if !strings.Contains(request(t, h, 200, "GET", attachmentList, member, "", "").Body.String(), id) {
		t.Fatal("schedule evidence missing from vehicle")
	}
	request(t, h, 204, "DELETE", path, admin, saved.Header().Get("ETag"), "")
	request(t, h, 404, "GET", path, member, "", "")
	request(t, h, 404, "GET", linkPath, member, "", "")
	request(t, h, 422, "POST", attachmentPath, admin, workKey(5), link)
	request(t, h, 200, "GET", mediaPath+"/"+file+"/content", member, "", "")
	if len(fleetReminders(t, h, admin)) != 0 {
		t.Fatal("withdrawn rule still active")
	}
	var ok bool
	if err := db.QueryRow(t.Context(), `SELECT a.username='tech' AND b.username='editor' AND s.deleted IS NOT NULL
		FROM service_schedules s JOIN users a ON a.id=s.added_by JOIN users b ON b.id=s.changed_by WHERE s.id=$1`, id).Scan(&ok); err != nil || !ok {
		t.Fatalf("lost schedule attribution: %v", err)
	}
}

func TestMilestones(t *testing.T) {
	t.Parallel()
	h, db, member, admin := adminFixture(t)
	if _, err := db.Exec(t.Context(), "UPDATE vehicles SET retired_on=NULL WHERE id=$1", carID); err != nil {
		t.Fatal(err)
	}
	add := func(key int, path, body string) string {
		t.Helper()
		return createdID(t, h, path, member, workKey(key), body)
	}
	service := add(1, servicesPath, `{"name":"Oil service"}`)
	rule := workVehicle + `"service_id":"` + service + `","source":"manufacturer","enabled":true,"distance_unit":"mi","schedule_kind":`
	fixed := rule + `"fixed","first_distance":30000,"interval_distance":20000}`
	periodic := add(2, schedulesPath, fixed)
	otherRule := add(10, schedulesPath, strings.NewReplacer(carID, otherID, `"enabled":true`, `"enabled":false`).Replace(fixed))
	otherService := add(11, servicesPath, `{"name":"Different service"}`)
	once := add(3, schedulesPath, rule+`"one_time","first_distance":1000}`)
	rolling := add(4, schedulesPath, rule+`"rolling","interval_distance":5000}`)
	if r := fleetReminders(t, h, member); len(r) != 3 || r[rolling].Status != "unknown" {
		t.Fatal("assumed service history before first completion")
	}
	in := add(5, readingPath, strings.Replace(standalone, `"reading":0`, `"reading":9000`, 1))
	out := add(6, readingPath, workVehicle+`"observed_on":"2026-01-02","reading":9200,"unit":"mi"}`)
	done := simpleVisit + `,"completed_on":"2026-01-02","odometer_in_id":"` + in + `","odometer_out_id":"` + out + `","services":[{"service_id":"` + service + `"`
	milestone := func(id string) string { return `,"service_schedule_id":"` + id + `","occurrence":1` }
	for _, suffix := range []string{`,"occurrence":1`, `,"service_schedule_id":"` + periodic + `"`, milestone(rolling), milestone(otherID), milestone(otherRule), strings.Replace(milestone(once), ":1", ":2", 1), strings.Replace(milestone(once), ":1", ":0", 1)} {
		request(t, h, 422, "POST", workPath, member, workKey(7), done+suffix+"}]}")
	}
	valid := done + milestone(periodic) + "}]}"
	request(t, h, 422, "POST", workPath, member, workKey(7), strings.Replace(valid, `,"completed_on":"2026-01-02"`, "", 1))
	request(t, h, 422, "POST", workPath, member, workKey(7), strings.Replace(valid, service, otherService, 1))
	visit := add(7, workPath, valid)
	path := workPath + "/" + visit
	request(t, h, 422, "POST", workPath, member, workKey(8), valid)
	for _, url := range []string{path, workList, creditList} {
		body := request(t, h, 200, "GET", url, member, "", "").Body.String()
		if !strings.Contains(body, periodic) || !strings.Contains(body, `"occurrence":1`) {
			t.Fatalf("missing credit in %s", url)
		}
	}
	check := func(id, status, value string) {
		t.Helper()
		r := fleetReminders(t, h, member)[id]
		if r.Status != status || r.DueOdometer == nil {
			t.Fatalf("missing %s reminder: %+v", status, r)
		}
		got, err := r.DueOdometer.MarshalJSON()
		if err != nil || string(got) != value {
			t.Fatalf("expected %s, got %s: %v", value, got, err)
		}
	}
	check(rolling, "upcoming", "14200.0000")
	check(periodic, "upcoming", "50000.0000")
	check(once, "overdue", "1000.0000")
	r := fleetReminders(t, h, member)[periodic]
	if r.Occurrence == nil || *r.Occurrence != 2 || r.WorkRecordID == nil || r.WorkRecordID.String() != visit {
		t.Fatal("lost milestone basis")
	}
	rulePath := schedulesPath + "/" + periodic
	tag := workTag(t, h, rulePath, member)
	request(t, h, 422, "DELETE", rulePath, admin, tag, "")
	request(t, h, 422, "PUT", rulePath, member, tag, strings.Replace(fixed, "30000", "31000", 1))
	request(t, h, 204, "PUT", rulePath, member, tag, strings.Replace(fixed, "true", "false", 1))
	if _, ok := fleetReminders(t, h, member)[periodic]; ok {
		t.Fatal("disabled schedule still visible")
	}
	request(t, h, 204, "PUT", rulePath, member, workTag(t, h, rulePath, member), fixed)
	// Only the explicit rule changes. One performance can also satisfy the rolling interval.
	before := workTag(t, h, path, member)
	request(t, h, 204, "PUT", path, member, before, done+milestone(once)+"}]}")
	request(t, h, 412, "PUT", path, member, before, valid)
	check(periodic, "upcoming", "30000.0000")
	if _, ok := fleetReminders(t, h, member)[once]; ok {
		t.Fatal("completed one-time work still due")
	}
	meter := add(8, readingPath, workVehicle+`"observed_on":"2026-01-03","reading":14200,"unit":"mi"}`)
	check(rolling, "due", "14200.0000")
	request(t, h, 204, "PUT", readingPath+"/"+meter, member, workTag(t, h, readingPath+"/"+meter, member), workVehicle+`"observed_on":"2026-01-03","reading":14201,"unit":"mi"}`)
	check(rolling, "overdue", "14200.0000")
	conflict := readingPath + "/" + add(12, readingPath, workVehicle+
		`"observed_on":"2026-01-03","observed_at":"2026-01-03T17:00:00Z","reading":14202,"unit":"mi"}`)
	check(rolling, "unknown", "14200.0000")
	request(t, h, 204, "DELETE", conflict, admin, workTag(t, h, conflict, admin), "")
	check(rolling, "overdue", "14200.0000")
	request(t, h, 204, "DELETE", path, admin, workTag(t, h, path, admin), "")
	check(once, "overdue", "1000.0000")
	if fleetReminders(t, h, member)[rolling].Status != "unknown" {
		t.Fatal("withdrawn visit retained rolling credit")
	}
	add(9, workPath, done+milestone(once)+"}]}")
	if _, err := db.Exec(t.Context(), "UPDATE vehicles SET retired_on=CURRENT_DATE WHERE id=$1", carID); err != nil {
		t.Fatal(err)
	}
	if len(fleetReminders(t, h, member)) != 0 {
		t.Fatal("retired vehicle still in reminders")
	}
	if !strings.Contains(request(t, h, 200, "GET", scheduleList, member, "", "").Body.String(), once) {
		t.Fatal("lost schedule on retirement")
	}
}

func TestServiceBaselines(t *testing.T) {
	t.Parallel()
	h, db, member, admin := adminFixture(t)
	if _, err := db.Exec(t.Context(), "UPDATE vehicles SET retired_on=NULL WHERE id=$1", carID); err != nil {
		t.Fatal(err)
	}
	service := createdID(t, h, servicesPath, member, workKey(1), `{"name":"Inspection"}`)
	rule := workVehicle + `"service_id":"` + service + `","source":"owner","enabled":true,"interval_distance":250,"distance_unit":"mi","schedule_kind":"rolling","interval_months":12}`
	id := createdID(t, h, schedulesPath, member, workKey(2), rule)
	intake := createdID(t, h, readingPath, member, workKey(3), standalone)
	visit := simpleVisit + `,"odometer_in_id":"` + intake + `","services":[{"service_id":"` + service + `"}]`
	path := workPath + "/" + createdID(t, h, workPath, member, workKey(4), visit+"}")
	if r := fleetReminders(t, h, member)[id]; r.WorkRecordID != nil || r.Status != "unknown" {
		t.Fatal("open job supplied a baseline")
	}
	completed := visit + `,"completed_on":"2026-01-02"}`
	closing := strings.TrimSuffix(completed, "}") + `,"odometer_out_id":"` + intake + `"}`
	request(t, h, 204, "PUT", path, member, workTag(t, h, path, member), closing)
	// The archive can later correct the evidence to retain just the intake.
	request(t, h, 204, "PUT", path, member, workTag(t, h, path, member), completed)
	checkIntake := func() {
		t.Helper()
		r := fleetReminders(t, h, member)[id]
		if r.DueOn == nil || r.DueOn.Time.Format("2006-01-02") != "2027-01-02" || r.DueOdometer == nil {
			t.Fatal("missing calendar or intake target")
		}
		if got, err := r.DueOdometer.MarshalJSON(); err != nil || string(got) != "250.0000" {
			t.Fatalf("intake target %s: %v", got, err)
		}
	}
	checkIntake()
	// The same mileage on a second visit is still usable. Two conflicting
	// values on that day cannot be ordered by creation time.
	second := workPath + "/" + createdID(t, h, workPath, member, workKey(5), completed)
	checkIntake()
	other := createdID(t, h, readingPath, member, workKey(6), workVehicle+`"observed_on":"2026-01-02","reading":12,"unit":"mi"}`)
	request(t, h, 204, "PUT", second, member, workTag(t, h, second, member), strings.Replace(completed, intake, other, 1))
	if r := fleetReminders(t, h, member)[id]; r.DueOn == nil || r.DueOdometer != nil || r.WorkRecordID != nil {
		t.Fatal("ambiguous credit supplied a meter baseline")
	}
	request(t, h, 204, "DELETE", second, admin, workTag(t, h, second, member), "")
	checkIntake()
	svc := servicesPath + "/" + service
	request(t, h, 204, "DELETE", svc, admin, workTag(t, h, svc, member), "")
	if len(fleetReminders(t, h, member)) != 0 {
		t.Fatal("retired service remained actionable")
	}
	request(t, h, 422, "POST", schedulesPath, member, workKey(7), rule)
	request(t, h, 200, "GET", schedulesPath+"/"+id, member, "", "")
}

func TestReminderIgnoresFutureCheckpoint(t *testing.T) {
	t.Parallel()
	h, db, member, _ := historyFixture(t)
	var yesterday, today, future string
	if err := db.QueryRow(t.Context(), `UPDATE vehicles SET retired_on=NULL WHERE id=$1
		RETURNING (CURRENT_DATE-1)::text,CURRENT_DATE::text,(CURRENT_DATE+7)::text`, carID).Scan(&yesterday, &today, &future); err != nil {
		t.Fatal(err)
	}
	service := createdID(t, h, servicesPath, member, workKey(1), `{"name":"Oil change"}`)
	rule := workVehicle + `"service_id":"` + service + `","source":"owner","enabled":true,"schedule_kind":"rolling","interval_months":12,"interval_distance":5000,"distance_unit":"mi"}`
	id := createdID(t, h, schedulesPath, member, workKey(2), rule)
	in := createdID(t, h, readingPath, member, workKey(3), workVehicle+`"observed_on":"`+yesterday+`","reading":9100,"unit":"mi"}`)
	checkout := workVehicle + `"observed_on":"` + future + `","reading":9200,"unit":"mi"}`
	// Preserve the reporting and correction checks for an existing
	// future reading. A new submission with that date must fail.
	request(t, h, 422, "POST", readingPath, member, workKey(4), checkout)
	var out string
	if err := db.QueryRow(t.Context(), `INSERT INTO odometer_readings(vehicle_id,observed_on,reading,unit)
		VALUES ($1,$2,9200,'mi') RETURNING id::text`, carID, future).Scan(&out); err != nil {
		t.Fatal(err)
	}
	visit := simpleVisit + `,"completed_on":"` + today + `","odometer_in_id":"` + in + `","odometer_out_id":"` + out + `","services":[{"service_id":"` + service + `"}]}`
	job := createdID(t, h, workPath, member, workKey(5), visit)

	// The outgoing reading exists, so intake cannot replace it. Keep the
	// completed visit and its calendar deadline while mileage is unknown.
	r := fleetReminders(t, h, member)[id]
	if r.WorkRecordID == nil || r.WorkRecordID.String() != job || r.DueOn == nil || r.ObservedOn == nil || r.ObservedOn.Time.Format("2006-01-02") != yesterday {
		t.Fatal("lost visit, calendar deadline or latest eligible reading")
	}
	if r.DueOdometer != nil || r.Status != "unknown" {
		t.Fatalf("future checkpoint supplied a distance target, status %q", r.Status)
	}

	path := readingPath + "/" + out
	request(t, h, 204, "PUT", path, member, workTag(t, h, path, member), strings.Replace(checkout, future, today, 1))
	corrected := fleetReminders(t, h, member)[id]
	if corrected.DueOn == nil || *corrected.DueOn != *r.DueOn || corrected.Status != "upcoming" || corrected.DueOdometer == nil {
		t.Fatal("correcting the checkpoint to today should restore only the distance target")
	}
	if got, err := corrected.DueOdometer.MarshalJSON(); err != nil || string(got) != "14200.0000" {
		t.Fatalf("corrected distance target %s: %v", got, err)
	}
}
