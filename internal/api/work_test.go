package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/work"
)

const (
	servicesPath = "/api/v1/services"
	shopsPath    = "/api/v1/workshops"
	crewPath     = "/api/v1/technicians"
	workPath     = "/api/v1/work-records"
	squawkPath   = "/api/v1/squawks"
	workList     = fleetPath + "/" + carID + "/work-records"
	creditList   = fleetPath + "/" + carID + "/service-credits"
	squawkList   = fleetPath + "/" + carID + "/squawks"
	workVehicle  = `{"vehicle_id":"` + carID + `",`
	simpleVisit  = workVehicle + `"summary":"Inspection","provider_kind":"in_house"`
	simpleReport = workVehicle + `"summary":"Check noise"`
)

func workKey(i int) string { return fmt.Sprintf("00000000-0000-0000-0000-%012d", i) }

func workTag(t *testing.T, h http.Handler, path, token string) string {
	t.Helper()
	tag := request(t, h, 200, "GET", path, token, "", "").Header().Get("ETag")
	if tag == "" {
		t.Fatal("expected version")
	}
	return tag
}

func TestWorkRecord(t *testing.T) {
	t.Parallel()
	h, db, member, admin := adminFixture(t)
	add := func(key int, path, body string) string {
		t.Helper()
		return createdID(t, h, path, member, workKey(key), body)
	}
	service := add(1, servicesPath, `{"name":"Oil change","description":"Engine oil and filter","indicator":"oil"}`)
	report := add(2, squawkPath, simpleReport+"}")
	in := add(3, readingPath, standalone)
	out := add(4, readingPath, strings.Replace(standalone, `"reading":0`, `"reading":9`, 1))
	var crew directoryResponse
	if err := json.Unmarshal(request(t, h, 200, "GET", crewPath, member, "", "").Body.Bytes(), &crew); err != nil || len(crew.Entries) != 2 {
		t.Fatalf("technician directory: %v", err)
	}
	tech := crew.Entries[0].ID.String()
	serviceList := `"services":[{"service_id":"` + service + `","notes":"Filter changed"}]`
	open := simpleVisit + `,"started_on":"2026-01-01","odometer_in_id":"` + in + `","technicians":["` + tech + `"],` + serviceList +
		`,"squawks":[{"squawk_id":"` + report + `","outcome":"No fault found"}]}`
	id := add(5, workPath, open)
	path := workPath + "/" + id
	tag := func() string { return workTag(t, h, path, member) }
	credits := func() []store.ServiceCredit {
		t.Helper()
		var result creditsResponse
		if err := json.Unmarshal(request(t, h, 200, "GET", creditList, member, "", "").Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result.Credits
	}
	if len(credits()) != 0 {
		t.Fatal("open job earned credit")
	}
	if got := add(5, workPath, open); got != id {
		t.Fatal("retry changed record ID")
	}
	request(t, h, 422, "DELETE", readingPath+"/"+in, admin, workTag(t, h, readingPath+"/"+in, admin), "")
	first := tag()
	request(t, h, 422, "PUT", path, member, first, simpleVisit+"}")
	finished := strings.TrimSuffix(open, "}") + `,"completed_on":"2026-01-02"}`
	request(t, h, 422, "PUT", path, member, first, finished)
	if len(credits()) != 0 || tag() != first {
		t.Fatal("missing outgoing reading changed the job or granted credit")
	}
	full := strings.TrimSuffix(finished, "}") + `,"odometer_out_id":"` + out + `"}`
	request(t, h, 204, "PUT", path, member, first, full)
	request(t, h, 412, "PUT", path, member, first, finished)
	if list := credits(); len(list) != 1 || list[0].OdometerReadingID == nil || list[0].OdometerReadingID.String() != out ||
		list[0].WorkRecordID.String() != id || list[0].ServiceID.String() != service || list[0].Notes != "Filter changed" {
		t.Fatal("incorrect completed service credit")
	}
	for _, filter := range []string{"lamp=oil&offset=0", "lamp=brakes", "lamp=service", "lamp=" + service, "lamp=oil&offset=1"} {
		result := request(t, h, 200, "GET", creditList+"?"+filter, member, "", "").Body.String()
		if filter == "lamp=oil&offset=0" {
			for _, want := range []string{`"service_name":"Oil change"`, `"reading":9`, `"unit":"mi"`, `"observed_on":"2026-01-01"`} {
				if !strings.Contains(result, want) {
					t.Fatalf("credit missing %s: %s", want, result)
				}
			}
		} else if !strings.Contains(result, `"credits":[]`) {
			t.Fatalf("unexpected match for %s: %s", filter, result)
		}
	}
	for _, filter := range []string{"lamp=", "lamp=oil&lamp=brakes", "lamp=tire", "lamp=oil&offset=-1", "lamp=oil&bad=x"} {
		request(t, h, 400, "GET", creditList+"?"+filter, member, "", "")
	}
	detail := request(t, h, 200, "GET", squawkPath+"/"+report, member, "", "")
	if !strings.Contains(detail.Body.String(), id) || !strings.Contains(detail.Body.String(), `"status":"reported"`) {
		t.Fatal("visit must link without closing the request")
	}
	request(t, h, 422, "DELETE", squawkPath+"/"+report, admin, detail.Header().Get("ETag"), "")
	var page visitsResponse
	if err := json.Unmarshal(request(t, h, 200, "GET", workList, member, "", "").Body.Bytes(), &page); err != nil || len(page.WorkRecords) != 1 ||
		len(page.WorkRecords[0].Technicians) != 1 || page.WorkRecords[0].Technicians[0].String() != tech || len(page.WorkRecords[0].Squawks) != 1 {
		t.Fatalf("incomplete visit history: %v", err)
	}
	// Editing link notes must preserve their creator, even after a removal.
	linkID := func() string {
		t.Helper()
		var key string
		if err := db.QueryRow(t.Context(), "SELECT id::text FROM work_record_services WHERE work_record_id=$1 AND deleted IS NULL", id).Scan(&key); err != nil {
			t.Fatal(err)
		}
		return key
	}
	before := linkID()
	clear := simpleVisit + `,"technicians":[],"services":[],"squawks":[]}`
	old := tag()
	request(t, h, 204, "PUT", path, member, old, clear)
	if len(credits()) != 0 || tag() == old {
		t.Fatal("link removal failed")
	}
	request(t, h, 204, "PUT", path, admin, tag(), full)
	if before != linkID() {
		t.Fatal("restoring credit created another link")
	}
	request(t, h, 204, "DELETE", servicesPath+"/"+service, admin, workTag(t, h, servicesPath+"/"+service, admin), "")
	request(t, h, 204, "PUT", path, member, tag(), strings.Replace(full, "Filter changed", "Corrected", 1))
	if list := credits(); len(list) != 1 || list[0].Notes != "Corrected" {
		t.Fatal("retiring a service lost history")
	}
	request(t, h, 422, "POST", workPath, member, workKey(6), full)
	request(t, h, 204, "DELETE", path, admin, tag(), "")
	if len(credits()) != 0 {
		t.Fatal("withdrawn job earned credit")
	}
	request(t, h, 404, "GET", path, member, "", "")
	request(t, h, 200, "GET", squawkPath+"/"+report, member, "", "")
	request(t, h, 204, "DELETE", readingPath+"/"+in, admin, workTag(t, h, readingPath+"/"+in, admin), "")
}

func TestWorkCompletionReadings(t *testing.T) {
	t.Parallel()
	h, _, member, _ := adminFixture(t)
	in := createdID(t, h, readingPath, member, workKey(1), standalone)
	estimate := createdID(t, h, readingPath, member, workKey(2),
		strings.TrimSuffix(standalone, "}")+`,"origin":"synthetic"}`)
	service := createdID(t, h, servicesPath, member, workKey(3), `{"name":"Inspection"}`)
	history := simpleVisit + `,"completed_on":"2026-01-01","odometer_in_id":"` + in + `","services":[{"service_id":"` + service + `"}]}`
	path := workPath + "/" + createdID(t, h, workPath, member, workKey(4), history)
	request(t, h, 204, "PUT", path, member, workTag(t, h, path, member), strings.Replace(history, "Inspection", "Checked", 1))
	if body := request(t, h, 200, "GET", creditList, member, "", "").Body.String(); !strings.Contains(body, in) {
		t.Fatal("historical completion lost intake fallback")
	}
	open := simpleVisit + `,"odometer_out_id":"` + estimate + `"}`
	path = workPath + "/" + createdID(t, h, workPath, member, workKey(5), open)
	version := workTag(t, h, path, member)
	closeJob := strings.TrimSuffix(open, "}") + `,"completed_on":"2026-01-01"}`
	request(t, h, 422, "PUT", path, member, version, closeJob)
	request(t, h, 204, "PUT", path, member, version, strings.Replace(closeJob, estimate, in, 1))
}

func TestExternalVisit(t *testing.T) {
	t.Parallel()
	h, db, member, admin := adminFixture(t)
	shop := createdID(t, h, shopsPath, member, testKey, `{"name":"Independent","notes":"Example"}`)
	meter := createdID(t, h, readingPath, member, fillKey, standalone)
	receipt := workVehicle + `"provider_kind":"external","workshop_id":"` + shop + `","summary":"Annual visit","notes":"Example",
        "started_on":"2026-01-02","completed_on":"2026-01-05","odometer_in_id":"` + meter + `","odometer_out_id":"` + meter + `",
        "invoice_number":"0007-A","cost":0.0000,"currency":"USD","payment_source":"card","payment_wallet":"example",
        "card_present":false,"work_kind":"repair","expected":false}`
	id := createdID(t, h, workPath, member, nextKey, receipt)
	path := workPath + "/" + id
	check := func(input string) string {
		t.Helper()
		var raw []byte
		if err := db.QueryRow(t.Context(), `SELECT to_jsonb(w)-ARRAY['id','added','changed','deleted','added_by','changed_by']
            FROM work_records w WHERE id=$1`, id).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		res := request(t, h, 200, "GET", path, member, "", "")
		want := fields(t, []byte(input))
		if len(want) != reflect.TypeFor[work.Visit]().NumField() || !reflect.DeepEqual(want, fields(t, raw)) || !reflect.DeepEqual(want, fields(t, res.Body.Bytes())) {
			t.Fatal("work fields changed during storage")
		}
		return res.Header().Get("ETag")
	}
	edit := strings.NewReplacer("0.0000", "100.1234", "USD", "CAD", "card\"", "cash\"", "false", "true", "Annual", "Prior", "Example", "Comment").Replace(receipt)
	request(t, h, 204, "PUT", path, member, check(receipt), edit)
	check(edit)
	request(t, h, 204, "DELETE", shopsPath+"/"+shop, admin, workTag(t, h, shopsPath+"/"+shop, admin), "")
	request(t, h, 422, "POST", workPath, member, workKey(9), receipt)
	request(t, h, 204, "PUT", path, member, check(edit), receipt)
	check(receipt)
}

func TestWorkRollback(t *testing.T) {
	t.Parallel()
	h, db, member, _ := historyFixture(t)
	report := createdID(t, h, squawkPath, member, testKey, strings.Replace(simpleReport+"}", carID, otherID, 1))
	for _, body := range []string{
		simpleVisit + `,"technicians":["` + otherID + `"]}`,
		simpleVisit + `,"services":[{"service_id":"` + otherID + `"}]}`,
		simpleVisit + `,"squawks":[{"squawk_id":"` + report + `"}]}`,
		simpleVisit + `,"odometer_in_id":"` + otherID + `"}`,
	} {
		request(t, h, 422, "POST", workPath, member, fillKey, body)
	}
	var count int
	if err := db.QueryRow(t.Context(), "SELECT count(*) FROM work_records").Scan(&count); err != nil || count != 0 {
		t.Fatalf("partial visit persisted: %v", err)
	}
	path := workPath + "/" + createdID(t, h, workPath, member, fillKey, simpleVisit+"}")
	tag := workTag(t, h, path, member)
	move := `{"vehicle_id":"` + otherID + `"}`
	request(t, h, 422, "PUT", path, member, tag, strings.Replace(simpleVisit+"}", carID, otherID, 1))
	request(t, h, 204, "PATCH", path, member, tag, move)
	request(t, h, 412, "PATCH", path, member, tag, move)
}

// Substitute real receipts into the synthetic explorer examples and walk a
// dashboard report through a dealer visit, completion and explicit closure.
func TestWorkshopExamples(t *testing.T) {
	t.Parallel()
	h, _, member, admin := adminFixture(t)
	paths := readReference(t).Paths
	replacements := []string{paths["/vehicles/{id}"]["get"].example("path", "id"), carID}
	reading := createdID(t, h, readingPath, member, workKey(101), standalone)
	replacements = append(replacements, paths["/odometer-readings/{id}"]["get"].example("path", "id"), reading)
	example := func(op operation) string {
		return strings.NewReplacer(replacements...).Replace(op.RequestBody.Content["application/json"].Example.String())
	}
	resources := map[string]string{}
	for _, name := range []string{"/services", "/workshops", "/squawks", "/service-schedules", "/work-records"} {
		post := paths[name]["post"]
		id := createdID(t, h, "/api/v1"+name, member, post.example("header", "Idempotency-Key"), example(post))
		detail := paths[name+"/{id}"]
		replacements = append(replacements, detail["get"].example("path", "id"), id)
		path := "/api/v1" + name + "/" + id
		resources[name] = path
		version := workTag(t, h, path, member)
		request(t, h, 204, "PUT", path, member, version, example(detail["put"]))
		request(t, h, 412, "PUT", path, member, version, example(detail["put"]))
	}
	path := resources["/squawks"]
	request(t, h, 204, "PATCH", path, member, workTag(t, h, path, member), example(paths["/squawks/{id}"]["patch"]))
	if !strings.Contains(request(t, h, 200, "GET", path, member, "", "").Body.String(), `"status":"closed"`) {
		t.Fatal("decision example did not close request")
	}
	if !strings.Contains(request(t, h, 200, "GET", creditList, member, "", "").Body.String(), "Filter replaced") {
		t.Fatal("visit example did not earn service credit")
	}
	for _, name := range []string{"/services", "/workshops"} {
		path := resources[name]
		request(t, h, 204, "DELETE", path, admin, workTag(t, h, path, member), "")
		request(t, h, 404, "GET", path, member, "", "")
		listing := request(t, h, 200, "GET", "/api/v1"+name, member, "", "")
		if !strings.Contains(listing.Body.String(), `"inactive":true`) {
			t.Fatal("retired entry missing from directory")
		}
	}
}

func TestWorkshopViewer(t *testing.T) {
	t.Parallel()
	h, db, viewer, member := historyFixture(t)
	job := createdID(t, h, workPath, member, testKey, simpleVisit+"}")
	q := createdID(t, h, squawkPath, member, nextKey, simpleReport+"}")
	if _, err := db.Exec(t.Context(), "UPDATE users SET role='viewer' WHERE username='tech'"); err != nil {
		t.Fatal(err)
	}
	for _, url := range []string{servicesPath, shopsPath, crewPath, squawkPath, squawkList, creditList, workList, workPath + "/" + job, squawkPath + "/" + q} {
		request(t, h, 401, "GET", url, "", "", "")
		request(t, h, 200, "GET", url, viewer, "", "")
		request(t, h, 400, "GET", url+"?extra=1", viewer, "", "")
	}
}
