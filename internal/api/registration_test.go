package api

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/vehicle"
)

const (
	registrationPath = "/api/v1/registrations"
	renewalPath      = "/api/v1/registration-renewals"
	registrationList = fleetPath + "/" + otherID + "/registrations"
	termInput        = `{"vehicle_id":"` + otherID + `",`
)

func TestRegistrationRenewal(t *testing.T) {
	t.Parallel()
	h, db, member, admin := adminFixture(t)
	var today time.Time
	if err := db.QueryRow(t.Context(), `WITH retired AS (
        UPDATE vehicles SET retired_on=CURRENT_DATE WHERE display_name='Car')
        UPDATE vehicles SET plate='PROFILE' WHERE id=$1 RETURNING CURRENT_DATE`, otherID).Scan(&today); err != nil {
		t.Fatal(err)
	}
	day := func(n int) string { return today.AddDate(0, 0, n).Format(time.DateOnly) }
	current := createdID(t, h, registrationPath, member, testKey,
		termInput+`"plate":"OLD","starts_on":"`+day(-360)+`","expires_on":"`+day(0)+`"}`)
	summary := func() vehicle.RegistrationRenewal {
		t.Helper()
		res := request(t, h, 200, "GET", renewalPath, member, "", "")
		var list registrationRenewalsResponse
		if err := json.Unmarshal(res.Body.Bytes(), &list); err != nil || len(list.Renewals) != 1 {
			t.Fatalf("expected one active vehicle: %v", err)
		}
		r := list.Renewals[0]
		if r.VehicleID.String() != otherID || r.Plate == nil || *r.Plate != "PROFILE" || r.CoverageStatus != "current" ||
			r.CurrentRegistrationID == nil || r.CurrentRegistrationID.String() != current || r.CurrentExpiresOn == nil || !r.CurrentExpiresOn.Time.Equal(today) {
			t.Fatal("current term or profile plate changed")
		}
		return r
	}
	checkDue := func(id string, days int32) vehicle.RegistrationRenewal {
		t.Helper()
		r := summary()
		if r.RenewalRegistrationID == nil || r.RenewalRegistrationID.String() != id || r.RenewBy == nil ||
			r.RenewBy.Time.Format(time.DateOnly) != day(int(days)) || r.DaysUntilRenewal == nil || *r.DaysUntilRenewal != days {
			t.Fatalf("expected %d days until renewal", days)
		}
		return r
	}
	document := func(key, linkKey, term, caption string) string {
		t.Helper()
		file := sendFile(t, h, 201, member, key, "file", caption)
		return createdID(t, h, attachmentPath, member, linkKey, `{"media_id":"`+file+`","registration_id":"`+term+`","caption":"`+caption+`"}`)
	}
	notice := document(fillKey, nextKey, current, "Notice")
	if r := checkDue(current, 0); r.NextStartsOn != nil {
		t.Fatal("notice introduced a future term")
	}
	// A confirmed term after a gap must not suppress today's deadline.
	term := func(start int) string {
		return termInput + `"issued_on":"` + day(-5) + `","starts_on":"` + day(start) + `","expires_on":"` + day(365) + `","remind_on":"` + day(335) + `"}`
	}
	renewal := createdID(t, h, registrationPath, member, carID, term(2))
	if r := checkDue(current, 0); r.NextStartsOn == nil || r.NextStartsOn.Time.Format(time.DateOnly) != day(2) || r.RemindOn != nil {
		t.Fatal("gap or reminder reported incorrectly")
	}
	path := registrationPath + "/" + renewal
	tag := func() string { return request(t, h, 200, "GET", path, member, "", "").Header().Get("ETag") }
	request(t, h, 204, "PUT", path, member, tag(), term(1))
	if r := checkDue(renewal, 365); r.RemindOn == nil || r.RemindOn.Time.Format(time.DateOnly) != day(335) {
		t.Fatal("expected reminder from the confirmed renewal")
	}
	receipt := document(otherID, "00000000-0000-0000-0000-000000000006", renewal, "Receipt")
	docs := request(t, h, 200, "GET", fleetPath+"/"+otherID+"/media-attachments", member, "", "")
	var links attachmentsResponse
	if err := json.Unmarshal(docs.Body.Bytes(), &links); err != nil || len(links.Attachments) != 2 {
		t.Fatalf("expected both documents: %v", err)
	}
	want := map[string]string{notice: current, receipt: renewal}
	for _, link := range links.Attachments {
		if link.RegistrationID == nil || link.RegistrationID.String() != want[link.ID.String()] {
			t.Fatal("incorrect registration attachment")
		}
	}
	history := request(t, h, 200, "GET", registrationList, member, "", "")
	var list registrationsResponse
	if err := json.Unmarshal(history.Body.Bytes(), &list); err != nil || len(list.Registrations) != 2 ||
		list.Registrations[0].ID.String() != renewal || list.Registrations[1].ID.String() != current {
		t.Fatalf("expected both terms newest first: %v", err)
	}
	// Removing the middle term breaks the chain even if the next
	// renewal overlaps it.
	later := createdID(t, h, registrationPath, member, "00000000-0000-0000-0000-000000000007",
		termInput+`"starts_on":"`+day(360)+`","expires_on":"`+day(730)+`"}`)
	checkDue(later, 730)
	request(t, h, 204, "DELETE", path, admin, tag(), "")
	checkDue(current, 0)
	request(t, h, 404, "GET", attachmentPath+"/"+receipt, member, "", "")
	request(t, h, 200, "GET", attachmentPath+"/"+notice, member, "", "")
}

func TestRegistrationCoverage(t *testing.T) {
	t.Parallel()
	h, db, viewer, member := historyFixture(t)
	if _, err := db.Exec(t.Context(), `UPDATE users SET role='viewer' WHERE username='tech';
        UPDATE vehicles SET retired_on=CURRENT_DATE WHERE display_name='Car';
        INSERT INTO vehicles(display_name) VALUES ('No term'),('Expired'),('Later'),('Removed');
        UPDATE vehicles SET deleted=now() WHERE display_name='Removed';
        INSERT INTO registrations(vehicle_id,starts_on,expires_on)
            SELECT id,CURRENT_DATE-365,CURRENT_DATE-1 FROM vehicles WHERE display_name='Expired';
        INSERT INTO registrations(vehicle_id,starts_on,expires_on)
            SELECT id,CURRENT_DATE+1,CURRENT_DATE+366 FROM vehicles WHERE display_name='Later'`); err != nil {
		t.Fatal(err)
	}
	var date string
	if err := db.QueryRow(t.Context(), "SELECT (CURRENT_DATE+10)::text").Scan(&date); err != nil {
		t.Fatal(err)
	}
	id := createdID(t, h, registrationPath, member, testKey, termInput+`"expires_on":"`+date+`"}`)
	request(t, h, 200, "GET", registrationList, viewer, "", "")
	request(t, h, 200, "GET", registrationPath+"/"+id, viewer, "", "")
	request(t, h, 401, "GET", renewalPath, "", "", "")
	request(t, h, 400, "GET", renewalPath+"?offset=1", viewer, "", "")
	res := request(t, h, 200, "GET", renewalPath, viewer, "", "")
	var list registrationRenewalsResponse
	if err := json.Unmarshal(res.Body.Bytes(), &list); err != nil || len(list.Renewals) != 4 {
		t.Fatalf("expected four active vehicles: %v", err)
	}
	for i, want := range []struct {
		status string
		days   int32
	}{{"expired", -1}, {"unknown", 10}, {"upcoming", 366}, {"no_record", 0}} {
		r := list.Renewals[i]
		if r.CoverageStatus != want.status || r.CurrentRegistrationID != nil || r.CurrentExpiresOn != nil {
			t.Fatalf("expected %s at index %d", want.status, i)
		}
		if want.status == "no_record" {
			if r.RenewalRegistrationID != nil || r.RenewBy != nil || r.DaysUntilRenewal != nil {
				t.Fatal("missing paperwork produced a renewal deadline")
			}
		} else if r.DaysUntilRenewal == nil || *r.DaysUntilRenewal != want.days {
			t.Fatalf("unexpected days remaining for %s", want.status)
		}
	}
}

func TestRegistrationCorrections(t *testing.T) {
	t.Parallel()
	h, db, member, admin := adminFixture(t)
	const original = termInput + `"jurisdiction":"US-TX","registration_class":"Passenger","plate":"EXAMPLE",
        "issued_on":"2026-01-01","starts_on":"2026-02-01","expires_on":"2027-01-31","remind_on":"2026-12-01",
        "cost":0.0000,"currency":"USD","payment_source":"sample","payment_wallet":"test","card_present":false,"notes":"original"}`
	const edit = termInput + `"jurisdiction":"CA-BC","registration_class":"Trailer","plate":"DEMO",
        "issued_on":"2026-03-02","starts_on":"2026-04-01","expires_on":"2027-03-31","remind_on":"2027-02-15",
        "cost":58.1234,"currency":"CAD","payment_source":"demo","payment_wallet":"example","card_present":true,"notes":"corrected"}`
	request(t, h, 422, "POST", registrationPath, member, testKey, termInput+`"starts_on":"2027-12-12","expires_on":"2026-01-01"}`)
	request(t, h, 404, "POST", registrationPath, member, testKey, strings.Replace(original, otherID, nextKey, 1))
	id := createdID(t, h, registrationPath, member, testKey, original)
	path := registrationPath + "/" + id
	request(t, h, 409, "POST", registrationPath, member, testKey, edit)
	check := func(input string) string {
		t.Helper()
		res := request(t, h, 200, "GET", path, member, "", "")
		var row []byte
		if err := db.QueryRow(t.Context(), `SELECT to_jsonb(g) - ARRAY['id','added','changed','deleted','added_by','changed_by']
            FROM registrations g WHERE id=$1`, id).Scan(&row); err != nil {
			t.Fatal(err)
		}
		want := fields(t, []byte(input))
		if len(want) != reflect.TypeFor[vehicle.Registration]().NumField() {
			t.Fatal("exercise every registration field")
		}
		for source, data := range map[string][]byte{"PostgreSQL": row, "API": res.Body.Bytes()} {
			if !reflect.DeepEqual(fields(t, data), want) {
				t.Fatalf("%s changed registration fields", source)
			}
		}
		return res.Header().Get("ETag")
	}
	version := check(original)
	request(t, h, 422, "PUT", path, member, version, strings.Replace(edit, otherID, carID, 1))
	request(t, h, 204, "PUT", path, member, version, edit)
	request(t, h, 412, "PUT", path, member, version, original)
	current := check(edit)
	file := sendFile(t, h, 201, member, fillKey, "file", "receipt")
	linkBody := `{"media_id":"` + file + `","registration_id":"` + id + `"}`
	link := attachmentPath + "/" + createdID(t, h, attachmentPath, member, nextKey, linkBody)
	tag := request(t, h, 200, "GET", link, member, "", "").Header().Get("ETag")
	request(t, h, 422, "PUT", link, member, tag, strings.Replace(linkBody, id, carID, 1))
	request(t, h, 422, "POST", attachmentPath, member, carID, linkBody)
	request(t, h, 422, "POST", attachmentPath, member, carID, strings.Replace(linkBody, `{`, termInput, 1))
	const move = `{"vehicle_id":"` + carID + `"}`
	request(t, h, 412, "PATCH", path, member, version, move)
	request(t, h, 204, "PATCH", path, member, current, move)
	moved := check(strings.Replace(edit, otherID, carID, 1))
	if !strings.Contains(request(t, h, 200, "GET", attachmentList, member, "", "").Body.String(), id) {
		t.Fatal("attachment did not move with its registration")
	}
	if !strings.Contains(request(t, h, 200, "GET", fleetPath+"/"+carID+"/registrations", member, "", "").Body.String(), id) {
		t.Fatal("missing registration on retired vehicle")
	}
	if strings.TrimSpace(request(t, h, 200, "GET", registrationList, member, "", "").Body.String()) != `{"registrations":[]}` {
		t.Fatal("old vehicle retained the registration")
	}
	request(t, h, 403, "DELETE", path, member, moved, "")
	request(t, h, 412, "DELETE", path, admin, current, "")
	request(t, h, 204, "DELETE", path, admin, moved, "")
	request(t, h, 404, "GET", path, member, "", "")
	request(t, h, 404, "GET", link, member, "", "")
	request(t, h, 404, "POST", attachmentPath, member, carID, linkBody)
	request(t, h, 200, "GET", mediaPath+"/"+file+"/content", member, "", "")
	if createdID(t, h, registrationPath, member, testKey, original) != id {
		t.Fatal("withdrawal lost the original retry receipt")
	}
	var retained bool
	if err := db.QueryRow(t.Context(), `SELECT g.deleted IS NOT NULL AND g.vehicle_id=$2 AND a.deleted IS NULL
        AND g.added_by=(SELECT id FROM users WHERE username='tech')
        AND g.changed_by=(SELECT id FROM users WHERE username='editor')
        FROM registrations g JOIN media_attachments a ON g.id=a.registration_id WHERE g.id=$1`, id, carID).Scan(&retained); err != nil || !retained {
		t.Fatalf("lost registration, attribution or link: %v", err)
	}
}

func TestRegistrationPages(t *testing.T) {
	t.Parallel()
	h, db, member, _ := historyFixture(t)
	if _, err := db.Exec(t.Context(), `INSERT INTO registrations(vehicle_id,expires_on)
        SELECT $1,CURRENT_DATE+n FROM generate_series(1,$2::integer) n`, otherID, store.HistoryPageSize); err != nil {
		t.Fatal(err)
	}
	undated := createdID(t, h, registrationPath, member, testKey, termInput+`"notes":"undated"}`)
	first := request(t, h, 200, "GET", registrationList, member, "", "")
	var page registrationsResponse
	if err := json.Unmarshal(first.Body.Bytes(), &page); err != nil || len(page.Registrations) != store.HistoryPageSize ||
		page.NextOffset == nil || *page.NextOffset != store.HistoryPageSize {
		t.Fatalf("expected full first page: %v", err)
	}
	last := request(t, h, 200, "GET", fmt.Sprintf("%s?offset=%d", registrationList, *page.NextOffset), member, "", "")
	var end registrationsResponse
	if err := json.Unmarshal(last.Body.Bytes(), &end); err != nil || end.NextOffset != nil || len(end.Registrations) != 1 || end.Registrations[0].ID.String() != undated {
		t.Fatalf("expected one undated term on last page: %v", err)
	}
	request(t, h, 400, "GET", registrationList+"?offset=-1", member, "", "")
	request(t, h, 404, "GET", fleetPath+"/"+nextKey+"/registrations", member, "", "")
}
