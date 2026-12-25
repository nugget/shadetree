package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// An imported weekend can have a fill after checkout and a reading explicitly
// linked to preparation. Neither should change which reading marks the finish.
func TestEventReadingEvidence(t *testing.T) {
	t.Parallel()
	h, db, member, admin := adminFixture(t)
	add := func(i int, path, body string) string {
		t.Helper()
		return createdID(t, h, path, member, workKey(i), body)
	}
	start := add(1, readingPath, workVehicle+`"observed_on":"2026-01-02","reading":100,"unit":"mi","origin":"reported"}`)
	end := add(2, readingPath, workVehicle+`"observed_on":"2026-01-02","reading":120,"unit":"mi","origin":"synthetic"}`)
	earlier := add(3, readingPath, standalone)
	other := add(4, readingPath, strings.NewReplacer(carID, otherID, "01-01", "01-02").Replace(standalone))
	fill := add(5, fillPath, strings.Replace(minimalFill, "01-01", "01-02", 1)+`,"odometer":{"reading":150,"unit":"mi","origin":"observed"}}`)
	get := func(path string) string {
		t.Helper()
		return request(t, h, 200, "GET", path, member, "", "").Body.String()
	}
	purchase := fields(t, []byte(get(fillPath+"/"+fill)))
	meter := strings.Trim(string(purchase["odometer_reading_id"]), `"`)
	if meter == "" || !strings.Contains(get(fillList), `"origin":"observed"`) {
		t.Fatal("lost observed fuel reading")
	}
	const day = `{"name":"Club day","kind":"track_day","started_on":"2026-01-02","finished_on":"2026-01-02","vehicles":[{"vehicle_id":"` + carID + `","attended":true`
	const rest = `},{"vehicle_id":"` + otherID + `","planned":true}]}`
	link := func(id, role string) string {
		if role != "" {
			role = `,"role":"` + role + `"`
		}
		return `{"odometer_reading_id":"` + id + `"` + role + `}`
	}
	body := func(links ...string) string {
		return day + `,"odometer_readings":[` + strings.Join(links, ",") + "]" + rest
	}
	a, b, c := link(start, "start"), link(end, "finish"), link(earlier, "")
	for _, bad := range []string{body(a, a), body(b, link(start, "finish")), body(c, c), body(a, link(start, "")), body(link(other, "")), body(link(end, "after")), body(`{}`)} {
		request(t, h, 422, "POST", eventsPath, member, workKey(6), bad)
	}
	path := eventsPath + "/" + add(6, eventsPath, body(b, c, a))
	history := path + "/odometer-readings"
	request(t, h, 401, "GET", history, "", "", "")
	tag := workTag(t, h, path, member)
	if !strings.Contains(get(path), strings.Join([]string{a, c, b}, ",")) {
		t.Fatal("missing or unordered explicit links")
	}
	request(t, h, 204, "PUT", path, member, tag, get(path))
	if workTag(t, h, path, member) != tag {
		t.Fatal("no-op changed event version")
	}
	page := get(history)
	for _, id := range []string{start, end, meter} {
		if strings.Count(page, id) != 1 {
			t.Fatal("expected one copy of each in-window reading")
		}
	}
	if strings.Contains(page, earlier) || strings.Contains(page, other) || !strings.Contains(page, `"origin":"synthetic"`) || !strings.Contains(page, `"origin":"reported"`) {
		t.Fatal("incorrect event window, vehicle or origin")
	}
	for _, id := range []string{start, end, earlier} {
		url := readingPath + "/" + id
		request(t, h, 422, "DELETE", url, admin, workTag(t, h, url, admin), "")
	}
	// A rejected new link rolls back removal of the old links too.
	request(t, h, 422, "PUT", path, member, tag, body(link(other, "start")))
	if workTag(t, h, path, member) != tag {
		t.Fatal("partial event edit")
	}
	request(t, h, 204, "PUT", path, member, tag, body(link(end, "start"), link(end, "finish")))
	request(t, h, 412, "PUT", path, member, tag, body(a, b))
	request(t, h, 204, "PUT", path, member, workTag(t, h, path, member), body(a, b, c))
	var good bool
	if err := db.QueryRow(t.Context(), `SELECT count(*)=4 AND count(*) FILTER (WHERE deleted IS NULL)=3
        AND bool_and(added_by IS NOT NULL) FROM event_odometer_readings`).Scan(&good); err != nil || !good {
		t.Fatalf("restored links lost identity or attribution: %v", err)
	}
	// The same observation can appear on the road trip with no explicit links.
	trip := eventsPath + "/" + add(7, eventsPath, tripPlan+`,"started_on":"2026-01-01","finished_on":"2026-01-03"}`)
	if !strings.Contains(get(trip+"/odometer-readings"), meter) || strings.Contains(get(trip), meter) {
		t.Fatal("date match wrote an explicit link or lost a fill")
	}
	request(t, h, 204, "PUT", path, member, workTag(t, h, path, member), strings.Replace(body(a, b, c), `"planned":true`, `"attended":true`, 1))
	if !strings.Contains(get(history), other) {
		t.Fatal("missing second attendee")
	}
	request(t, h, 204, "PUT", path, member, workTag(t, h, path, member), strings.Replace(body(a, b, c), `"planned":true`, `"attended":false`, 1))
	if strings.Contains(get(history), other) {
		t.Fatal("matched known absence")
	}
	request(t, h, 204, "DELETE", path, admin, workTag(t, h, path, admin), "")
	request(t, h, 404, "GET", history, member, "", "")
	url := readingPath + "/" + start
	request(t, h, 204, "DELETE", url, admin, workTag(t, h, url, admin), "")
	if strings.Contains(get(trip+"/odometer-readings"), start) || !strings.Contains(get(fillPath+"/"+fill), meter) {
		t.Fatal("withdrawal left a date match or altered the exact fuel link")
	}
}

func TestEventReadingPages(t *testing.T) {
	t.Parallel()
	h, db, user, _ := historyFixture(t)
	if _, err := db.Exec(t.Context(), `INSERT INTO odometer_readings(vehicle_id,observed_on,reading,unit,observed_at,time_zone)
        SELECT $1,'2026-01-02',n,'mi',timestamptz '2026-01-02 23:30-08'+n*interval '1 second','-08:00'
        FROM generate_series(1,51) n`, carID); err != nil {
		t.Fatal(err)
	}
	path := eventsPath + "/" + createdID(t, h, eventsPath, user, testKey, tripPlan+"}")
	page := func(suffix string) readingsResponse {
		t.Helper()
		var got readingsResponse
		if err := json.Unmarshal(request(t, h, 200, "GET", path+"/odometer-readings"+suffix, user, "", "").Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	if len(page("").Readings) != 0 {
		t.Fatal("plan claimed history")
	}
	started := tripPlan + `,"started_on":"2026-01-02"`
	request(t, h, 204, "PUT", path, user, workTag(t, h, path, user), started+"}")
	if len(page("").Readings) != 0 {
		t.Fatal("one date claimed history")
	}
	request(t, h, 204, "PUT", path, user, workTag(t, h, path, user), started+`,"finished_on":"2026-01-02"}`)
	first, last := page(""), page("?offset=50")
	if len(first.Readings) != 50 || first.NextOffset == nil || *first.NextOffset != 50 || first.Readings[0].ObservedAt.Second() != 51 ||
		len(last.Readings) != 1 || last.NextOffset != nil || last.Readings[0].ObservedAt.Second() != 1 {
		t.Fatal("incorrect local dates or event reading pagination")
	}
}

func TestReadingOriginAndFuel(t *testing.T) {
	t.Parallel()
	h, _, member, _ := adminFixture(t)
	withOrigin := func(value string) string {
		return strings.TrimSuffix(standalone, "}") + `,"origin":"` + value + `"}`
	}
	request(t, h, 422, "POST", readingPath, member, testKey, withOrigin("guess"))
	id := createdID(t, h, readingPath, member, testKey, withOrigin("synthetic"))
	request(t, h, 409, "POST", readingPath, member, testKey, withOrigin("observed"))
	meter := readingPath + "/" + id
	link := minimalFill + `,"odometer_reading_id":"` + id + `"`
	request(t, h, 422, "POST", fillPath, member, fillKey, link+"}")
	request(t, h, 422, "POST", fillPath, member, fillKey, minimalFill+`,"odometer":{"reading":0,"unit":"mi","origin":"synthetic"}}`)
	path := fillPath + "/" + createdID(t, h, fillPath, member, fillKey, minimalFill+"}")
	tag := func(url string) string { return workTag(t, h, url, member) }
	request(t, h, 422, "PUT", path, member, tag(path), link+"}")
	orig := tag(meter)
	request(t, h, 204, "PUT", meter, member, orig, withOrigin("reported"))
	if tag(meter) == orig {
		t.Fatal("origin changed without advancing the reading version")
	}
	request(t, h, 204, "PUT", path, member, tag(path), link+"}")
	current := tag(meter)
	request(t, h, 422, "PUT", meter, member, current, withOrigin("synthetic"))
	pair := fmt.Sprintf(`%s,"cost":53,"odometer_reading":%s,"odometer_reading_etag":%q}`, link, withOrigin("synthetic"), current)
	before := tag(path)
	request(t, h, 422, "PUT", path, member, before, pair)
	if tag(meter) != current || tag(path) != before {
		t.Fatal("failed reclassification modified the purchase or meter")
	}
	request(t, h, 204, "PUT", path, member, before, minimalFill+"}")
	request(t, h, 204, "PUT", meter, member, current, withOrigin("synthetic"))
}

func TestReconstructedServiceAndTireMileage(t *testing.T) {
	t.Parallel()
	h, db, member, _ := adminFixture(t)
	if _, err := db.Exec(t.Context(), "UPDATE vehicles SET retired_on=NULL WHERE id=$1", carID); err != nil {
		t.Fatal(err)
	}
	add := func(i int, path, body string) string {
		t.Helper()
		return createdID(t, h, path, member, workKey(i), body)
	}
	a := makeAssembly(t, h, member, 1, "Street", "")
	start := wheelMeter(t, h, member, 1, 1000)
	add(4, changesPath, wheelSwap(1, start, a.fitted("left_front")))
	body := workVehicle + `"observed_on":"2026-01-03","reading":1100,"unit":"mi","origin":"synthetic"}`
	end := add(5, readingPath, body)
	add(6, changesPath, wheelSwap(3, end, `{"position":"left_front","remove":true}`))
	service := add(7, servicesPath, `{"name":"Check brakes"}`)
	rule := add(8, schedulesPath, workVehicle+`"service_id":"`+service+`","source":"owner","enabled":true,"distance_unit":"mi","schedule_kind":"rolling","interval_distance":500}`)
	add(9, workPath, simpleVisit+`,"completed_on":"2026-01-03","odometer_out_id":"`+end+`","services":[{"service_id":"`+service+`"}]}`)
	wheelMeter(t, h, member, 4, 1300)
	if r := fleetReminders(t, h, member)[rule]; r.Status != "unknown" || r.DueOdometer != nil {
		t.Fatal("synthetic service baseline established mileage")
	}
	checkMileage(t, h, member, a.tire, "", true, false)
	path := readingPath + "/" + end
	request(t, h, 204, "PUT", path, member, workTag(t, h, path, member), strings.Replace(body, "synthetic", "observed", 1))
	if r := fleetReminders(t, h, member)[rule]; r.DueOdometer == nil {
		t.Fatal("verified checkout did not establish the service baseline")
	}
	checkMileage(t, h, member, a.tire, "100.0000", false, false)
}
