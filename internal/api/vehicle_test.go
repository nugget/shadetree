package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/store"
)

const fleetPath = "/api/v1/vehicles"
const testKey = "00000000-0000-0000-0000-000000000001"

func describeVehicleField(name string, prop map[string]any) {
	switch name {
	case "generation_code":
		prop["description"] = "Manufacturer designation for the generation or chassis series."
	case "body_style":
		prop["description"] = "Factory body style."
	case "original_market":
		prop["description"] = "Market for which the vehicle was built."
	case "build_year":
		prop["description"] = "Calendar year of manufacture, independent of model year."
		prop["minimum"], prop["maximum"] = 1, 9999
	case "build_month":
		prop["description"] = "Month of manufacture, from 1 to 12 when the build year is known."
		prop["minimum"], prop["maximum"] = 1, 12
	case "steering_position":
		prop["description"] = "Original steering position."
	case "brake_package":
		prop["description"] = "Factory brake package."
	case "option_codes":
		prop["description"] = "Factory option codes as printed, including leading zeros and line breaks."
	case "engine":
		prop["description"] = "Factory engine description or family."
	case "engine_code":
		prop["description"] = "Factory engine type code."
	case "engine_serial":
		prop["description"] = "Original engine serial number."
	case "displacement_cc":
		prop["description"] = "Total factory engine displacement in cubic centimeters."
		prop["minimum"] = 1
	case "fuel_type":
		prop["description"] = "Original fuel or energy source."
	case "transmission":
		prop["description"] = "Factory transmission description."
	case "transmission_code":
		prop["description"] = "Factory transmission type code."
	case "transmission_serial":
		prop["description"] = "Original transmission serial number."
	case "drive_type":
		prop["description"] = "Original drive layout."
	case "axle_code":
		prop["description"] = "Factory axle or differential code."
	case "paint_name":
		prop["description"] = "Factory exterior paint name, independent of display color."
	case "paint_code":
		prop["description"] = "Factory exterior paint code."
	case "interior_trim":
		prop["description"] = "Factory interior trim."
	case "interior_trim_code":
		prop["description"] = "Factory interior trim code."
	case "roof_color":
		prop["description"] = "Original roof or convertible top color."
	case "roof_code":
		prop["description"] = "Factory roof or convertible top code."
	case "tire_pressure_unit":
		prop["enum"] = []any{"psi", "bar", "kPa"}
		prop["description"] = "Required when either recommended tire pressure is set. Both axles use this unit. Omit it when neither pressure is known."
	case "tire_pressure_source":
		prop["minLength"], prop["maxLength"] = 1, 120
		prop["description"] = "Optional label or manual reference and applicable conditions. Use one nonblank line without control characters. Requires at least one recommended pressure."
	}
}

func TestVehicleBuildDetails(t *testing.T) {
	t.Parallel()
	h, _, tech, editor := historyFixture(t)
	const details = `{"display_name":"Van","model_year":2022,"generation_code":"V2","body_style":"panel","original_market":"GB",` +
		`"build_year":2021,"build_month":12,"steering_position":"Right","brake_package":"HD","option_codes":"001\n021",` +
		`"engine":"I4","engine_code":"E4","engine_serial":"private","displacement_cc":1998,"fuel_type":"petrol",` +
		`"transmission":"6-speed","transmission_code":"M6","transmission_serial":"007","drive_type":"AWD","axle_code":"A",` +
		`"paint_name":"Blue","paint_code":"031","interior_trim":"Grey","interior_trim_code":"C1","roof_color":"White","roof_code":"02",` +
		`"front_tire_pressure":2.30,"rear_tire_pressure":2.5500,"tire_pressure_unit":"bar","tire_pressure_source":"Manual, normal load"}`
	path := fleetPath + "/" + createdID(t, h, fleetPath, tech, testKey, details)
	if retry := createdID(t, h, fleetPath, tech, testKey, details); path != fleetPath+"/"+retry {
		t.Fatal("create retry lost vehicle identity")
	}
	request(t, h, 409, "POST", fleetPath, tech, testKey, strings.Replace(details, "1998", "1999", 1))
	request(t, h, 409, "POST", fleetPath, tech, testKey, strings.Replace(details, "2.30", "2.40", 1))
	check := func(want string) string {
		t.Helper()
		r := request(t, h, 200, "GET", path, editor, "", "")
		if strings.TrimSpace(r.Body.String()) != want {
			t.Fatal("vehicle build details did not round trip")
		}
		return r.Header().Get("ETag")
	}
	tag := check(details)
	fleet := request(t, h, 200, "GET", fleetPath, tech, "", "").Body.String()
	if !strings.Contains(fleet, `"generation_code":"V2"`) || strings.Contains(fleet, "private") ||
		strings.Contains(fleet, "paint_code") || strings.Contains(fleet, "tire_pressure") {
		t.Fatal("expected only generation in fleet summary")
	}
	for _, invalid := range []string{
		`"build_year":0`, `"build_year":10000`, `"build_month":1`, `"build_year":2000,"build_month":0`,
		`"build_year":2000,"build_month":13`, `"displacement_cc":0`, `"displacement_cc":-1`,
		`"front_tire_pressure":34`, `"rear_tire_pressure":0,"tire_pressure_unit":"psi"`, `"tire_pressure_source":"Label"`,
	} {
		request(t, h, 422, "PUT", path, editor, tag, `{"display_name":"Van",`+invalid+`}`)
	}
	frontOnly := strings.Replace(details, `"rear_tire_pressure":2.5500,`, "", 1)
	request(t, h, 204, "PUT", path, editor, tag, frontOnly)
	request(t, h, 412, "PUT", path, tech, tag, details)
	tag = check(frontOnly)
	const yearOnly = `{"display_name":"Van","build_year":2021}`
	request(t, h, 204, "PUT", path, editor, tag, yearOnly)
	next := check(yearOnly)
	request(t, h, 412, "PUT", path, tech, tag, details)
	request(t, h, 204, "PUT", path, tech, next, details)
	check(details)
}

func request(t *testing.T, handler http.Handler, status int, method, path, token, condition, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if method == "POST" && !strings.HasPrefix(path, usersPath+"/") {
		r.Header.Set("Idempotency-Key", condition)
	} else if method != "GET" && condition != "" {
		r.Header.Set("If-Match", condition)
	}
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, r)
	if rec.Code != status {
		t.Fatalf("%s %s returned %d, want %d", method, path, rec.Code, status)
	}
	if status >= 400 && strings.Contains(rec.Body.String(), "private") {
		t.Fatal("error disclosed a private value")
	}
	return rec
}

func TestVehicleAPI(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := dbtest.NewPool(t)
	if _, err := db.Exec(ctx, `INSERT INTO users(username) VALUES ('creator'),('editor'),('reader')`); err != nil {
		t.Fatal(err)
	}
	issue := func(name string) string {
		t.Helper()
		_, secret, err := store.IssueToken(ctx, db, name, "test", nil)
		if err != nil {
			t.Fatal(err)
		}
		return secret
	}
	creator, rotated, editor, reader := issue("creator"), issue("creator"), issue("editor"), issue("reader")
	var logs bytes.Buffer
	h := New(db, slog.New(slog.NewJSONHandler(&logs, nil)))
	const original = `{"display_name":"Example","model_year":2021,"vin":"private","notes":"private notes","odometer_unit":"mi"}`
	created := request(t, h, 201, "POST", fleetPath, creator, testKey, original)
	var result struct {
		ID pgtype.UUID `json:"id"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &result); err != nil || !result.ID.Valid || strings.Contains(created.Body.String(), "private") {
		t.Fatal("expected a receipt with a vehicle ID")
	}
	path := created.Header().Get("Location")
	if path != fleetPath+"/"+result.ID.String() {
		t.Fatal("incorrect vehicle location")
	}
	for _, method := range []string{"GET", "PUT", "POST"} {
		url := path
		if method == "POST" {
			url = fleetPath
		}
		request(t, h, 401, method, url, "", "", "")
	}
	if strings.Contains(request(t, h, 200, "GET", fleetPath, reader, "", "").Body.String(), "private") {
		t.Fatal("summary disclosed profile details")
	}
	first := request(t, h, 200, "GET", path, creator, "", "")
	tag := first.Header().Get("ETag")
	if tag == "" || strings.TrimSpace(first.Body.String()) != original {
		t.Fatal("profile or validator missing")
	}
	request(t, h, 428, "PUT", path, editor, "", original)
	request(t, h, 400, "PUT", path, editor, "*", original)
	request(t, h, 422, "PUT", path, editor, tag, `{"display_name":"Invalid","odometer_unit":"mph"}`)
	request(t, h, 422, "PUT", path, editor, tag, `{"display_name":"Invalid","odometer_in_id":"`+testKey+`"}`)
	// A checkpoint can be linked only to its own vehicle, and explicitly
	// cleared without deleting the underlying observation.
	var meter pgtype.UUID
	if err := db.QueryRow(ctx, `INSERT INTO odometer_readings(vehicle_id,observed_on,reading,unit)
		VALUES ($1,'2021-01-01',0,'mi') RETURNING id`, result.ID).Scan(&meter); err != nil {
		t.Fatal(err)
	}
	linked := `{"display_name":"Example","odometer_in_id":"` + meter.String() + `"}`
	request(t, h, 204, "PUT", path, editor, tag,
		`{"display_name":"Example","odometer_in_id":"`+meter.String()+`","model_year":null,"odometer_unit":null}`)
	observed := request(t, h, 200, "GET", path, creator, "", "")
	if strings.TrimSpace(observed.Body.String()) != linked {
		t.Fatal("checkpoint ID did not round trip")
	}
	const retired = `{"display_name":"Corrected","retired_on":"2025-06-01","plate":""}`
	request(t, h, 204, "PUT", path, editor, observed.Header().Get("ETag"),
		`{"display_name":"Corrected","retired_on":"2025-06-01","odometer_in_id":null,"plate":""}`)
	request(t, h, 412, "PUT", path, creator, tag, original)

	// Retrying the original create with explicit nulls for absent fields,
	// reordered JSON and a rotated token must preserve the original receipt.
	const reordered = `{"make":null,"acquired_on":null,"notes":"private notes","odometer_unit":"mi","model_year":2021,"vin":"private","display_name":"Example"}`
	replay := request(t, h, 201, "POST", fleetPath, rotated, testKey, reordered)
	if replay.Body.String() != created.Body.String() || replay.Header().Get("Location") != path {
		t.Fatal("retry lost the original ID")
	}
	request(t, h, 409, "POST", fleetPath, rotated, testKey, retired)
	if strings.TrimSpace(request(t, h, 200, "GET", fleetPath, reader, "", "").Body.String()) != `{"vehicles":[]}` {
		t.Fatal("retired vehicle remained active")
	}
	latest := request(t, h, 200, "GET", path, editor, "", "")
	if latest.Header().Get("ETag") == tag || strings.TrimSpace(latest.Body.String()) != retired {
		t.Fatal("edit lost, or omitted fields retained")
	}
	// A no-op by the original author must leave the actual editor intact.
	request(t, h, 204, "PUT", path, creator, latest.Header().Get("ETag"), retired)
	var ok bool
	err := db.QueryRow(ctx, `SELECT added_by=(SELECT id FROM users WHERE username='creator')
		AND EXISTS(SELECT FROM odometer_readings WHERE vehicle_id=$1 AND deleted IS NULL)
		AND changed_by=(SELECT id FROM users WHERE username='editor') AND (SELECT count(*)=1 FROM api_writes)
		FROM vehicles WHERE id=$1`, result.ID).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("unexpected write attribution or receipt count: %v", err)
	}
	if _, err := db.Exec(ctx, "UPDATE vehicles SET deleted=now() WHERE id=$1", result.ID); err != nil {
		t.Fatal(err)
	}
	request(t, h, 404, "GET", path, creator, "", "")
	request(t, h, 404, "PUT", path, creator, latest.Header().Get("ETag"), original)
	if request(t, h, 201, "POST", fleetPath, creator, testKey, original).Body.String() != created.Body.String() {
		t.Fatal("withdrawal lost receipt")
	}
	if request(t, h, 201, "POST", fleetPath, editor, testKey, original).Body.String() == created.Body.String() {
		t.Fatal("different actor shared a receipt")
	}
	if _, err := db.Exec(ctx, "UPDATE users SET disabled=now() WHERE username='creator'"); err != nil {
		t.Fatal(err)
	}
	request(t, h, 401, "POST", fleetPath, creator, testKey, original)
	request(t, h, 405, "DELETE", path, reader, "", "")
	if logs.Len() != 0 {
		t.Fatal("unexpected diagnostics for normal requests")
	}
}

func TestVehicleInputs(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := dbtest.NewPool(t)
	if _, err := db.Exec(ctx, "INSERT INTO users(username,role) VALUES ('tech','admin')"); err != nil {
		t.Fatal(err)
	}
	_, secret, err := store.IssueToken(ctx, db, "tech", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	h := New(db, slog.New(slog.NewJSONHandler(&logs, nil)))
	const valid = `{"display_name":"Example"}`
	for _, tc := range []struct {
		name   string
		input  string
		status int
	}{
		{"blank", `{"display_name":" "}`, 422},
		{"date", `{"display_name":"Car","acquired_on":"yesterday"}`, 400},
		{"reversed", `{"display_name":"Car","acquired_on":"2025-12-01","retired_on":"2024-01-01"}`, 422},
		{"existing reading", `{"display_name":"Car","odometer_in_id":"` + testKey + `"}`, 422},
		{"existing thumbnail", `{"display_name":"Car","thumbnail_attachment_id":"` + testKey + `"}`, 422},
		{"download ID", `{"display_name":"Car","thumbnail_media_id":"` + testKey + `"}`, 400},
		{"named color", `{"display_name":"Car","display_color":"private"}`, 422},
		{"bad UUID", `{"display_name":"Car","odometer_in_id":"00000000_0000_0000_0000_000000000001"}`, 400},
		{"id", `{"display_name":"Car","id":"private"}`, 400},
		{"attribution", `{"display_name":"Car","added_by":"private"}`, 400},
		{"withdrawal", `{"display_name":"Car","deleted":null}`, 400},
		{"wrong case", `{"DISPLAY_NAME":"Car"}`, 400},
		{"duplicate", `{"display_name":"Car","display_name":"Trailer"}`, 400},
		{"trailing", valid + " {}", 400},
		{"encoding", "{\"display_name\":\"\xff\"}", 400},
		{"too large", strings.Repeat(" ", 64<<10) + valid, 413},
		{"postgres text", `{"display_name":"private\u0000"}`, 422},
	} {
		t.Run(tc.name, func(t *testing.T) { request(t, h, tc.status, "POST", fleetPath, secret, testKey, tc.input) })
	}
	for _, key := range []string{"", "private", "00000000-0000-0000-0000-000000000000"} {
		request(t, h, 400, "POST", fleetPath, secret, key, valid)
	}
	request(t, h, 400, "POST", fleetPath+"?debug=true", secret, testKey, valid)
	request(t, h, 415, "POST", fleetPath, secret, testKey, "")
	request(t, h, 400, "GET", fleetPath+"/private", secret, "", "")
	request(t, h, 400, "PUT", fleetPath+"/private", secret, "", valid)
	var empty bool
	if err := db.QueryRow(ctx, "SELECT NOT EXISTS(SELECT FROM api_writes) AND NOT EXISTS(SELECT FROM vehicles)").Scan(&empty); err != nil || !empty {
		t.Fatal("rejected request left a record or claimed its key")
	}
	request(t, h, 201, "POST", fleetPath, secret, testKey, valid)
	if strings.Contains(logs.String(), "private") || strings.Contains(logs.String(), secret) {
		t.Fatal("logged sensitive input")
	}
}

func TestWithdrawnCheckpoint(t *testing.T) {
	t.Parallel()
	h, db, token, _ := historyFixture(t)
	id := createdID(t, h, readingPath, token, testKey, standalone)
	path := fleetPath + "/" + carID
	tag := func() string {
		return request(t, h, 200, "GET", path, token, "", "").Header().Get("ETag")
	}
	profile := `{"display_name":"Car","odometer_in_id":"` + id + `"}`
	request(t, h, 204, "PUT", path, token, tag(), profile)
	if _, err := db.Exec(t.Context(), "UPDATE odometer_readings SET deleted=now() WHERE id=$1", id); err != nil {
		t.Fatal(err)
	}
	request(t, h, 204, "PUT", path, token, tag(), strings.Replace(profile, "Car", "Updated", 1))
	request(t, h, 204, "PUT", path, token, tag(), `{"display_name":"Updated"}`)
	current := tag()
	for _, body := range []string{profile, strings.Replace(profile, "odometer_in_id", "odometer_out_id", 1)} {
		request(t, h, 422, "PUT", path, token, current, body)
	}
	if tag() != current {
		t.Fatal("rejected link changed profile")
	}
}

func TestFleetRetirement(t *testing.T) {
	t.Parallel()
	h, db, viewer, _ := historyFixture(t)
	ctx := t.Context()
	if _, err := db.Exec(ctx, `UPDATE users SET role='viewer' WHERE username='tech';
		UPDATE vehicles SET retired_on=CURRENT_DATE-1 WHERE display_name='Car';
		INSERT INTO vehicles(display_name,retired_on,deleted,notes) VALUES
			('Today',CURRENT_DATE,NULL,'private'),('Tomorrow',CURRENT_DATE+1,NULL,'private'),
			('Withdrawn',NULL,now(),'private'),('Withdrawn retirement',CURRENT_DATE,now(),'private')`); err != nil {
		t.Fatal(err)
	}
	var reminders []string
	if err := db.QueryRow(ctx, `SELECT array_agg(display_name ORDER BY display_name COLLATE "C")
		FROM registration_renewals`).Scan(&reminders); err != nil || !slices.Equal(reminders, []string{"Other", "Tomorrow"}) {
		t.Fatalf("active registrations: %v, %v", reminders, err)
	}
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{"", reminders},
		{"?status=active", reminders},
		{"?status=retired", []string{"Car", "Today"}},
		{"?status=all", []string{"Car", "Other", "Today", "Tomorrow"}},
	} {
		resp := request(t, h, 200, "GET", fleetPath+tc.query, viewer, "", "")
		var fleet fleetResponse
		if err := json.Unmarshal(resp.Body.Bytes(), &fleet); err != nil || strings.Contains(resp.Body.String(), "private") {
			t.Fatal("expected fleet summaries")
		}
		var names []string
		for _, v := range fleet.Vehicles {
			names = append(names, v.DisplayName)
			if tc.query == "?status=retired" {
				request(t, h, 200, "GET", fleetPath+"/"+v.ID.String(), viewer, "", "")
			}
		}
		if !slices.Equal(names, tc.want) {
			t.Errorf("%q returned %v, want %v", tc.query, names, tc.want)
		}
	}
	for _, query := range []string{"status=", "status=withdrawn", "status=active&status=all", "status=all&other=value", "status=%XX"} {
		request(t, h, 400, "GET", fleetPath+"?"+query, viewer, "", "")
	}
	request(t, h, 401, "GET", fleetPath+"?status=retired", "", "", "")
}
