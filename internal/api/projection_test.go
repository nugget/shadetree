package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/work"
)

func TestServiceDirectory(t *testing.T) {
	t.Parallel()
	h, _, member, admin := adminFixture(t)
	id := createdID(t, h, servicesPath, member, testKey, `{"name":"Oil service","description":"Oil and filter","indicator":"oil"}`)
	path := servicesPath + "/" + id
	for _, retired := range []bool{false, true} {
		if retired {
			request(t, h, 204, "DELETE", path, admin, workTag(t, h, path, admin), "")
		}
		var list servicesResponse
		if err := json.Unmarshal(request(t, h, 200, "GET", servicesPath, member, "", "").Body.Bytes(), &list); err != nil {
			t.Fatalf("service directory: %v", err)
		}
		var entry store.ServiceEntry
		for _, candidate := range list.Entries {
			if candidate.ID.String() == id {
				entry = candidate
				break
			}
		}
		if entry.ID.String() != id || entry.Name != "Oil service" || entry.Inactive != retired {
			t.Fatal("lost service identity")
		}
		if retired {
			if entry.Description != "" || entry.Indicator != nil {
				t.Fatal("retired definition exposed more than its name")
			}
		} else if entry.Description != "Oil and filter" || entry.Indicator == nil || *entry.Indicator != "oil" {
			t.Fatal("missing service details")
		}
	}
}

func TestServiceProjection(t *testing.T) {
	t.Parallel()
	h, db, viewer, member := historyFixture(t)
	if _, err := db.Exec(t.Context(), "UPDATE vehicles SET retired_on=NULL; UPDATE users SET role='viewer' WHERE username='tech'"); err != nil {
		t.Fatal(err)
	}
	service := createdID(t, h, servicesPath, member, workKey(1), `{"name":"Oil change","indicator":"oil"}`)
	rule := workVehicle + `"service_id":"` + service + `","source":"owner","schedule_kind":"rolling","interval_distance":5000,"distance_unit":"mi","enabled":true}`
	createdID(t, h, schedulesPath, member, workKey(2), rule)
	createdID(t, h, schedulesPath, member, workKey(3), strings.Replace(rule, carID, otherID, 1))
	out := createdID(t, h, readingPath, member, workKey(4), workVehicle+`"observed_on":"2025-05-01","reading":10000,"unit":"mi"}`)
	visit := createdID(t, h, workPath, member, workKey(5), simpleVisit+`,"completed_on":"2025-05-01","odometer_out_id":"`+out+`","services":[{"service_id":"`+service+`"}]}`)
	createdID(t, h, readingPath, member, workKey(6), workVehicle+`"observed_on":"2025-05-02","reading":12000,"unit":"mi"}`)
	createdID(t, h, readingPath, member, workKey(7), workVehicle+`"observed_on":"2025-05-03","reading":20000,"unit":"mi","origin":"synthetic"}`)
	project := func(query string) store.ReminderPage {
		t.Helper()
		var page store.ReminderPage
		response := request(t, h, 200, "GET", remindersPath+query, viewer, "", "")
		if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil || page.Reminders == nil || !page.AsOf.Valid {
			t.Fatalf("missing reminders: %v", err)
		}
		return page
	}
	base := "?vehicle_id=" + carID
	before := request(t, h, 200, "GET", remindersPath, viewer, "", "").Body.String()
	for query, want := range map[string]string{
		"": "", "&months=0&distance=0&unit=km": "", "&months=6": "upcoming",
		"&distance=3000&unit=mi": "due", "&distance=3001&unit=mi": "overdue",
		"&distance=4828&unit=km": "upcoming", "&distance=4829&unit=km": "overdue",
	} {
		page := project(base + query)
		if len(page.Reminders) != 1 || (page.ProjectedOn != nil) != (want != "") {
			t.Fatalf("incorrect reminder list or comparison date for %s", query)
		}
		r := page.Reminders[0]
		if r.AsOf != page.AsOf || r.Status != "upcoming" || r.ProjectedStatus != want || r.Indicator == nil || *r.Indicator != "oil" ||
			r.WorkRecordID == nil || r.WorkRecordID.String() != visit || r.Reading == nil || r.Reading.Int.Int64() != 120000000 {
			t.Errorf("incorrect reminder for %s: %+v", query, r)
		}
	}
	if rows := project("?distance=4000&unit=mi").Reminders; len(rows) != 2 {
		t.Fatal("missing fleet projection")
	}
	if rows := project("?vehicle_id=" + otherID + "&distance=4000&unit=mi").Reminders; len(rows) != 1 || rows[0].ProjectedStatus != "unknown" {
		t.Fatal("travel supplied missing evidence")
	}
	if request(t, h, 200, "GET", remindersPath, viewer, "", "").Body.String() != before {
		t.Fatal("projection changed the fleet")
	}
	for _, query := range []string{"vehicle_id=bad", "months=1&months=2", "distance=-1&unit=mi", "months=1201", "months=1.2", "months=", "distance=1", "unit=km", "distance=1&unit=m", "distance=2147483648&unit=mi", "ahead=1", "months=%ZZ"} {
		request(t, h, 400, "GET", remindersPath+"?"+query, viewer, "", "")
	}
	request(t, h, 401, "GET", remindersPath+base+"&months=1", "", "", "")
	request(t, h, 400, "GET", remindersPath+base, viewer, "", "{}")
}

func TestProjectionWithoutSchedules(t *testing.T) {
	t.Parallel()
	h, db, member, _ := historyFixture(t)
	var today, projected string
	err := db.QueryRow(t.Context(), `SELECT evaluated_on::text,(evaluated_on+interval '1 month')::date::text
		FROM workshop_calendar`).Scan(&today, &projected)
	if err != nil {
		t.Fatal(err)
	}
	var page store.ReminderPage
	response := request(t, h, 200, "GET", remindersPath+"?vehicle_id="+otherID+"&months=1", member, "", "")
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.Reminders == nil || len(page.Reminders) != 0 || page.ProjectedOn == nil ||
		page.AsOf.Time.Format("2006-01-02") != today || page.ProjectedOn.Time.Format("2006-01-02") != projected {
		t.Fatal("missing workshop dates for an empty service schedule")
	}
}

func TestServiceIndicators(t *testing.T) {
	t.Parallel()
	h, db, member, _ := adminFixture(t)
	custom := func(size int, solid bool) string {
		t.Helper()
		img := image.NewNRGBA(image.Rect(0, 0, size, size))
		if !solid {
			img.Set(1, 1, color.NRGBA{R: 123, A: 255})
		}
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		b.WriteString("not part of the image")
		return base64.StdEncoding.EncodeToString(b.Bytes())
	}
	body := func(v string) string { return `{"name":"Track inspection","indicator_png":"` + v + `"}` }
	for _, bad := range []string{body(custom(65, false)), body(custom(4, true)), body("YQ=="), `{"name":"Custom","indicator":"work"}`,
		`{"name":"Example","indicator":"oil","indicator_png":"` + custom(3, false) + `"}`} {
		request(t, h, 422, "POST", servicesPath, member, testKey, bad)
	}
	data := body(custom(64, false))
	id := createdID(t, h, servicesPath, member, testKey, data)
	if createdID(t, h, servicesPath, member, testKey, data) != id {
		t.Fatal("indicator retry lost its receipt")
	}
	path := servicesPath + "/" + id
	r := request(t, h, 200, "GET", path, member, "", "")
	var saved work.Service
	if err := json.Unmarshal(r.Body.Bytes(), &saved); err != nil || saved.IndicatorPNG == nil || bytes.Contains(*saved.IndicatorPNG, []byte("not part")) {
		t.Fatal("expected a cleaned PNG")
	}
	img, err := png.Decode(bytes.NewReader(*saved.IndicatorPNG))
	if err != nil || color.NRGBAModel.Convert(img.At(1, 1)) != (color.NRGBA{255, 255, 255, 255}) {
		t.Fatal("expected a white silhouette")
	}
	version := r.Header().Get("ETag")
	request(t, h, 204, "PUT", path, member, version, r.Body.String())
	request(t, h, 204, "PUT", path, member, version, `{"name":"Track inspection","indicator":"brakes"}`)
	request(t, h, 412, "PUT", path, member, version, data)
	if _, err := db.Exec(t.Context(), "UPDATE services SET indicator='arbitrary' WHERE id=$1", id); err == nil {
		t.Fatal("database accepted unsupported symbol")
	}
}

func TestOwnershipDistance(t *testing.T) {
	t.Parallel()
	h, db, member, _ := adminFixture(t)
	if _, err := db.Exec(t.Context(), "UPDATE vehicles SET retired_on=NULL WHERE id=$1", carID); err != nil {
		t.Fatal(err)
	}
	first := createdID(t, h, readingPath, member, workKey(1), workVehicle+`"observed_on":"2025-01-01","unit":"mi","reading":10}`)
	createdID(t, h, readingPath, member, workKey(2), workVehicle+`"observed_on":"2025-01-02","unit":"mi","reading":110}`)
	open := createdID(t, h, workPath, member, workKey(3), simpleVisit+"}")
	check := func(want string) {
		t.Helper()
		var view store.Overview
		if err := json.Unmarshal(request(t, h, 200, "GET", overviewPath, member, "", "").Body.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		if view.OpenWorkCount != 1 || view.OpenWorkID == nil || view.OpenWorkID.String() != open || view.OpenWorkSummary != "Inspection" {
			t.Fatal("missing incomplete visit")
		}
		got := ""
		if view.DistanceOwned != nil {
			n, err := view.DistanceOwned.MarshalJSON()
			if err != nil {
				t.Fatal(err)
			}
			got = string(n)
		}
		if got != want {
			t.Fatalf("ownership distance %q, want %q", got, want)
		}
	}
	check("")
	path := fleetPath + "/" + carID
	request(t, h, 204, "PUT", path, member, workTag(t, h, path, member), `{"display_name":"Car","acquired_on":"2025-01-01","odometer_in_id":"`+first+`"}`)
	check("100.0000")
	for _, test := range []struct{ reading, want string }{
		{`"unit":"mi","reading":0,"origin":"synthetic"`, ""},
		{`"unit":"km","reading":10`, ""},
		{`"unit":"mi","reading":120`, ""},
		{`"unit":"mi","reading":110`, "0.0000"},
	} {
		path := readingPath + "/" + first
		request(t, h, 204, "PUT", path, member, workTag(t, h, path, member), workVehicle+`"observed_on":"2025-01-01",`+test.reading+`}`)
		check(test.want)
	}
}
