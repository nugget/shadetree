package web_test

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/web"
)

// newHandler seeds a database with synthetic vehicles and fills and returns
// the pages' handler and its request log.
func newHandler(t *testing.T) (http.Handler, *bytes.Buffer) {
	t.Helper()
	pool := dbtest.NewPool(t)
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO vehicles (id, name, model_year, make, model, distance_unit, volume_unit, deleted_at)
		OVERRIDING SYSTEM VALUE VALUES
			(1, '1999 Example Roadster', 1999, 'Example', 'Roadster', 'mi', 'us_gal', NULL),
			(2, 'Old Hatch', NULL, '', '', 'mi', 'us_gal', NULL),
			(3, 'Sold Car', NULL, '', '', 'mi', 'us_gal', now());
		INSERT INTO fuel_logs (vehicle_id, filled_at, odometer, volume, unit_price, cost_cents, partial,
			follows_missed_fill, fuel_grade, station, notes, import_source) VALUES
			(1, '2024-03-01T14:00:00Z', 1000, 10, 3.5, 3500, false, true, '91 Octane', 'Example Station', '', 'roadtrip:fuel:R:1'),
			(1, '2024-03-08T06:00:00Z', 1300, 10, NULL, 3010, false, false, '', '', E'Line one\nLine <b>two</b>', 'lubelogger:gasrecords:7'),
			(1, '2024-03-15T15:30:00Z', 1500, 4, NULL, NULL, true, false, '', '', '', NULL),
			(1, '2024-03-22T15:30:00Z', 1700, 5, NULL, NULL, false, false, '', '', '', NULL),
			(3, '2024-03-22T15:30:00Z', 10, 5, NULL, NULL, false, false, '', '', '', NULL)`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	chicago, err := time.LoadLocation("America/Chicago")
	if err != nil {
		t.Fatalf("load timezone: %v", err)
	}
	var log bytes.Buffer
	handler, err := web.New(store.New(pool), web.Options{Garage: "Example Garage", Location: chicago, PublicHost: "shadetree.example.ts.net"},
		slog.New(slog.NewJSONHandler(&log, nil)))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return handler, &log
}

func TestPages(t *testing.T) {
	t.Parallel()
	handler, log := newHandler(t)
	tests := []struct {
		name, method, path string
		host               string
		header             map[string]string
		wantStatus         int
		wantHeader         map[string]string
		want               []string // in this order
		wantNot            []string
	}{
		{
			name: "fleet", path: "/", wantStatus: http.StatusOK,
			want: []string{
				"<title>Fleet · Example Garage</title>", "2 vehicles<",
				`<a href="/vehicles/1">1999 Example Roadster</a>`, ">4<", "2024-03-22", "1,700", "36.84 MPG",
				`<a href="/vehicles/2">Old Hatch</a>`, ">0<", "—",
			},
			wantNot: []string{"Sold Car"},
		},
		{
			name: "fuel log, newest first", path: "/vehicles/1", wantStatus: http.StatusOK,
			want: []string{
				"<h1>1999 Example Roadster</h1>", "1999 Example Roadster. Distances in mi, fuel in US gallons",
				"<dd>29.000</dd>", "<dd>65.10</dd>", "<dd>36.84 MPG</dd>",
				"2024-03-22 10:30", "1,700", "44.44",
				"2024-03-15 10:30", "Partial",
				"2024-03-08<", "30.10", "30.00", "from LubeLogger", "Line one\nLine &lt;b&gt;two&lt;/b&gt;",
				"2024-03-01 08:00", "3.500", "35.00", "After a missed fill", "91 Octane · Example Station · from Road Trip",
			},
			wantNot: []string{"<b>two</b>"},
		},
		{name: "vehicle without fuel", path: "/vehicles/2", wantStatus: http.StatusOK, want: []string{"No fuel recorded."}},
		{name: "deleted vehicle", path: "/vehicles/3", wantStatus: http.StatusNotFound, want: []string{"Not found"}},
		{name: "unknown vehicle", path: "/vehicles/99", wantStatus: http.StatusNotFound},
		{name: "vehicle ID not a number", path: "/vehicles/abc", wantStatus: http.StatusNotFound},
		{name: "negative vehicle ID", path: "/vehicles/-1", wantStatus: http.StatusNotFound},
		{name: "zero vehicle ID", path: "/vehicles/0", wantStatus: http.StatusNotFound},
		{name: "vehicle ID with a plus sign", path: "/vehicles/+1", wantStatus: http.StatusNotFound, wantNot: []string{"Roadster"}},
		{name: "vehicle ID with a leading zero", path: "/vehicles/01", wantStatus: http.StatusNotFound, wantNot: []string{"Roadster"}},
		{name: "vehicle ID out of range", path: "/vehicles/9223372036854775808", wantStatus: http.StatusNotFound},
		{name: "unknown page", path: "/settings", wantStatus: http.StatusNotFound},
		{
			name: "stylesheet", path: "/static/app.css", wantStatus: http.StatusOK, want: []string{"--wdw-font-sans"},
			wantHeader: map[string]string{"Content-Type": "text/css; charset=utf-8"},
		},
		{name: "no static directory listing", path: "/static/", wantStatus: http.StatusNotFound, wantNot: []string{"app.css"}},
		{name: "unknown static file", path: "/static/missing.css", wantStatus: http.StatusNotFound},
		{name: "tokens keep their license", path: "/static/tokens.css", wantStatus: http.StatusOK, want: []string{"MIT License", "Wheels Down Workshop"}},
		{
			name: "cross-origin POST", method: http.MethodPost, path: "/",
			header: map[string]string{"Sec-Fetch-Site": "cross-site"}, wantStatus: http.StatusForbidden,
		},
		{name: "same-origin POST", method: http.MethodPost, path: "/", wantStatus: http.StatusMethodNotAllowed},
		{name: "localhost", path: "/vehicles/2", host: "localhost:8080", wantStatus: http.StatusOK},
		{name: "IPv6 loopback", path: "/vehicles/2", host: "[::1]:8080", wantStatus: http.StatusOK},
		{name: "rebound host name", path: "/vehicles/1", host: "attacker.example:8080", wantStatus: http.StatusMisdirectedRequest,
			wantNot: []string{"Roadster"}},
		{name: "LAN address", path: "/", host: "192.168.1.5:8080", wantStatus: http.StatusMisdirectedRequest},
		{name: "public host", path: "/vehicles/2", host: "Shadetree.Example.ts.net", wantStatus: http.StatusOK},
		{name: "another tailnet name", path: "/", host: "other.example.ts.net", wantStatus: http.StatusMisdirectedRequest},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			method := test.method
			if method == "" {
				method = http.MethodGet
			}
			request := httptest.NewRequestWithContext(t.Context(), method, test.path, nil)
			request.Host = "127.0.0.1:8080"
			if test.host != "" {
				request.Host = test.host
			}
			for key, value := range test.header {
				request.Header.Set(key, value)
			}
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			response := recorder.Result()
			body, err := io.ReadAll(response.Body)
			if err != nil {
				t.Fatalf("read body: %v", err)
			}
			if err := response.Body.Close(); err != nil {
				t.Fatalf("close body: %v", err)
			}
			if response.StatusCode != test.wantStatus {
				t.Fatalf("status = %d, want %d; body:\n%s", response.StatusCode, test.wantStatus, body)
			}
			if csp := response.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") ||
				response.Header.Get("X-Content-Type-Options") != "nosniff" {
				t.Fatalf("missing security headers: %v", response.Header)
			}
			for key, want := range test.wantHeader {
				if got := response.Header.Get(key); got != want {
					t.Fatalf("header %s = %q, want %q", key, got, want)
				}
			}
			rest := string(body)
			for _, want := range test.want {
				i := strings.Index(rest, want)
				if i < 0 {
					t.Fatalf("body lacks %q after the earlier expectations; body:\n%s", want, body)
				}
				rest = rest[i+len(want):]
			}
			for _, unwanted := range test.wantNot {
				if strings.Contains(string(body), unwanted) {
					t.Fatalf("body contains %q", unwanted)
				}
			}
		})
	}
	if !strings.Contains(log.String(), `"msg":"http request","method":"GET","path":"/vehicles/1","status":200`) {
		t.Fatalf("request log lacks the fuel log request:\n%s", log.String())
	}
}
