package api

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const (
	expensePath = "/api/v1/expenses"
	expenseList = fleetPath + "/" + carID + "/expenses"
	costList    = fleetPath + "/" + carID + "/work-costs"
)

func TestExpenseEvidence(t *testing.T) {
	t.Parallel()
	h, _, member, admin := adminFixture(t)
	event := createdID(t, h, eventsPath, member, workKey(1), trackPlan)
	trip := eventsPath + "/" + event
	purchase := workVehicle + `"incurred_on":"2025-12-01","description":"Advance entry","category":"Track fees","vendor":"Example Club","expected":false,"cost":125.5125,"currency":"CAD","payment_source":"Club card","payment_wallet":"Wallet","card_present":false,"notes":"Nonrefundable"`
	linked := purchase + `,"event_id":"` + event + `"}`
	request(t, h, 422, "POST", expensePath, member, workKey(2), strings.Replace(linked, carID, otherID, 1))
	id := createdID(t, h, expensePath, member, workKey(2), linked)
	path := expensePath + "/" + id
	get := func(url string) string {
		t.Helper()
		return request(t, h, 200, "GET", url, member, "", "").Body.String()
	}
	var page expensesResponse
	if err := json.Unmarshal([]byte(get(expenseList)), &page); err != nil || len(page.Expenses) != 1 || page.Expenses[0].ID.String() != id {
		t.Fatalf("missing standalone expense: %v", err)
	}
	history, err := json.Marshal(page.Expenses[0].Expense)
	if err != nil {
		t.Fatal(err)
	}
	detail := fields(t, []byte(get(path)))
	listed := fields(t, history)
	for name, value := range fields(t, []byte(linked)) {
		if string(detail[name]) != string(value) || string(listed[name]) != string(value) {
			t.Errorf("expense field %s changed", name)
		}
	}
	tag := workTag(t, h, path, member)
	request(t, h, 409, "POST", expensePath, member, workKey(2), purchase+"}")
	request(t, h, 422, "PATCH", path, member, tag, moveHistory)
	request(t, h, 422, "DELETE", trip, admin, workTag(t, h, trip, admin), "")
	file := sendFile(t, h, 201, member, workKey(3), "file", "original")
	body := `{"media_id":"` + file + `","expense_id":"` + id + `"}`
	link := createdID(t, h, attachmentPath, member, workKey(4), body)
	url := attachmentPath + "/" + link
	request(t, h, 422, "PUT", url, member, workTag(t, h, url, member), strings.Replace(body, id, otherID, 1))
	request(t, h, 422, "PUT", path, member, tag, strings.Replace(purchase+"}", carID, otherID, 1))
	request(t, h, 204, "PUT", path, member, tag, purchase+"}")
	request(t, h, 204, "DELETE", trip, admin, workTag(t, h, trip, admin), "")
	request(t, h, 422, "PUT", path, member, workTag(t, h, path, member), linked)
	request(t, h, 412, "PATCH", path, member, tag, moveHistory)
	request(t, h, 204, "PATCH", path, member, workTag(t, h, path, member), moveHistory)
	if strings.Contains(get(expenseList), id) || strings.Contains(get(attachmentList), link) ||
		!strings.Contains(get(strings.Replace(expenseList, carID, otherID, 1)), id) ||
		!strings.Contains(get(strings.Replace(attachmentList, carID, otherID, 1)), link) {
		t.Fatal("expense and receipt did not move together")
	}
	tag = workTag(t, h, path, member)
	request(t, h, 403, "DELETE", path, member, tag, "")
	request(t, h, 204, "DELETE", path, admin, tag, "")
	request(t, h, 404, "GET", path, member, "", "")
	request(t, h, 404, "GET", url, member, "", "")
	request(t, h, 422, "POST", attachmentPath, member, workKey(5), body)
	request(t, h, 200, "GET", mediaPath+"/"+file+"/content", member, "", "")
	if createdID(t, h, expensePath, member, workKey(2), linked) != id {
		t.Fatal("lost expense retry receipt after withdrawal")
	}
}

func TestExpenseExamples(t *testing.T) {
	t.Parallel()
	h, db, viewer, member := historyFixture(t)
	paths := readReference(t).Paths
	example := func(op operation) string {
		return strings.Replace(op.RequestBody.Content["application/json"].Example.String(), paths["/vehicles/{id}"]["get"].example("path", "id"), carID, 1)
	}
	post := paths["/expenses"]["post"]
	path := expensePath + "/" + createdID(t, h, expensePath, member, post.example("header", "Idempotency-Key"), example(post))
	request(t, h, 204, "PUT", path, member, workTag(t, h, path, member), example(paths["/expenses/{id}"]["put"]))
	base := workVehicle + `"description":"Coverage","incurred_on":"2026-04-01"`
	for _, body := range []string{strings.Replace(base, "Coverage", " ", 1), strings.Replace(base, "2026-04-01", "infinity", 1), base + `,"cost":-1`, base + `,"category":" "`, base + `,"currency":"usd"`} {
		request(t, h, 422, "POST", expensePath, member, testKey, body+"}")
	}
	createdID(t, h, expensePath, member, testKey, base+"}")
	createdID(t, h, expensePath, member, nextKey, base+`,"cost":0}`)
	if _, err := db.Exec(t.Context(), "UPDATE users SET role='viewer' WHERE username='tech'"); err != nil {
		t.Fatal(err)
	}
	var page expensesResponse
	if err := json.Unmarshal(request(t, h, 200, "GET", expenseList, viewer, "", "").Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Expenses) != 3 || page.Expenses[0].Cost == nil || page.Expenses[0].Cost.Int.Sign() != 0 || page.Expenses[1].Cost != nil || page.Expenses[2].Notes == "" {
		t.Fatal("expected same-day costs in reverse ID order with free and unknown distinct")
	}
	request(t, h, 200, "GET", costList, viewer, "", "")
	request(t, h, 403, "POST", expensePath, viewer, testKey, base+"}")
	request(t, h, 403, "PUT", path, viewer, workTag(t, h, path, viewer), base+"}")
	request(t, h, 403, "PATCH", path, viewer, workTag(t, h, path, viewer), moveHistory)
}

func TestVisitSplit(t *testing.T) {
	t.Parallel()
	h, db, member, admin := adminFixture(t)
	service := createdID(t, h, servicesPath, member, workKey(1), `{"name":"Oil service"}`)
	bill := simpleVisit + `,"work_kind":"mixed","expected":true,"cost":100.0001,"currency":"USD","completed_on":"2026-01-01","services":[{"service_id":"` + service + `"}]`
	allocation := bill + `,"splits":[{"amount":75,"work_kind":"maintenance","expected":true},{"amount":25.0001,"work_kind":"repair","expected":false}]}`
	id := createdID(t, h, workPath, member, workKey(2), allocation)
	path := workPath + "/" + id
	get := func(url string) string {
		t.Helper()
		return request(t, h, 200, "GET", url, member, "", "").Body.String()
	}
	rows := get(costList)
	if strings.Count(rows, id) != 2 || strings.Count(rows, `"split_status":"split"`) != 2 || strings.Count(rows, `"currency":"USD"`) != 2 ||
		!strings.Contains(rows, `"work_kind":"repair","expected":false,"cost":25.0001`) || !strings.Contains(rows, `"work_kind":"maintenance","expected":true,"cost":75`) ||
		strings.Count(get(creditList), id) != 1 || !strings.Contains(get(workList), `"splits":[`) {
		t.Fatal("one invoice should yield two shares and one service credit")
	}
	tag := workTag(t, h, path, member)
	request(t, h, 422, "PUT", path, member, tag, bill+"}")
	request(t, h, 422, "PUT", path, member, tag, strings.Replace(allocation, "25.0001", "25", 1))
	request(t, h, 409, "POST", workPath, member, workKey(2), bill+"}")
	request(t, h, 204, "PUT", path, admin, tag, get(path))
	var ok bool
	err := db.QueryRow(t.Context(), `SELECT count(*)=2 AND bool_and(s.deleted IS NULL AND s.added_by=w.added_by)
          FROM work_record_splits s JOIN work_records w ON w.id=s.work_record_id
          WHERE s.work_record_id=$1`, id).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("round trip changed allocations or their authors: %v", err)
	}
	next := strings.Replace(allocation, `,"work_kind":"repair","expected":false`, "", 1)
	request(t, h, 204, "PUT", path, admin, tag, next)
	request(t, h, 412, "PUT", path, member, tag, allocation)
	rows = get(costList)
	if strings.Count(rows, `"expected"`) != 1 || strings.Count(rows, `"work_kind"`) != 1 {
		t.Fatal("unclassified share inherited the visit classification")
	}
	request(t, h, 204, "PUT", path, member, workTag(t, h, path, member), bill+`,"splits":[]}`)
	rows = get(costList)
	if strings.Count(rows, id) != 1 || !strings.Contains(rows, `"cost":100.0001,"split_status":"unsplit"`) || strings.Contains(get(path), `"splits"`) {
		t.Fatal("cleared shares still counted")
	}
	request(t, h, 204, "PUT", path, member, workTag(t, h, path, member), allocation)
	request(t, h, 204, "DELETE", path, admin, workTag(t, h, path, admin), "")
	if strings.Contains(get(costList), id) || strings.Contains(get(creditList), id) {
		t.Fatal("withdrawn work remained in reports")
	}
}

// Fail the last insert after the visit and links were already changed.
func TestSplitRollback(t *testing.T) {
	t.Parallel()
	h, db, member, _ := adminFixture(t)
	before := simpleVisit + `,"cost":100,"splits":[{"amount":30},{"amount":70}]}`
	id := createdID(t, h, workPath, member, workKey(1), before)
	path := workPath + "/" + id
	tag := workTag(t, h, path, member)
	if _, err := db.Exec(t.Context(), "ALTER TABLE work_record_splits ADD CHECK (amount <> 60)"); err != nil {
		t.Fatal(err)
	}
	service := createdID(t, h, servicesPath, member, workKey(2), `{"name":"Inspection"}`)
	out := createdID(t, h, readingPath, member, workKey(3), standalone)
	edit := simpleVisit + `,"odometer_out_id":"` + out + `","cost":110,"completed_on":"2026-02-01","services":[{"service_id":"` + service + `"}],"splits":[{"amount":50},{"amount":60}]}`
	request(t, h, 500, "PUT", path, member, tag, edit)
	if workTag(t, h, path, member) != tag || strings.Contains(request(t, h, 200, "GET", creditList, member, "", "").Body.String(), id) {
		t.Fatal("failed allocation changed the visit or its service credit")
	}
	request(t, h, 204, "PATCH", path, member, tag, moveHistory)
	lost := request(t, h, 200, "GET", costList, member, "", "").Body.String()
	moved := request(t, h, 200, "GET", strings.Replace(costList, carID, otherID, 1), member, "", "").Body.String()
	if strings.Contains(lost, id) || strings.Count(moved, id) != 2 || !strings.Contains(moved, `"cost":30`) || !strings.Contains(moved, `"cost":70`) {
		t.Fatal("original allocation did not follow its visit")
	}
}

func TestVisitSizeLimit(t *testing.T) {
	t.Parallel()
	h, _, member, _ := historyFixture(t)
	// Each 1 becomes 1.0000. The POST fits but its GET would exceed 64 KiB.
	shares := strings.Repeat(`{"amount":1},`, 4499) + `{"amount":1}`
	body := simpleVisit + `,"cost":4500,"splits":[` + shares + `]}`
	res := request(t, h, 422, "POST", workPath, member, testKey, body)
	if !strings.Contains(res.Body.String(), "64 KiB") {
		t.Fatal("missing visit size explanation")
	}
	// The rejected visit must leave the key available and no report rows.
	createdID(t, h, workPath, member, testKey, simpleVisit+"}")
	rows := request(t, h, 200, "GET", costList, member, "", "")
	if strings.Count(rows.Body.String(), `"work_record_id"`) != 1 {
		t.Fatal("oversized visit left costs behind")
	}
}

func TestCostReplacementSizes(t *testing.T) {
	t.Parallel()
	h, _, member, editor := historyFixture(t)
	for i, tc := range []struct{ path, record string }{
		{workPath, simpleVisit + `,"cost":3,"splits":[{"amount":1},{"amount":2}]`},
		{expensePath, workVehicle + `"incurred_on":"2026-04-01","description":"Coverage","cost":1`},
	} {
		t.Run(tc.path, func(t *testing.T) {
			// Include an escaped character so the size check has to account
			// for both JSON encoding and the database decimal scale.
			prefix := tc.record + `,"notes":"<`
			key := workKey(i + 1)
			request(t, h, 422, "POST", tc.path, member, key, prefix+strings.Repeat("<", 11000)+`"}`)
			path := tc.path + "/" + createdID(t, h, tc.path, member, key, prefix+`"}`)
			get := request(t, h, 200, "GET", path, member, "", "")
			tag := get.Header().Get("ETag")
			padded := prefix + strings.Repeat("a", (64<<10)-get.Body.Len())
			request(t, h, 422, "PUT", path, editor, tag, padded+`a"}`)
			if workTag(t, h, path, member) != tag {
				t.Fatal("oversized replacement changed the record")
			}
			request(t, h, 204, "PUT", path, editor, tag, padded+`"}`)
			saved := request(t, h, 200, "GET", path, member, "", "")
			if saved.Body.Len() != 64<<10 {
				t.Fatalf("expected a 64 KiB response, got %d bytes", saved.Body.Len())
			}
			tag = saved.Header().Get("ETag")
			request(t, h, 413, "PUT", path, editor, tag, saved.Body.String()+" ")
			request(t, h, 204, "PUT", path, editor, tag, saved.Body.String())
		})
	}
}

func TestOverviewRecordedCosts(t *testing.T) {
	t.Parallel()
	h, _, member, admin := adminFixture(t)
	add := func(i int, path, body string) string {
		t.Helper()
		return createdID(t, h, path, member, workKey(i), body)
	}
	add(1, fillPath, minimalFill+`,"cost":0,"currency":"CAD"}`)
	add(2, workPath, simpleVisit+`,"completed_on":"2025-02-01","cost":10.1125,"currency":"USD","splits":[{"amount":10},{"amount":0.1125}]}`)
	add(3, workPath, simpleVisit+`,"cost":180,"currency":"USD"}`)
	add(4, expensePath, workVehicle+`"incurred_on":"2025-02-01","description":"Toll","cost":4,"currency":"USD"}`)
	add(5, registrationPath, workVehicle+`"expires_on":"2025-02-01","cost":25,"currency":"USD"}`)
	add(6, fillPath, minimalFill+`,"currency":"USD"}`)
	add(7, workPath, simpleVisit+`,"completed_on":"2025-02-02","cost":99}`)
	add(8, workPath, strings.Replace(simpleVisit, carID, otherID, 1)+`,"completed_on":"2025-02-02","cost":120,"currency":"USD"}`)
	path := workPath + "/" + add(9, workPath, simpleVisit+`,"completed_on":"2025-02-02","cost":42,"currency":"USD"}`)
	request(t, h, 204, "DELETE", path, admin, workTag(t, h, path, member), "")
	add(10, fillPath, minimalFill+`,"cost":11.125,"currency":"EUR"}`)
	add(11, fillPath, minimalFill+`,"cost":8.50,"currency":"EUR"}`)
	add(12, fillPath, minimalFill+`,"cost":42}`)
	add(13, fillPath, strings.Replace(minimalFill, carID, otherID, 1)+"}")
	path = fillPath + "/" + add(14, fillPath, minimalFill+`,"cost":24,"currency":"USD"}`)
	request(t, h, 204, "DELETE", path, admin, workTag(t, h, path, member), "")
	var view struct {
		Costs []map[string]any `json:"recorded_costs"`
	}
	if err := json.Unmarshal(request(t, h, 200, "GET", overviewPath, member, "", "").Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	want := []map[string]any{
		{"currency": "CAD", "records": 1.0, "fuel_records": 1.0, "fuel_total": 0.0, "recorded_total": 0.0},
		{"currency": "EUR", "records": 2.0, "fuel_records": 2.0, "fuel_total": 19.625, "recorded_total": 19.625},
		{"currency": "USD", "records": 3.0, "fuel_records": 0.0, "work_total": 10.1125, "registration_total": 25.0, "expense_total": 4.0, "recorded_total": 39.1125},
		{"records": 3.0, "fuel_records": 2.0},
	}
	if !reflect.DeepEqual(view.Costs, want) {
		t.Fatalf("recorded costs = %v, want %v", view.Costs, want)
	}
}
