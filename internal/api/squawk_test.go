package api

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/nugget/shadetree/internal/store"
)

func TestSquawkLifecycle(t *testing.T) {
	t.Parallel()
	h, db, member, admin := adminFixture(t)
	meter := createdID(t, h, readingPath, member, testKey, standalone)
	shop := createdID(t, h, shopsPath, member, fillKey, `{"name":"Example"}`)
	var editor, reporter string
	if err := db.QueryRow(t.Context(), `SELECT (SELECT id::text FROM users WHERE username='editor'),
        (SELECT id::text FROM users WHERE username='tech')`).Scan(&editor, &reporter); err != nil {
		t.Fatal(err)
	}
	report := simpleReport + `,"origin":"vehicle","notes":"Lamp","observed_on":"2026-01-01",
        "observed_at":"2026-01-01T23:00:00-07:00","odometer_reading_id":"` + meter + `","due_on":"2026-05-01"`
	body := report + `,"impact":"grounded","restriction":"Inspection required"}`
	request(t, h, 400, "POST", squawkPath, member, nextKey, report+`,"reported_by":"`+editor+`"}`)
	id := createdID(t, h, squawkPath, member, nextKey, body)
	if id != createdID(t, h, squawkPath, member, nextKey, body) {
		t.Fatal("retry changed report")
	}
	path := squawkPath + "/" + id
	read := func() (store.SquawkDetail, string) {
		t.Helper()
		res := request(t, h, 200, "GET", path, member, "", "")
		var d store.SquawkDetail
		if err := json.Unmarshal(res.Body.Bytes(), &d); err != nil || d.ReportedBy.String() != reporter || d.TimeZone == nil || *d.TimeZone != "-07:00" {
			t.Fatalf("missing report attribution or source: %v", err)
		}
		return d, res.Header().Get("ETag")
	}
	queueState := func(visible bool, impact string) {
		t.Helper()
		res := request(t, h, 200, "GET", squawkPath, member, "", "")
		var q squawksResponse
		if err := json.Unmarshal(res.Body.Bytes(), &q); err != nil || (len(q.Squawks) == 1) != visible {
			t.Fatalf("unexpected queue: %v", err)
		}
		if visible {
			e := q.Squawks[0]
			if e.ID.String() != id || (impact == "") != (e.VehicleImpact == nil) || e.VehicleImpact != nil && *e.VehicleImpact != impact {
				t.Fatal("unexpected vehicle restriction")
			}
		}
	}
	queueState(true, "grounded")
	_, initial := read()
	request(t, h, 422, "DELETE", path, admin, initial, "")
	request(t, h, 422, "DELETE", readingPath+"/"+meter, admin, workTag(t, h, readingPath+"/"+meter, admin), "")
	plan := report + `,"assigned_to":"` + editor + `","workshop_id":"` + shop + `","scheduled_for":"2026-04-25","review_on":"2026-04-20",
        "review_odometer":100.5000,"review_unit":"mi","reason":"Appointment booked"}`
	request(t, h, 204, "PUT", path, admin, initial, plan)
	d, current := read()
	if d.AssignedTo == nil || d.AssignedTo.String() != editor || d.WorkshopID == nil || d.WorkshopID.String() != shop || !d.Held() ||
		d.ScheduledFor == nil || d.ReviewOn == nil || d.DueOn == nil || len(d.Updates) != 1 || d.Updates[0].UserID.String() != editor {
		t.Fatal("plan did not preserve reporter and restriction")
	}
	decision := func(body string) store.SquawkDetail {
		t.Helper()
		_, tag := read()
		request(t, h, 204, "PATCH", path, member, tag, body)
		request(t, h, 412, "PATCH", path, member, tag, body)
		result, _ := read()
		return result
	}
	request(t, h, 422, "PATCH", path, member, current, `{"kind":"closure","notes":"No result"}`)
	decision(`{"kind":"progress","status":"scheduled","notes":"Confirmed"}`)
	decision(`{"kind":"finding","notes":"Cause identified"}`)
	d = decision(`{"kind":"closure","disposition":"repaired","notes":"Repair confirmed"}`)
	if !d.Held() || d.ClosedBy == nil || d.ClosedBy.String() != reporter || d.Status != "closed" || d.ReleasedBy != nil {
		t.Fatal("closure affected release")
	}
	queueState(true, "grounded")
	_, tag := read()
	request(t, h, 204, "PATCH", path, admin, tag, `{"kind":"release","notes":"Inspection complete"}`)
	d, _ = read()
	if d.Held() || d.ReleasedBy == nil || d.ReleasedBy.String() != editor || d.Released == nil || d.Closed == nil || len(d.Updates) != 5 {
		t.Fatal("lost release or timeline")
	}
	queueState(false, "")
	history := request(t, h, 200, "GET", squawkList, member, "", "")
	if !strings.Contains(history.Body.String(), id) {
		t.Fatal("closed report missing from history")
	}
	d = decision(`{"kind":"reopening","notes":"Recurrence"}`)
	if d.Closed != nil || d.ClosedBy != nil || d.Disposition != nil || !strings.Contains(d.Updates[3].Notes, "repaired") {
		t.Fatal("reopening lost prior decision")
	}
	queueState(true, "")
	d = decision(`{"kind":"restriction","impact":"restricted","restriction":"Limit","notes":"Recheck"}`)
	if !d.Held() || d.ReleasedBy != nil || d.Released != nil {
		t.Fatal("prior release applied to a new restriction")
	}
	queueState(true, "restricted")
	decision(`{"kind":"release","notes":"Recheck complete"}`)
	_, tag = read()
	request(t, h, 204, "DELETE", path, admin, tag, "")
	request(t, h, 404, "GET", path, member, "", "")
	queueState(false, "")
	request(t, h, 204, "DELETE", readingPath+"/"+meter, admin, workTag(t, h, readingPath+"/"+meter, admin), "")
}

func TestWorkshopEvidence(t *testing.T) {
	t.Parallel()
	h, _, member, admin := adminFixture(t)
	file := sendFile(t, h, 201, member, testKey, "file", "synthetic")
	for i, tc := range []struct{ path, field, input, move string }{
		{squawkPath, "squawk_id", simpleReport + "}", `{"kind":"reassignment","notes":"Wrong car","vehicle_id":"` + otherID + `"}`},
		{workPath, "work_record_id", simpleVisit + "}", `{"vehicle_id":"` + otherID + `"}`},
	} {
		id := createdID(t, h, tc.path, member, workKey(2+i), tc.input)
		resource := tc.path + "/" + id
		body := `{"media_id":"` + file + `","` + tc.field + `":"` + id + `"}`
		link := attachmentPath + "/" + createdID(t, h, attachmentPath, member, workKey(4+i), body)
		tag := workTag(t, h, link, member)
		request(t, h, 422, "PUT", link, member, tag, strings.Replace(body, id, carID, 1))
		request(t, h, 204, "PATCH", resource, member, workTag(t, h, resource, member), tc.move)
		history := request(t, h, 200, "GET", fleetPath+"/"+otherID+"/media-attachments", member, "", "")
		if !strings.Contains(history.Body.String(), id) {
			t.Fatal("file missing after move")
		}
		request(t, h, 204, "DELETE", resource, admin, workTag(t, h, resource, admin), "")
		request(t, h, 404, "GET", link, member, "", "")
		request(t, h, 422, "POST", attachmentPath, member, workKey(7+i), body)
		request(t, h, 200, "GET", mediaPath+"/"+file+"/content", member, "", "")
	}
}

func TestSquawkFields(t *testing.T) {
	t.Parallel()
	h, db, member, _ := historyFixture(t)
	shop := createdID(t, h, shopsPath, member, testKey, `{"name":"Independent"}`)
	meter := createdID(t, h, readingPath, member, fillKey, standalone)
	var editor string
	if err := db.QueryRow(t.Context(), "SELECT id::text FROM users WHERE username='editor'").Scan(&editor); err != nil {
		t.Fatal(err)
	}
	report := workVehicle + `"summary":"Noise","notes":"At idle","origin":"maintenance",
        "observed_on":"2026-01-01","observed_at":"2026-01-01T18:00:00.123456Z","time_zone":"-06:00",
        "assigned_to":"` + editor + `","workshop_id":"` + shop + `","odometer_reading_id":"` + meter + `",
        "scheduled_for":"2026-01-20","due_on":"2026-02-05","review_on":"2026-01-14","review_odometer":123.4567,"review_unit":"mi"`
	const hold = `,"impact":"restricted","restriction":"Inspection first"}`
	id := createdID(t, h, squawkPath, member, nextKey, report+hold)
	path := squawkPath + "/" + id
	check := func(input string) string {
		t.Helper()
		res := request(t, h, 200, "GET", path, member, "", "")
		var raw []byte
		if err := db.QueryRow(t.Context(), `SELECT to_jsonb(q) ||
            jsonb_build_object('observed_at',to_char(observed_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"'))
            FROM squawks q WHERE id=$1`, id).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		want := fields(t, []byte(input+hold))
		for source, data := range map[string][]byte{"API": res.Body.Bytes(), "PostgreSQL": raw} {
			got := fields(t, data)
			for k, v := range want {
				if string(got[k]) != string(v) {
					t.Errorf("%s changed %s", source, k)
				}
			}
		}
		return res.Header().Get("ETag")
	}
	updated := strings.NewReplacer("Noise", "Click", "At idle", "On startup", "maintenance", "operator", "01-20", "01-21", "02-05", "02-06", "01-14", "01-15", "123.4567", "0.0000", "mi\"", "km\"").Replace(report)
	request(t, h, 204, "PUT", path, member, check(report), updated+`,"reason":"Revised plan"}`)
	check(updated)
	if _, err := db.Exec(t.Context(), "UPDATE users SET disabled=now() WHERE username='editor'"); err != nil {
		t.Fatal(err)
	}
	request(t, h, 422, "POST", squawkPath, member, workKey(18), updated+hold)
	request(t, h, 422, "POST", workPath, member, workKey(18), simpleVisit+`,"technicians":["`+editor+`"]}`)
	request(t, h, 204, "PUT", path, member, check(updated), simpleReport+`,"reason":"Cleared plan"}`)
	cleared := fields(t, request(t, h, 200, "GET", path, member, "", "").Body.Bytes())
	for _, key := range []string{"observed_on", "observed_at", "review_on", "due_on", "assigned_to", "workshop_id", "review_odometer", "review_unit"} {
		if _, ok := cleared[key]; ok {
			t.Errorf("failed to clear %s", key)
		}
	}
}

func TestMoveAfterUnlinkingSquawk(t *testing.T) {
	t.Parallel()
	h, db, member, admin := adminFixture(t)
	report := createdID(t, h, squawkPath, member, workKey(1), simpleReport+"}")
	linked := simpleVisit + `,"squawks":[{"squawk_id":"` + report + `","outcome":"Checked"}]}`
	job := createdID(t, h, workPath, member, workKey(2), linked)
	visit, squawk := workPath+"/"+job, squawkPath+"/"+report
	file := sendFile(t, h, 201, member, workKey(3), "file", "synthetic")
	link := createdID(t, h, attachmentPath, member, workKey(4),
		`{"media_id":"`+file+`","work_record_id":"`+job+`"}`)
	change := func(status int, method, path, body string) {
		t.Helper()
		request(t, h, status, method, path, member, workTag(t, h, path, member), body)
	}
	move := `{"vehicle_id":"` + otherID + `"}`
	reassign := `{"kind":"reassignment","notes":"Wrong car","vehicle_id":"` + otherID + `"}`
	change(422, "PATCH", visit, move)
	change(422, "PATCH", squawk, reassign)
	change(204, "PUT", visit, simpleVisit+`,"squawks":[]}`)
	change(204, "PATCH", visit, move)
	// Even a writer bypassing the API cannot reactivate a cross-vehicle link.
	_, err := db.Exec(t.Context(), `UPDATE work_record_squawks SET deleted=NULL
		WHERE work_record_id=$1 AND squawk_id=$2`, job, report)
	var foreignKey *pgconn.PgError
	if !errors.As(err, &foreignKey) || foreignKey.Code != "23503" {
		t.Fatalf("expected a foreign key violation on restore, got %v", err)
	}
	for _, car := range []string{carID, otherID} {
		files := request(t, h, 200, "GET", fleetPath+"/"+car+"/media-attachments", member, "", "")
		if strings.Contains(files.Body.String(), link) != (car == otherID) {
			t.Fatal("visit attachment did not follow the reassignment")
		}
	}
	corrected := strings.Replace(linked, carID, otherID, 1)
	change(422, "PUT", visit, corrected)
	change(204, "PATCH", squawk, reassign)
	change(204, "PUT", visit, corrected)
	var preserved bool
	err = db.QueryRow(t.Context(), `SELECT count(*)=2 AND
		bool_or(vehicle_id=$3 AND deleted IS NOT NULL AND outcome='Checked' AND added_by IS NOT NULL) AND
		bool_or(vehicle_id=$4 AND deleted IS NULL)
		FROM work_record_squawks WHERE work_record_id=$1 AND squawk_id=$2`, job, report, carID, otherID).Scan(&preserved)
	if err != nil || !preserved {
		t.Fatalf("lost earlier attempt or failed to relink on the new vehicle: %v", err)
	}
	back := strings.Replace(reassign, otherID, carID, 1)
	change(422, "PATCH", squawk, back)
	request(t, h, 204, "DELETE", visit, admin, workTag(t, h, visit, admin), "")
	change(204, "PATCH", squawk, back)
}
