package api

import (
	"bytes"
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
	"github.com/nugget/shadetree/internal/site"
	"github.com/nugget/shadetree/internal/store"
)

func TestBrowserPages(t *testing.T) {
	t.Parallel()
	b, owner, _ := webFixture(t)
	// Use a distinctive marker that cannot match the public PDF reader controls.
	if _, err := store.AddUser(t.Context(), owner, "private-reader", store.Viewer); err != nil {
		t.Fatal(err)
	}
	off := New(nil, slog.New(slog.DiscardHandler))
	for pattern := range (server{}).browserRoutes() {
		path := strings.NewReplacer("{id}", carID, "{setID}", otherID, "{lamp}", "oil", "{$}", "").Replace(pattern)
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
		if !strings.HasPrefix(h.Get("Content-Type"), "text/html") {
			checkAssetCache(t, b.h, path, "", rec)
		}
		if path == "/app/shadetree.png" {
			if h.Get("Content-Type") != "image/png" || !bytes.Equal(rec.Body.Bytes(), site.Logomark.Default()) {
				t.Fatal("expected the bundled Shadetree icon")
			}
			continue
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
		if path == "/app/exifr/LICENSE" {
			if rec.Body.Len() == 0 {
				t.Fatal("missing exifr license")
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
		fuel := pattern == "/app/vehicle/{id}" || pattern == "/app/vehicle/{id}/{lamp}" ||
			strings.HasPrefix(pattern, "/app/vehicle/{id}/fuel")
		if strings.Contains(rec.Body.String(), `href="/app/fuel.css"`) != fuel {
			t.Fatalf("wrong fuel stylesheet dependency at %s", path)
		}
		main := "<main hidden>"
		if path == "/api/v1/auth/" {
			main = "<main class="
		}
		if h.Get("Cache-Control") != "no-store" || h.Get("ETag") != "" || !strings.Contains(rec.Body.String(), main) ||
			strings.Contains(rec.Body.String(), "private-reader") || strings.Contains(rec.Body.String(), carID) {
			t.Fatalf("unexpected public content at %s", path)
		}
	}
	request(t, off, 404, "GET", "/app/accounts", "", "", "")
	request(t, b.h, 404, "GET", "/app/accounts", "", "", "")
	request(t, b.h, 404, "GET", "/app/settings/unknown", "", "", "")
	request(t, b.h, 404, "GET", "/app/vehicle/"+carID+"/oil/extra", "", "", "")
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
	selected := os.Getenv("SHADETREE_TEST_AREA")
	ran := false
	for _, area := range []string{"guest", "preferences", "capture", "timeline", "journal", "measurements", "dashboard", "wheels", "services", "vehicle", "fillups", "media", "administration"} {
		if selected != "" && selected != area {
			continue
		}
		ran = true
		t.Run(area, func(t *testing.T) { browserArea(t, area) })
	}
	if !ran {
		t.Fatalf("unknown browser area %q", selected)
	}
}

// Each area gets a new database, server, enrollment and browser profile.
// A failed workflow cannot change the starting state of the next one.
func browserArea(t *testing.T, area string) {
	server := httptest.NewUnstartedServer(nil)
	defer server.Close()
	_, port, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	origin := "https://garage.example:" + port
	b, db, _ := browserFixture(t, origin, testRenderer(t, nil), area == "guest")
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
	van := createdID(t, b.h, fleetPath, token, workKey(4), `{"display_name":"Test van","odometer_unit":"km"}`)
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
	service := createdID(t, b.h, servicesPath, token, workKey(301), `{"name":"Oil and filter","indicator":"oil"}`)
	if area == "dashboard" || area == "services" || area == "guest" || area == "journal" {
		// A newly imported vehicle can have a meter and a registration
		// deadline before anyone has configured a service schedule.
		var renewal, warning string
		if err := db.QueryRow(t.Context(), "SELECT (evaluated_on+45)::text,evaluated_on::text FROM workshop_calendar").Scan(&renewal, &warning); err != nil {
			t.Fatal(err)
		}
		createdID(t, b.h, readingPath, token, workKey(316),
			`{"vehicle_id":"`+van+`","observed_on":"2025-01-01","reading":8000,"unit":"km"}`)
		createdID(t, b.h, registrationPath, token, workKey(317),
			`{"vehicle_id":"`+van+`","starts_on":"2025-01-01","expires_on":"`+renewal+`"}`)
		createdID(t, b.h, registrationPath, token, workKey(318),
			vehicle+`"starts_on":"2025-01-01","expires_on":"`+renewal+`","remind_on":"`+warning+`"}`)
		brakes := createdID(t, b.h, servicesPath, token, workKey(315), `{"name":"Brake inspection","indicator":"brakes"}`)
		createdID(t, b.h, schedulesPath, token, workKey(313), vehicle+`"service_id":"`+brakes+`","source":"manufacturer",
			"schedule_kind":"one_time","first_distance":14500,"distance_unit":"mi","enabled":true}`)
		createdID(t, b.h, schedulesPath, token, workKey(314), vehicle+`"service_id":"`+service+`","source":"owner",
			"schedule_kind":"rolling","interval_months":6,"enabled":true}`)
		battery := createdID(t, b.h, servicesPath, token, workKey(319), `{"name":"Battery check","indicator":"battery"}`)
		createdID(t, b.h, schedulesPath, token, workKey(320), vehicle+`"service_id":"`+battery+`","source":"manufacturer",
			"schedule_kind":"rolling","interval_distance":13000,"distance_unit":"mi","enabled":true}`)
	} else {
		createdID(t, b.h, registrationPath, token, workKey(307), vehicle+`"starts_on":"2025-01-01","expires_on":"2030-01-01"}`)
	}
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
	createdID(t, b.h, eventsPath, token, workKey(305), `{"vehicles":[{"vehicle_id":"`+id+`"}],"name":"Club day","kind":"track_day",
        "started_on":"2025-12-07","finished_on":"2025-12-08"}`)

	server.Config.Handler = b.h
	server.StartTLS()
	pin := sha256.Sum256(server.Certificate().RawSubjectPublicKeyInfo)
	ctx, cancel := context.WithTimeout(t.Context(), 75*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "../../scripts/browser/run.mjs")
	cmd.Stdin = strings.NewReader(link.URL)
	cmd.Env = append(os.Environ(), "TEST_AREA="+area, "TEST_PROFILE="+t.TempDir(),
		"TEST_CERT="+base64.StdEncoding.EncodeToString(pin[:]))
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("browser workflow failed: %v", err)
	}
	want := 2
	if area == "administration" {
		want += 2 // The administrator invites a viewer and a member.
	}
	if users := listUsers(t, b.h, token); len(users) != want {
		t.Errorf("got %d accounts, want %d", len(users), want)
	}
}
