package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/fuel"
	"github.com/nugget/shadetree/internal/preview"
	"github.com/nugget/shadetree/internal/store"
)

const (
	readingPath = "/api/v1/odometer-readings"
	fillPath    = "/api/v1/fuel-fills"
	fillKey     = "00000000-0000-0000-0000-000000000002"
	nextKey     = "00000000-0000-0000-0000-000000000003"
	carID       = "00000000-0000-0000-0000-000000000004"
	otherID     = "00000000-0000-0000-0000-000000000005"
	readingList = fleetPath + "/" + carID + "/odometer-readings"
	fillList    = fleetPath + "/" + carID + "/fuel-fills"
	minimalFill = `{"vehicle_id":"` + carID + `","filled_on":"2026-01-01","volume":25,"volume_unit":"L"`
	standalone  = `{"vehicle_id":"` + carID + `","observed_on":"2026-01-01","reading":0,"unit":"mi"}`
)

// Exercise ordinary user tokens with a login that cannot become the owner.
func historyFixture(t *testing.T) (http.Handler, *pgxpool.Pool, string, string) {
	t.Helper()
	return historyWithPreviews(t, nil)
}

func historyWithPreviews(t *testing.T, previews *preview.Client) (http.Handler, *pgxpool.Pool, string, string) {
	t.Helper()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	db := dbtest.OpenPool(t, a.AppURL)
	logger := slog.New(slog.DiscardHandler)
	if err := database.Migrate(ctx, db, logger); err != nil {
		t.Fatal(err)
	}
	// Fixture dates use CURRENT_DATE to match the unset workshop's UTC day.
	owner := dbtest.OpenPool(t, dbtest.WithSetting(t, a.OwnerURL, "TimeZone", "UTC"))
	if _, err := owner.Exec(ctx, `INSERT INTO users(username) VALUES ('tech'),('editor');
		INSERT INTO vehicles(id,display_name,retired_on) VALUES ('`+carID+`','Car','2026-02-01'),('`+otherID+`','Other',NULL)`); err != nil {
		t.Fatal(err)
	}
	issue := func(name string) string {
		_, token, err := store.IssueToken(ctx, db, name, "test", nil)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	tech, editor := issue("tech"), issue("editor")
	control := dbtest.OpenPool(t, a.AdminURL)
	if _, err := control.Exec(ctx, "REVOKE "+a.Owner+" FROM "+a.Login); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckAccess(ctx, db); err != nil {
		t.Fatal(err)
	}
	return NewWithPreviews(db, logger, nil, previews), owner, tech, editor
}

func createdID(t *testing.T, h http.Handler, collection, token, key, body string) string {
	t.Helper()
	resp := request(t, h, 201, "POST", collection, token, key, body)
	var receipt recordReceipt
	if err := json.Unmarshal(resp.Body.Bytes(), &receipt); err != nil || !receipt.ID.Valid ||
		resp.Header().Get("Location") != collection+"/"+receipt.ID.String() {
		t.Fatal("incorrect creation receipt")
	}
	return receipt.ID.String()
}

func TestHistoryPurchase(t *testing.T) {
	t.Parallel()
	h, db, tech, editor := historyFixture(t)
	for url, empty := range map[string]string{readingList: `{"readings":[]}`, fillList: `{"fills":[]}`} {
		if strings.TrimSpace(request(t, h, 200, "GET", url, tech, "", "").Body.String()) != empty {
			t.Fatal("expected empty history")
		}
	}
	const purchase = minimalFill + `,"filled_at":"2026-01-01T23:01:02.123456-08:00","time_zone":"-08:00",
		"cost":42.50,"currency":"CAD","card_present":false,"temperature_c":0,
		"odometer":{"reading":0,"unit":"mi"}}`
	// The observation is inserted first. A text value PostgreSQL cannot
	// store must roll back both the reading and the retry receipt.
	bad := strings.Replace(purchase, `"cost"`, `"notes":"private\u0000","cost"`, 1)
	request(t, h, 422, "POST", fillPath, tech, fillKey, bad)
	assertCounts := func(n int) {
		t.Helper()
		var ok bool
		err := db.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM fuel_fills)=$1
			AND (SELECT count(*) FROM odometer_readings)=$1 AND (SELECT count(*) FROM api_writes)=$1`, n).Scan(&ok)
		if err != nil || !ok {
			t.Fatalf("unexpected row count, want %d of each: %v", n, err)
		}
	}
	assertCounts(0)
	id := createdID(t, h, fillPath, tech, fillKey, purchase)
	if again := createdID(t, h, fillPath, tech, fillKey, purchase); again != id {
		t.Fatal("retry returned another ID")
	}
	request(t, h, 409, "POST", fillPath, tech, fillKey, strings.Replace(purchase, `"reading":0`, `"reading":1`, 1))
	request(t, h, 409, "POST", readingPath, tech, fillKey, standalone)
	assertCounts(1)
	url := fillPath + "/" + id
	get := request(t, h, 200, "GET", url, editor, "", "")
	var saved fuel.Fill
	if err := json.Unmarshal(get.Body.Bytes(), &saved); err != nil || saved.OdometerReadingID == nil ||
		saved.CardPresent == nil || *saved.CardPresent || saved.Partial || saved.FuelEconomyReset ||
		!bytes.Contains(get.Body.Bytes(), []byte(`"cost":42.5000`)) || !bytes.Contains(get.Body.Bytes(), []byte(`"temperature_c":0.00`)) {
		t.Fatalf("lost original purchase details: %v", err)
	}
	meter := readingPath + "/" + saved.OdometerReadingID.String()
	r := request(t, h, 200, "GET", meter, editor, "", "")
	if strings.TrimSpace(r.Body.String()) != `{"vehicle_id":"`+carID+`","observed_on":"2026-01-01","reading":0.0000,"unit":"mi","observed_at":"2026-01-02T07:01:02.123456Z","time_zone":"-08:00"}` {
		t.Fatal("inline reading lost local date, original unit, exact instant, source offset or zero")
	}
	list := request(t, h, 200, "GET", fillList+"?offset=0", tech, "", "")
	if !strings.Contains(list.Body.String(), `"unit_price":1.7000`) || strings.Contains(get.Body.String(), "unit_price") {
		t.Fatal("unit price belongs in history only")
	}
	if !strings.Contains(list.Body.String(), `"odometer_reading":`+strings.TrimSpace(r.Body.String())) ||
		strings.Contains(get.Body.String(), `"odometer_reading":`) {
		t.Fatal("history should include the exact linked reading without changing the editable fill")
	}
	for _, target := range []string{url, meter} {
		resp := request(t, h, 200, "GET", target, editor, "", "")
		body := resp.Body.String()
		tag := resp.Header().Get("ETag")
		request(t, h, 428, "PUT", target, editor, "", body)
		request(t, h, 422, "PUT", target, editor, tag, strings.Replace(body, carID, otherID, 1))
		edit := strings.Replace(body, "42.5000", "43.00", 1)
		if target == meter {
			edit = strings.Replace(body, "0.0000", "123.45", 1)
		}
		request(t, h, 204, "PUT", target, editor, tag, edit)
		request(t, h, 412, "PUT", target, tech, tag, body)
	}
	if again := createdID(t, h, fillPath, tech, fillKey, purchase); again != id {
		t.Fatal("edits lost the original receipt")
	}
	assertCounts(1)
	var ok bool
	err := db.QueryRow(t.Context(), `SELECT r.reading=123.45 AND f.cost=43 AND
		r.added_by=tech.id AND f.added_by=tech.id AND r.changed_by=editor.id AND f.changed_by=editor.id
		FROM fuel_fills f JOIN odometer_readings r ON r.id=f.odometer_reading_id
		JOIN users tech ON tech.username='tech' JOIN users editor ON editor.username='editor'
		WHERE f.id=$1`, id).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("incorrect attribution or replay overwrote an edit: %v", err)
	}
}

func TestHistoryLinks(t *testing.T) {
	t.Parallel()
	h, db, tech, _ := historyFixture(t)
	meterID := createdID(t, h, readingPath, tech, testKey, standalone)
	link := minimalFill + `,"odometer_reading_id":"` + meterID + `"}`
	request(t, h, 422, "POST", fillPath, tech, fillKey, strings.Replace(link, carID, otherID, 1))
	request(t, h, 422, "POST", fillPath, tech, fillKey, strings.Replace(link, `"odometer_reading_id"`, `"odometer":{"reading":0,"unit":"mi"},"odometer_reading_id"`, 1))
	id := createdID(t, h, fillPath, tech, fillKey, link)
	request(t, h, 422, "POST", fillPath, tech, nextKey, link)
	second := createdID(t, h, fillPath, tech, nextKey, minimalFill+"}")
	edit := func(id string, want int, body string) {
		t.Helper()
		url := fillPath + "/" + id
		resp := request(t, h, 200, "GET", url, tech, "", "")
		request(t, h, want, "PUT", url, tech, resp.Header().Get("ETag"), body)
	}
	edit(second, 422, link)
	edit(id, 204, minimalFill+"}")
	edit(second, 204, link)
	request(t, h, 200, "GET", readingPath+"/"+meterID, tech, "", "")
	if _, err := db.Exec(t.Context(), "UPDATE odometer_readings SET deleted=now() WHERE id=$1", meterID); err != nil {
		t.Fatal(err)
	}
	request(t, h, 404, "GET", readingPath+"/"+meterID, tech, "", "")
	edit(second, 204, minimalFill+"}")
	edit(id, 422, link)
	if _, err := db.Exec(t.Context(), "UPDATE vehicles SET deleted=now() WHERE id=$1", carID); err != nil {
		t.Fatal(err)
	}
	for _, url := range []string{fillList, readingList, fillPath + "/" + id} {
		request(t, h, 404, "GET", url, tech, "", "")
	}
	request(t, h, 422, "POST", fillPath, tech, carID, minimalFill+"}")
	request(t, h, 422, "POST", readingPath, tech, carID, standalone)
	if again := createdID(t, h, fillPath, tech, fillKey, link); again != id {
		t.Fatal("withdrawal lost receipt")
	}
}

func TestHistoryInputs(t *testing.T) {
	t.Parallel()
	h, db, token, _ := historyFixture(t)
	for _, collection := range []string{readingPath, fillPath} {
		request(t, h, 401, "POST", collection, "", "", "")
		request(t, h, 401, "GET", collection+"/"+testKey, "", "", "")
		request(t, h, 401, "PUT", collection+"/"+testKey, "", "", "")
		request(t, h, 403, "DELETE", collection+"/"+testKey, token, "", "")
		request(t, h, 404, "GET", collection+"/"+testKey, token, "", "")
		request(t, h, 400, "POST", collection, token, "", "{}")
		request(t, h, 413, "POST", collection, token, testKey, strings.Repeat(" ", 64<<10)+"{}")
	}
	for _, list := range []string{readingList, fillList} {
		request(t, h, 401, "GET", list, "", "", "")
		request(t, h, 400, "GET", list, token, "", "{}")
		for _, params := range []string{"?id=x", "?offset=1&offset=2", "?offset=1&extra=2", "?offset=-1", "?offset=2147483648", "?offset=1.2"} {
			request(t, h, 400, "GET", list+params, token, "", "")
		}
	}
	for _, tc := range []struct {
		name   string
		extra  string
		status int
	}{
		{"two readings", `"odometer":{"unit":"mi","reading":0,"reading":1}`, 400},
		{"invalid meter", `"odometer":{"unit":"mph","reading":0}`, 422},
		{"missing reading", `"odometer":{"unit":"km"}`, 422},
		{"duplicate context", `"odometer":{"vehicle_id":"` + otherID + `","unit":"mi","reading":0}`, 400},
		{"unit price", `"unit_price":1`, 400},
		{"invalid currency", `"currency":"XYZ"`, 422},
		{"too precise", `"cost":1.23456`, 422},
		{"incomplete coordinates", `"latitude":0`, 422},
		{"null flag", `"partial":null`, 400},
		{"instant precision", `"filled_at":"2026-01-01T00:00:00.0000000001Z"`, 400},
		{"invalid UUID", `"odometer_reading_id":"00000000_0000_0000_0000_000000000001"`, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request(t, h, tc.status, "POST", fillPath, token, fillKey, minimalFill+","+tc.extra+"}")
		})
	}
	request(t, h, 422, "POST", readingPath, token, testKey, strings.Replace(standalone, `"reading":0`, `"reading":-1`, 1))
	var empty bool
	if err := db.QueryRow(t.Context(), "SELECT NOT EXISTS(SELECT FROM api_writes)").Scan(&empty); err != nil || !empty {
		t.Fatalf("invalid inputs claimed keys: %v", err)
	}
	createdID(t, h, fillPath, token, fillKey, minimalFill+`,"card_present":null,"odometer":null,"odometer_reading_id":null,"filled_at":null}`)
}

func TestHistoryLocalTime(t *testing.T) {
	t.Parallel()
	h, _, tech, editor := historyFixture(t)
	for _, tc := range []struct{ path, body, at string }{
		{fillPath, minimalFill, "filled_at"},
		{readingPath, strings.TrimSuffix(standalone, "}"), "observed_at"},
	} {
		t.Run(tc.at, func(t *testing.T) {
			key := fillKey
			if tc.path == readingPath {
				key = nextKey
			}
			base := tc.body + `,"` + tc.at + `":"`
			for _, suffix := range []string{
				`1999-01-01T00:00:00Z"}`, `2026-01-01T02:00:00Z","time_zone":"-08:00"}`,
				`2026-01-01T12:00:00Z","time_zone":"private"}`,
			} {
				request(t, h, 422, "POST", tc.path, tech, key, base+suffix)
			}
			body := base + `2026-01-01T23:45:00-08:00"}`
			id := createdID(t, h, tc.path, tech, key, body)
			path := tc.path + "/" + id
			got := request(t, h, 200, "GET", path, editor, "", "")
			if !strings.Contains(got.Body.String(), `"time_zone":"-08:00"`) || !strings.Contains(got.Body.String(), `"2026-01-02T07:45:00Z"`) {
				t.Fatal("lost the source offset across the UTC day boundary")
			}
			tag := got.Header().Get("ETag")
			request(t, h, 422, "PUT", path, editor, tag, strings.Replace(got.Body.String(), "-08:00", "UTC", 1))
			request(t, h, 204, "PUT", path, editor, tag, strings.Replace(got.Body.String(), "-08:00", "America/Vancouver", 1))
			if createdID(t, h, tc.path, tech, key, body) != id {
				t.Fatal("retry after a zone correction returned another ID")
			}
			after := request(t, h, 200, "GET", path, tech, "", "")
			if !strings.Contains(after.Body.String(), `"time_zone":"America/Vancouver"`) {
				t.Fatal("the retry changed the stored source zone")
			}
		})
	}
}

func TestPairedPurchaseCorrection(t *testing.T) {
	t.Parallel()
	h, db, tech, editor := historyFixture(t)
	const purchase = minimalFill + `,"filled_at":"2026-01-01T09:00:00+01:00","odometer":{"reading":12000,"unit":"mi"}}`
	id := createdID(t, h, fillPath, tech, testKey, purchase)
	path := fillPath + "/" + id
	get := request(t, h, 200, "GET", path, editor, "", "")
	var fill fuel.Fill
	if err := json.Unmarshal(get.Body.Bytes(), &fill); err != nil || fill.OdometerReadingID == nil {
		t.Fatal("missing pump reading")
	}
	meterID := fill.OdometerReadingID.String()
	meter := readingPath + "/" + meterID
	tag := func(path string) string {
		return request(t, h, 200, "GET", path, editor, "", "").Header().Get("ETag")
	}
	readingTag := tag(meter)
	// An ordinary replacement may change just the purchase day.
	fillOnly := strings.ReplaceAll(get.Body.String(), "2026-01-01", "2026-01-02")
	request(t, h, 204, "PUT", path, editor, get.Header().Get("ETag"), fillOnly)
	if tag(meter) != readingTag {
		t.Fatal("editing the fill changed its reading")
	}
	fillTag := tag(path)
	base := strings.TrimSuffix(strings.TrimSpace(strings.ReplaceAll(fillOnly, "2026-01-02", "2026-01-04")), "}")
	reading := `,"odometer_reading":{"vehicle_id":"` + carID + `","observed_on":"2026-01-03","observed_at":"2026-01-03T21:30:00-06:00","reading":12001,"unit":"mi"}`
	etag := fmt.Sprintf(`,"odometer_reading_etag":%q`, readingTag)
	both := base + reading + etag + "}"
	for _, tc := range []struct {
		status        int
		version, body string
	}{
		{422, fillTag, base + reading + "}"},
		{422, fillTag, base + etag + "}"},
		{422, fillTag, strings.Replace(both, meterID, otherID, 1)},
		{422, fillTag, base + strings.Replace(reading, carID, otherID, 1) + etag + "}"},
		{422, fillTag, strings.Replace(both, "2026-01-03T", "2026-02-01T", 1)},
		{422, fillTag, strings.ReplaceAll(both, "2026-01-03", "2099-01-03")},
		{422, fillTag, strings.ReplaceAll(both, "2026-01-04", "0026-01-04")},
		{412, get.Header().Get("ETag"), both},
		{412, fillTag, base + reading + `,"odometer_reading_etag":"stale"}`},
		// PostgreSQL rejects the fill after the reading has been written.
		{422, fillTag, base + reading + etag + `,"notes":"private\u0000"}`},
	} {
		request(t, h, tc.status, "PUT", path, editor, tc.version, tc.body)
		if tag(meter) != readingTag || tag(path) != fillTag {
			t.Fatal("failed correction changed a record")
		}
	}
	request(t, h, 204, "PUT", path, editor, fillTag, both)
	if createdID(t, h, fillPath, tech, testKey, purchase) != id {
		t.Fatal("lost purchase receipt")
	}
	var ok bool
	err := db.QueryRow(t.Context(), `SELECT f.filled_on='2026-01-04' AND f.filled_at='2026-01-04 08:00Z' AND f.time_zone='+01:00'
		AND r.observed_on='2026-01-03' AND r.observed_at='2026-01-04 03:30Z' AND r.time_zone='-06:00'
		AND r.reading=12001 AND r.id=$2 AND r.changed_by=u.id AND f.changed_by=u.id
		FROM fuel_fills f JOIN odometer_readings r ON r.id=f.odometer_reading_id
		JOIN users u ON u.username='editor' WHERE f.id=$1`, id, meterID).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("lost independent dates, offsets or attribution: %v", err)
	}
}

func TestUnavailableEditReferences(t *testing.T) {
	t.Parallel()
	h, _, member, _ := historyFixture(t)
	for i, tc := range []struct{ path, initial, edit, field string }{
		{squawkPath, simpleReport, simpleReport + `,"reason":"Assign"`, "assigned_to"},
		{squawkPath, simpleReport, simpleReport + `,"reason":"Route"`, "workshop_id"},
		{squawkPath, simpleReport, simpleReport + `,"reason":"Trip"`, "event_id"},
		{logbookPath, dayNote, dayNote, "author_id"},
		{wheelsPath, `{"name":"Front"`, `{"name":"Front"`, "wheel_set_id"},
		{workPath, simpleVisit, simpleVisit, "odometer_in_id"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			path := tc.path + "/" + createdID(t, h, tc.path, member, workKey(500+i), tc.initial+"}")
			version := workTag(t, h, path, member)
			body := tc.edit + `,"` + tc.field + `":"` + nextKey + `"}`
			err := request(t, h, 422, "PUT", path, member, version, body)
			if !strings.Contains(err.Body.String(), tc.field) || version != workTag(t, h, path, member) {
				t.Fatal("invalid link must name the field and leave the record unchanged")
			}
			request(t, h, 404, "PUT", tc.path+"/"+testKey, member, version, body)
		})
	}
}
