package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"log/slog"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/passkey"
	"github.com/nugget/shadetree/internal/store"
)

var browserPagePaths = []string{
	"/{$}", "/app/vehicle/{id}", "/app/media/{id}", "/app/media.js", "/app/file.js", "/app/reader.js",
	"/app/vehicle/{id}/fuel", "/app/vehicle/{id}/fuel/new",
	"/app/work/{id}", "/app/work.js", "/app/work.css",
	"/app/vehicle/{id}/timeline", "/app/timeline.js", "/app/overview.js", "/app/activity.js", "/app/activity.css",
	"/app/fuel.js", "/app/fuel-history.js", "/app/fillup.js", "/app/fuel.css",
	"/app/exifr.js", "/app/fill-draft.js", "/app/fill-photos.js", "/app/photo-data.js", "/app/fill-stop.js",
	"/app/fill-map.js", "/app/street-map.js", "/app/fill-checks.js",
	"/app/maplibre-gl.mjs", "/app/maplibre-gl-worker.mjs", "/app/maplibre/LICENSE",
	"/app/preferences", "/app/preferences/profile", "/app/preferences/appearance", "/app/preferences/security",
	"/app/preferences/vehicles", "/app/profile.js", "/app/personal.js", "/app/order.js", "/app/reorder.js", "/app/settings.css",
	"/app/settings", "/app/settings/identity", "/app/settings/contact", "/app/settings/defaults", "/app/settings/accounts",
	"/app/vehicles.js", "/app/picker.js", "/app/picker.css", "/app/appearance.js", "/app/color.js", "/app/image.js",
	"/app/format.js", "/app/session.js", "/app/shell.js", "/app/vehicle.js", "/app/fleet.js",
	"/app/preferences.js", "/app/accounts.js", "/app/settings.js", "/app/styles.css",
}

func TestBrowserPages(t *testing.T) {
	t.Parallel()
	b, owner, _ := webFixture(t)
	// Use a distinctive marker that cannot match the public PDF reader controls.
	if _, err := store.AddUser(t.Context(), owner, "private-reader", store.Viewer); err != nil {
		t.Fatal(err)
	}
	off := New(nil, slog.New(slog.DiscardHandler))
	for _, pattern := range browserPagePaths {
		path := strings.NewReplacer("{id}", carID, "{$}", "").Replace(pattern)
		request(t, off, 404, "GET", path, "", "", "")
		rec := request(t, b.h, 200, "GET", path, "", "", "")
		h := rec.Header()
		if h.Get("Referrer-Policy") != "no-referrer" || !strings.Contains(h.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Fatalf("missing page protections at %s", path)
		}
		policy := referencePolicy
		if strings.HasSuffix(path, "/fuel/new") || path == "/app/maplibre-gl-worker.mjs" {
			policy = strings.Replace(referencePolicy, "connect-src 'self';", "connect-src 'self' https://tiles.openfreemap.org;", 1)
		}
		if h.Get("Content-Security-Policy") != policy {
			t.Fatalf("unexpected external access at %s", path)
		}
		if strings.HasSuffix(path, ".mjs") {
			want := "f99eb3be858d8282bb7d02c7b5523e733b5a1dbd2ed9fcd80ca0439d9ee2b2f5"
			if path == "/app/maplibre-gl-worker.mjs" {
				want = "e3fcb6ebf12f6192267019387b9d430c84303a78102e8270340f5366099dbd57"
			}
			if h.Get("Content-Type") != "text/javascript" || fmt.Sprintf("%x", sha256.Sum256(rec.Body.Bytes())) != want {
				t.Fatalf("unexpected MapLibre module at %s", path)
			}
			continue
		}
		if path == "/app/maplibre/LICENSE" {
			if !strings.Contains(rec.Body.String(), "MapLibre contributors") {
				t.Fatal("missing MapLibre license")
			}
			continue
		}
		if strings.HasSuffix(path, ".js") || strings.HasSuffix(path, ".css") {
			continue
		}
		if h.Get("Cache-Control") != "no-store" || !strings.Contains(rec.Body.String(), "<main hidden>") ||
			strings.Contains(rec.Body.String(), "private-reader") || strings.Contains(rec.Body.String(), carID) {
			t.Fatalf("unexpected public content at %s", path)
		}
	}
	request(t, off, 404, "GET", "/app/accounts", "", "", "")
	redirect := request(t, b.h, 308, "GET", "/app/accounts", "", "", "")
	if got := redirect.Header().Get("Location"); got != "/app/settings/accounts" {
		t.Fatalf("accounts redirect = %q", got)
	}
	request(t, b.h, 400, "GET", "/app/accounts?extra=1", "", "", "")
	request(t, b.h, 404, "GET", "/app/settings/unknown", "", "", "")
	request(t, b.h, 404, "GET", "/unknown", "", "", "")
	request(t, b.h, 404, "GET", "/app/layout.html", "", "", "")
	request(t, b.h, 400, "GET", "/?extra=1", "", "", "")
}

// TestBrowserWorkflow runs a virtual passkey against the real HTTPS handler
// and disposable restricted login. The browser only receives synthetic data.
func TestBrowserWorkflow(t *testing.T) {
	if os.Getenv("SHADETREE_TEST_CHROME") == "" {
		t.Skip("use just browser-check to exercise the browser")
	}
	server := httptest.NewUnstartedServer(nil)
	defer server.Close()
	_, port, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	origin := "https://garage.example:" + port
	b, db, _ := browserFixture(t, origin, testRenderer(t, nil))
	site, err := passkey.New(origin)
	if err != nil {
		t.Fatal(err)
	}
	link, err := store.Provision(t.Context(), db, site, "other", false)
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := store.IssueToken(t.Context(), db, "other", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	const profile = `{"display_name":"Test coupe","model_year":2020,"notes":"Keep this note","display_color":"#794de1"}`
	id := createdID(t, b.h, fleetPath, token, testKey, profile)
	createdID(t, b.h, fleetPath, token, workKey(4), `{"display_name":"Test van","odometer_unit":"km"}`)
	createdID(t, b.h, fleetPath, token, workKey(5),
		`{"display_name":"Retired support truck with a very long workshop nickname","retired_on":"2001-05-05"}`)
	// Exercise a scrolling picker with both extremes of the display palette.
	for i, color := range []string{"#ffffff", "#000000", "#777777", "#00709e", "#ffd400", "#840010", "#335533", "#da8022", "#1f1f1f"} {
		createdID(t, b.h, fleetPath, token, workKey(50+i),
			fmt.Sprintf(`{"display_name":"Truck %d","display_color":%q}`, i, color))
	}
	file := sendFile(t, b.h, 201, token, fillKey, "file", thumbnailPNG(t))
	attachment := createdID(t, b.h, attachmentPath, token, nextKey, `{"media_id":"`+file+`","vehicle_id":"`+id+`"}`)
	path := fleetPath + "/" + id
	request(t, b.h, 204, "PUT", path, token, workTag(t, b.h, path, token),
		strings.TrimSuffix(profile, "}")+`,"thumbnail_attachment_id":"`+attachment+`"}`)
	// Put an older purchase with no price or odometer beyond the first page.
	for i := range store.HistoryPageSize {
		day := time.Date(2025, 12, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -i)
		createdID(t, b.h, fillPath, token, workKey(100+i), fmt.Sprintf(
			`{"vehicle_id":%q,"filled_on":%q,"volume":10.125,"volume_unit":"gal_us","cost":30.5,
			"currency":"USD","fuel_grade":"Premium","station":"Example Stop","latitude":0.5,"longitude":-1.25,"odometer":{"reading":%d,"unit":"mi"}}`,
			id, day.Format(time.DateOnly), 12000-i*200))
	}
	createdID(t, b.h, fillPath, token, workKey(200), `{"vehicle_id":"`+id+`","filled_on":"2024-01-01",
		"volume":4,"volume_unit":"gal_imperial","notes":"Earlier receipt"}`)

	vehicle := `{"vehicle_id":"` + id + `",`
	service := createdID(t, b.h, servicesPath, token, workKey(301), `{"name":"Oil and filter"}`)
	var tech string
	if err := db.QueryRow(t.Context(), "SELECT id::text FROM users WHERE username='other'").Scan(&tech); err != nil {
		t.Fatal(err)
	}
	report := createdID(t, b.h, squawkPath, token, workKey(306), vehicle+`"observed_on":"2025-12-08","summary":"Inspect brake pads",
        "impact":"restricted","restriction":"No track use","notes":"Check inner pad wear"}`)
	visit := createdID(t, b.h, workPath, token, workKey(302), vehicle+`"started_on":"2025-12-04","completed_on":"2025-12-05",
        "provider_kind":"in_house","technicians":["`+tech+`"],"summary":"Winter service","notes":"Annual inspection and oil service.",
        "cost":149.5,"currency":"USD","invoice_number":"00042-A","work_kind":"mixed","card_present":false,
        "splits":[{"amount":100,"work_kind":"maintenance","expected":true},{"amount":49.5,"work_kind":"repair","expected":false}],
        "squawks":[{"squawk_id":"`+report+`","outcome":"Pads ordered"}],"services":[{"service_id":"`+service+`","notes":"Replaced filter"}]}`)
	createdID(t, b.h, attachmentPath, token, workKey(308), `{"media_id":"`+file+`","work_record_id":"`+visit+`","caption":"Workshop invoice"}`)
	observation := vehicle + `"work_record_id":"` + visit + `",`
	metric := createdID(t, b.h, metricsPath, token, workKey(303), finding)
	createdID(t, b.h, setsPath, token, workKey(304), observation+`"observed_on":"2025-12-06",
        "readings":[{"metric_id":"`+metric+`","boolean_value":false}]}`)
	metal := createdID(t, b.h, metricsPath, token, workKey(309), quantity)
	particles := createdID(t, b.h, metricsPath, token, workKey(310), `{"name":"Particles","result_kind":"numeric"}`)
	set := createdID(t, b.h, setsPath, token, workKey(311), observation+`"observed_on":"2024-06-01","readings":[
        {"metric_id":"`+metal+`","value":0.0000100,"qualifier":"<","unit":"ppm"},
        {"metric_id":"`+particles+`","value":9007199254740993,"unit":"particles"}]}`)
	createdID(t, b.h, attachmentPath, token, workKey(312), `{"media_id":"`+file+`","measurement_set_id":"`+set+`","caption":"Lab report"}`)
	createdID(t, b.h, eventsPath, token, workKey(305), vehicle+`"name":"Club day","kind":"track_day",
        "started_on":"2025-12-07","finished_on":"2025-12-08"}`)
	createdID(t, b.h, registrationPath, token, workKey(307), vehicle+`"starts_on":"2025-01-01","expires_on":"2030-01-01"}`)

	server.Config.Handler = b.h
	server.StartTLS()
	pin := sha256.Sum256(server.Certificate().RawSubjectPublicKeyInfo)
	ctx, cancel := context.WithTimeout(t.Context(), 75*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "../../scripts/check-browser.mjs")
	cmd.Stdin = strings.NewReader(link.URL)
	cmd.Env = append(os.Environ(), "TEST_PROFILE="+t.TempDir(), "TEST_CERT="+base64.StdEncoding.EncodeToString(pin[:]))
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("browser workflow failed: %v", err)
	}
	if users := listUsers(t, b.h, token); len(users) != 3 {
		t.Fatal("expected one additional account")
	}
}
