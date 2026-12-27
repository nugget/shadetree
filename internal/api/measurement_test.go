package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/measurement"
)

const (
	metricsPath = "/api/v1/metrics"
	setsPath    = "/api/v1/measurement-sets"
	setList     = fleetPath + "/" + carID + "/measurement-sets"
	sampleDay   = workVehicle + `"observed_on":"2026-02-03",`
	quantity    = `{"name":"Concentration","result_kind":"numeric"}`
	finding     = `{"name":"Crack observed","result_kind":"boolean"}`
)

func readSet(t *testing.T, h http.Handler, path, token string) (measurement.Set, string) {
	t.Helper()
	response := request(t, h, 200, "GET", path, token, "", "")
	var s measurement.Set
	if err := json.Unmarshal(response.Body.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	for _, r := range s.Readings {
		if r.ID == nil || !r.ID.Valid {
			t.Fatal("missing result ID")
		}
	}
	tag := response.Header().Get("ETag")
	if tag == "" {
		t.Fatal("missing observation version")
	}
	return s, tag
}

func setJSON(t *testing.T, s measurement.Set) string {
	t.Helper()
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestMeasurementExamples(t *testing.T) {
	t.Parallel()
	h, _, member, admin := adminFixture(t)
	paths := readReference(t).Paths
	examples := []string{paths["/vehicles/{id}"]["get"].example("path", "id"), carID}
	example := func(op operation) string {
		return strings.NewReplacer(examples...).Replace(op.RequestBody.Content["application/json"].Example.String())
	}
	post := paths["/metrics"]["post"]
	metric := createdID(t, h, metricsPath, member, post.example("header", "Idempotency-Key"), example(post))
	definition := metricsPath + "/" + metric
	detail := paths["/metrics/{id}"]
	examples = append(examples, detail["get"].example("path", "id"), metric)
	tag := workTag(t, h, definition, member)
	request(t, h, 422, "PUT", definition, member, tag, finding)
	request(t, h, 204, "PUT", definition, member, tag, example(detail["put"]))
	request(t, h, 412, "PUT", definition, member, tag, example(detail["put"]))
	post = paths["/measurement-sets"]["post"]
	key := post.example("header", "Idempotency-Key")
	body := example(post)
	id := createdID(t, h, setsPath, member, key, body)
	path := setsPath + "/" + id
	detail = paths["/measurement-sets/{id}"]
	var model measurement.Set
	if err := json.Unmarshal(detail["get"].Responses["200"].Content["application/json"].Example, &model); err != nil {
		t.Fatal(err)
	}
	pads, tag := readSet(t, h, path, member)
	if len(pads.Readings) != 4 || len(model.Readings) != 4 {
		t.Fatal("incomplete pad check")
	}
	for i, pos := range []string{"left_front", "right_front", "left_rear", "right_rear"} {
		r := pads.Readings[i]
		if r.Position == nil || *r.Position != pos || r.MetricID.String() != metric || model.Readings[i].ID == nil {
			t.Fatal("incorrect corner")
		}
		examples = append(examples, model.Readings[i].ID.String(), r.ID.String())
	}
	request(t, h, 204, "DELETE", definition, admin, workTag(t, h, definition, admin), "")
	request(t, h, 404, "GET", definition, member, "", "")
	var directory metricsResponse
	if err := json.Unmarshal(request(t, h, 200, "GET", metricsPath, member, "", "").Body.Bytes(), &directory); err != nil || len(directory.Metrics) != 1 ||
		!directory.Metrics[0].Inactive || directory.Metrics[0].ResultKind != "numeric" || directory.Metrics[0].Name != "Remaining pad thickness" {
		t.Fatal("retired metric lost its definition", err)
	}
	request(t, h, 422, "POST", setsPath, member, workKey(81), body)
	request(t, h, 204, "PUT", path, member, tag, example(detail["put"]))
	request(t, h, 412, "PUT", path, member, tag, example(detail["put"]))
	corrected, current := readSet(t, h, path, member)
	if current == tag || *pads.Readings[1].ID != *corrected.Readings[1].ID || !strings.Contains(setJSON(t, corrected), `"value":7.4`) {
		t.Fatal("pad correction did not preserve identity or advance version")
	}
	request(t, h, 204, "DELETE", path, admin, current, "")
	if got := createdID(t, h, setsPath, member, key, body); got != id {
		t.Fatal("replay created another set")
	}
	request(t, h, 404, "GET", path, member, "", "")
}

func TestLabPanel(t *testing.T) {
	t.Parallel()
	h, db, member, admin := adminFixture(t)
	add := func(key int, path, body string) string {
		t.Helper()
		return createdID(t, h, path, member, workKey(key), body)
	}
	metal := add(1, metricsPath, quantity)
	fluid := add(2, metricsPath, `{"name":"Dilution","result_kind":"numeric"}`)
	meter := add(3, readingPath, standalone)
	visit := add(4, workPath, simpleVisit+"}")
	q := add(5, squawkPath, simpleReport+"}")
	panel := sampleDay + `"observed_at":"2026-02-03T21:15:00-06:00","notes":"Sample A","work_record_id":"` + visit + `","squawk_id":"` + q + `","odometer_reading_id":"` + meter + `",
        "readings":[{"metric_id":"` + metal + `","value":0.0000100,"qualifier":"<","unit":"ppm"},
        {"metric_id":"` + fluid + `","unit":"%","qualifier":"TR"}]}`
	id := add(6, setsPath, panel)
	path := setsPath + "/" + id
	if again := add(6, setsPath, panel); again != id {
		t.Fatal("source offset changed receipt")
	}
	request(t, h, 409, "POST", setsPath, member, workKey(6), strings.Replace(panel, "Sample A", "Sample B", 1))
	s, tag := readSet(t, h, path, member)
	if len(s.Readings) != 2 || s.TimeZone == nil || *s.TimeZone != "-06:00" || s.Readings[1].Value != nil ||
		s.Readings[1].Qualifier == nil || *s.Readings[1].Qualifier != "TR" || !strings.Contains(setJSON(t, s), `"value":0.0000100`) {
		t.Fatal("lost trace, decimal scale or source zone")
	}
	for _, target := range []string{readingPath + "/" + meter, workPath + "/" + visit, squawkPath + "/" + q} {
		request(t, h, 422, "DELETE", target, admin, workTag(t, h, target, admin), "")
	}
	move := `{"vehicle_id":"` + otherID + `"}`
	request(t, h, 422, "PATCH", path, member, tag, move)
	report := sendFile(t, h, 201, member, workKey(7), "file", "synthetic report")
	attachment := `{"media_id":"` + report + `",`
	full := attachment + `"measurement_set_id":"` + id + `"}`
	resultID := s.Readings[0].ID.String()
	single := attachment + `"measurement_id":"` + resultID + `"}`
	whole := add(8, attachmentPath, full)
	one := add(9, attachmentPath, single)
	onePath := attachmentPath + "/" + one
	request(t, h, 422, "PUT", onePath, member, workTag(t, h, onePath, member), full)
	request(t, h, 422, "POST", attachmentPath, member, workKey(10), single)
	s.OdometerReadingID, s.WorkRecordID, s.SquawkID = nil, nil, nil
	s.Readings[0].Notes = "Reviewed"
	s.Readings[0], s.Readings[1] = s.Readings[1], s.Readings[0]
	request(t, h, 204, "PUT", path, member, tag, setJSON(t, s))
	saved, current := readSet(t, h, path, member)
	if saved.Readings[0].ID.String() != resultID || saved.Readings[0].Notes != "Reviewed" {
		t.Fatal("reordered correction shifted evidence")
	}
	request(t, h, 204, "PATCH", path, member, current, move)
	request(t, h, 412, "PATCH", path, member, current, move)
	if strings.Contains(request(t, h, 200, "GET", attachmentList, member, "", "").Body.String(), report) {
		t.Fatal("evidence stayed on old vehicle")
	}
	movedList := strings.Replace(attachmentList, carID, otherID, 1)
	links := request(t, h, 200, "GET", movedList, member, "", "").Body.String()
	if !strings.Contains(links, one) || !strings.Contains(links, whole) {
		t.Fatal("missing panel or individual link")
	}
	resultPath := path + "/readings/" + resultID
	tag = workTag(t, h, path, admin)
	request(t, h, 403, "DELETE", resultPath, member, tag, "")
	request(t, h, 428, "DELETE", resultPath, admin, "", "")
	request(t, h, 412, "DELETE", resultPath, admin, current, "")
	request(t, h, 404, "DELETE", path+"/readings/"+otherID, admin, tag, "")
	request(t, h, 204, "DELETE", resultPath, admin, tag, "")
	request(t, h, 404, "GET", onePath, member, "", "")
	request(t, h, 422, "POST", attachmentPath, member, workKey(11), single)
	request(t, h, 200, "GET", attachmentPath+"/"+whole, member, "", "")
	left, version := readSet(t, h, path, admin)
	if len(left.Readings) != 1 || version == tag {
		t.Fatal("unexpected remaining readings")
	}
	request(t, h, 422, "DELETE", path+"/readings/"+left.Readings[0].ID.String(), admin, version, "")
	request(t, h, 204, "DELETE", path, admin, version, "")
	request(t, h, 404, "GET", attachmentPath+"/"+whole, member, "", "")
	request(t, h, 422, "POST", attachmentPath, member, workKey(12), full)
	request(t, h, 200, "GET", mediaPath+"/"+report+"/content", member, "", "")
	var ok bool
	if err := db.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM media_attachments WHERE media_id=$1)=2 AND
        (SELECT count(*) FROM measurements WHERE measurement_set_id=$2 AND deleted IS NOT NULL)=1
        AND (SELECT deleted IS NOT NULL FROM measurement_sets WHERE id=$2)`, report, id).Scan(&ok); err != nil || !ok {
		t.Fatal("withdrawal destroyed evidence or modified siblings", err)
	}
}

func TestMeasurementValidation(t *testing.T) {
	t.Parallel()
	h, db, member, editor := historyFixture(t)
	for _, body := range []string{`{"name":" ","result_kind":"numeric"}`, `{"name":"test","result_kind":"string"}`} {
		request(t, h, 422, "POST", metricsPath, member, workKey(1), body)
	}
	metric := createdID(t, h, metricsPath, member, workKey(1), quantity)
	binary := createdID(t, h, metricsPath, member, workKey(2), finding)
	reading := `{"metric_id":"` + metric + `","value":0.00,"unit":"%"}`
	rotor := `{"metric_id":"` + binary + `","boolean_value":false,"position":"left_front"}`
	body := sampleDay + `"readings":[` + reading + "," + rotor + "]}"
	for _, bad := range []string{
		strings.Replace(body, "2026-02-03", "infinity", 1),
		strings.Replace(body, carID+`","`, carID+`","observed_at":"2026-01-01T00:00:00Z","`, 1),
		strings.Replace(body, metric, otherID, 1),
		strings.Replace(body, rotor, `{"metric_id":"`+metric+`","qualifier":"<","unit":"ppm"}`, 1),
		strings.Replace(body, rotor, `{"metric_id":"`+metric+`","qualifier":"TR","unit":"ppm","value":0}`, 1),
		strings.Replace(body, rotor, `{"metric_id":"`+binary+`","qualifier":"TR","unit":"ppm"}`, 1),
		strings.Replace(body, rotor, `{"metric_id":"`+binary+`","boolean_value":false,"tire_id":"`+metric+`"}`, 1),
		strings.Replace(body, rotor, `{"metric_id":"`+binary+`","boolean_value":true,"id":"`+metric+`"}`, 1),
		sampleDay + `"readings":[]}`,
	} {
		request(t, h, 422, "POST", setsPath, member, workKey(3), bad)
	}
	for i, link := range []struct{ path, field, body string }{
		{workPath, "work_record_id", simpleVisit + "}"}, {squawkPath, "squawk_id", simpleReport + "}"}, {readingPath, "odometer_reading_id", standalone},
	} {
		foreign := createdID(t, h, link.path, member, workKey(i+20), strings.Replace(link.body, carID, otherID, 1))
		bad := strings.Replace(body, `"readings"`, fmt.Sprintf(`"%s":"%s","readings"`, link.field, foreign), 1)
		request(t, h, 422, "POST", setsPath, member, workKey(3), bad)
	}
	var clean bool
	if err := db.QueryRow(t.Context(), `SELECT NOT EXISTS(SELECT FROM measurement_sets) AND NOT EXISTS(SELECT FROM measurements)
        AND NOT EXISTS(SELECT FROM api_writes WHERE request_key=$1)`, workKey(3)).Scan(&clean); err != nil || !clean {
		t.Fatal("partial save", err)
	}
	id := createdID(t, h, setsPath, member, workKey(3), body)
	path := setsPath + "/" + id
	s, tag := readSet(t, h, path, member)
	if len(s.Readings) != 2 || s.Readings[1].BooleanValue == nil || *s.Readings[1].BooleanValue || !strings.Contains(setJSON(t, s), `"value":0.00`) {
		t.Fatal("lost measured zero or false")
	}
	edited := s
	edited.Notes = "Correction"
	edited.Readings = []measurement.Reading{s.Readings[0]}
	request(t, h, 422, "PUT", path, editor, tag, setJSON(t, edited))
	edited.Readings = append(edited.Readings, s.Readings[0])
	request(t, h, 422, "PUT", path, editor, tag, setJSON(t, edited))
	edited.Readings[1].ID = &edited.VehicleID
	request(t, h, 422, "PUT", path, editor, tag, setJSON(t, edited))
	request(t, h, 422, "PUT", path, editor, tag, strings.Replace(setJSON(t, s), carID, otherID, 1))
	if workTag(t, h, path, member) != tag {
		t.Fatal("failed replacement changed the observation")
	}
	appended := s.Readings[1]
	appended.ID = nil
	appended.Position = nil
	s.Readings = append(s.Readings, appended)
	request(t, h, 204, "PUT", path, editor, tag, setJSON(t, s))
	got, _ := readSet(t, h, path, member)
	if len(got.Readings) != 3 || got.Readings[2].ID.String() == got.Readings[1].ID.String() {
		t.Fatal("missing new result")
	}
	if _, err := db.Exec(t.Context(), "UPDATE users SET role='viewer' WHERE username='tech'"); err != nil {
		t.Fatal(err)
	}
	for _, url := range []string{metricsPath, metricsPath + "/" + binary, setList, path} {
		request(t, h, 401, "GET", url, "", "", "")
		request(t, h, 200, "GET", url, member, "", "")
		request(t, h, 400, "GET", url+"?extra=1", member, "", "")
	}
	request(t, h, 403, "POST", setsPath, member, workKey(3), body)
}

// A panel is one history entry regardless of how many metrics it contains.
func TestMeasurementHistory(t *testing.T) {
	t.Parallel()
	h, db, member, editor := adminFixture(t)
	var results []string
	for i := range 28 {
		body := fmt.Sprintf(`{"name":"Analyte %02d","result_kind":"numeric"}`, i)
		id := createdID(t, h, metricsPath, member, workKey(100+i), body)
		value := fmt.Sprintf(`"value":%d.00,"unit":"ppm"`, i)
		if i == 27 {
			value = `"qualifier":"trace","unit":"%"`
		}
		results = append(results, `{"metric_id":"`+id+`",`+value+"}")
	}
	panel := sampleDay + `"readings":[` + strings.Join(results, ",") + "]}"
	sample := createdID(t, h, setsPath, member, workKey(150), panel)
	// A post-event spot check can be days later and refer to a stored tire.
	event := createdID(t, h, eventsPath, member, workKey(153), eventVehicle+`"kind":"track_day","name":"Example","finished_on":"2026-01-31"}`)
	tire := createdID(t, h, tiresPath, member, workKey(154), `{"name":"Example"}`)
	metric := createdID(t, h, metricsPath, member, workKey(151), `{"name":"Tread depth","result_kind":"numeric"}`)
	spot := sampleDay + `"event_id":"` + event + `","observed_at":"2026-02-03T02:00:00Z","readings":[{"metric_id":"` + metric + `","tire_id":"` + tire + `","position":"right_rear","point":"outer","value":4.20,"unit":"mm","notes":"Before storage"}]}`
	id := createdID(t, h, setsPath, member, workKey(152), spot)
	stored := tiresPath + "/" + tire
	request(t, h, 422, "DELETE", stored, editor, workTag(t, h, stored, editor), "")
	path := setsPath + "/" + id
	record, tag := readSet(t, h, path, editor)
	edit := strings.NewReplacer("outer", "center", "right_rear", "left_rear", "4.20", "3.90", "Before storage", "Corrected").Replace(setJSON(t, record))
	request(t, h, 204, "PUT", path, editor, tag, edit)
	var ok bool
	err := db.QueryRow(t.Context(), `SELECT s.event_id=$2 AND m.tire_id=$3 AND m.position='left_rear' AND m.point='center'
        AND m.notes='Corrected' AND m.value::text='3.90' AND m.unit='mm' AND m.added_by=s.added_by AND m.changed_by<>m.added_by
        FROM measurement_sets s JOIN measurements m ON m.measurement_set_id=s.id WHERE s.id=$1`, id, event, tire).Scan(&ok)
	if err != nil || !ok {
		t.Fatal("tire check lost fields or attribution", err)
	}
	tireHistory := stored + "/measurement-sets"
	tirePage := request(t, h, 200, "GET", tireHistory, member, "", "").Body.String()
	if !strings.Contains(tirePage, `"value":3.90`) || strings.Contains(tirePage, sample) {
		t.Fatal("unexpected stored tire history")
	}
	request(t, h, 404, "GET", tiresPath+"/"+metric+"/measurement-sets", member, "", "")
	var page measurementsResponse
	if err := json.Unmarshal(request(t, h, 200, "GET", setList, editor, "", "").Body.Bytes(), &page); err != nil ||
		len(page.Sets) != 2 || page.Sets[0].ID.String() != id || page.Sets[1].ID.String() != sample ||
		len(page.Sets[1].Readings) != 28 || page.NextOffset != nil {
		t.Fatal("panel history", err)
	}
	if !strings.Contains(request(t, h, 200, "GET", setList+"?offset=1", editor, "", "").Body.String(), `"value":0.00`) {
		t.Fatal("lost precision in date-only panel")
	}
	request(t, h, 404, "GET", strings.Replace(setList, carID, metric, 1), member, "", "")
}

func TestLargeMeasurementCorrection(t *testing.T) {
	t.Parallel()
	h, _, member, editor := historyFixture(t)
	metric := createdID(t, h, metricsPath, member, testKey, finding)
	visit := createdID(t, h, workPath, member, nextKey, simpleVisit+"}")
	result := `{"metric_id":"` + metric + `","boolean_value":false}`
	body := sampleDay + `"work_record_id":"` + visit + `","readings":[` + strings.Repeat(result+",", 599) + result + "]}"
	path := setsPath + "/" + createdID(t, h, setsPath, member, fillKey, body)
	get := request(t, h, 200, "GET", path, editor, "", "")
	if get.Body.Len() <= 64<<10 {
		t.Fatal("expected assigned IDs to exceed the creation limit")
	}
	edit := strings.Replace(get.Body.String(), `"work_record_id":"`+visit+`",`, "", 1)
	edit = strings.Replace(edit, "false", "true", 1)
	request(t, h, 204, "PUT", path, editor, get.Header().Get("ETag"), edit)
	saved, _ := readSet(t, h, path, member)
	if saved.WorkRecordID != nil || len(saved.Readings) != 600 || saved.Readings[0].BooleanValue == nil || !*saved.Readings[0].BooleanValue {
		t.Fatal("large panel correction lost")
	}
}

func TestMeasurementSizeLimits(t *testing.T) {
	t.Parallel()
	h, _, member, editor := historyFixture(t)
	metric := createdID(t, h, metricsPath, member, testKey, finding)
	result := `{"metric_id":"` + metric + `","boolean_value":false}`
	body := sampleDay + `"readings":[` + result + `]}`
	request(t, h, 413, "POST", setsPath, member, fillKey, strings.Repeat(" ", 64<<10)+body)
	// Escaping the notes on GET would exceed the replacement limit. The
	// rejected write must leave its retry key available for the valid set.
	wide := sampleDay + `"notes":"` + strings.Repeat("<", 22_000) + `","readings":[` + result + `]}`
	request(t, h, 422, "POST", setsPath, member, fillKey, wide)
	path := setsPath + "/" + createdID(t, h, setsPath, member, fillKey, body)
	saved, tag := readSet(t, h, path, member)
	// A compact append fits the request budget but would exceed it on
	// readback once the additional result receives its ID.
	saved.Readings = append(saved.Readings, measurement.Reading{Result: saved.Readings[0].Result})
	saved.Notes = "a" // Include the optional key when calculating the padding.
	saved.Notes = strings.Repeat("a", (128<<10)-len(setJSON(t, saved)))
	appendBody := setJSON(t, saved)
	request(t, h, 413, "PUT", path, editor, tag, appendBody+"  ")
	request(t, h, 422, "PUT", path, editor, tag, appendBody)
	if workTag(t, h, path, member) != tag {
		t.Fatal("oversized append changed the set")
	}
	// Append successfully, then round-trip a GET at the exact PUT limit.
	saved.Notes = ""
	request(t, h, 204, "PUT", path, editor, tag, setJSON(t, saved))
	saved, tag = readSet(t, h, path, member)
	if len(saved.Readings) != 2 {
		t.Fatal("missing appended result")
	}
	saved.Notes = "a"
	saved.Notes = strings.Repeat("a", (128<<10)-len(setJSON(t, saved)))
	request(t, h, 204, "PUT", path, editor, tag, setJSON(t, saved))
	reread := request(t, h, 200, "GET", path, member, "", "")
	if reread.Body.Len() != 128<<10 {
		t.Fatalf("expected a 128 KiB response, got %d bytes", reread.Body.Len())
	}
	request(t, h, 204, "PUT", path, member, reread.Header().Get("ETag"), reread.Body.String())
}
