package web_test

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/site"
	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/web"
)

// newHandler seeds a database with synthetic vehicles and fills, a user,
// alice, whose password is password, and a site name, and returns the
// pages' handler, its request log, and the accounts.
func newHandler(t *testing.T) (http.Handler, *bytes.Buffer, *account.Service) {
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
	accounts := account.New(pool, account.Options{CheapHashes: true})
	if _, err := accounts.AddUser(t.Context(), "alice", "Alice Example", false); err != nil {
		t.Fatalf("AddUser() error = %v", err)
	}
	link, err := accounts.CreatePasswordLink(t.Context(), "alice")
	if err != nil {
		t.Fatalf("CreatePasswordLink() error = %v", err)
	}
	if _, err := accounts.SetPassword(t.Context(), link.Secret, password); err != nil {
		t.Fatalf("SetPassword() error = %v", err)
	}
	records := store.New(pool)
	if _, err := records.SaveSettings(t.Context(), 0, func(f *site.Fields) { f.SiteName = "Example Garage" }); err != nil {
		t.Fatalf("SaveSettings() error = %v", err)
	}
	var log bytes.Buffer
	handler, err := web.New(records, accounts, web.Options{Location: chicago},
		slog.New(slog.NewJSONHandler(&log, nil)))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return handler, &log, accounts
}

// password is alice's.
const password = "correct horse battery staple"

func TestPages(t *testing.T) {
	t.Parallel()
	handler, log, accounts := newHandler(t)
	started, err := accounts.SignIn(t.Context(), "alice", password)
	if err != nil {
		t.Fatalf("SignIn() error = %v", err)
	}
	tests := []struct {
		name, method, path string
		anonymous          bool
		header             map[string]string
		wantStatus         int
		wantHeader         map[string]string
		want               []string // in this order
		wantNot            []string
	}{
		{
			name: "fleet", path: "/", wantStatus: http.StatusOK,
			want: []string{
				"<title>Fleet · Example Garage</title>", "<span>Alice Example</span>", "2 vehicles<",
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
		{name: "unknown page", path: "/nowhere", wantStatus: http.StatusNotFound},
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
		{name: "fuel log without a session", path: "/vehicles/1", anonymous: true, wantStatus: http.StatusSeeOther,
			wantHeader: map[string]string{"Location": "/signin?next=%2Fvehicles%2F1"}, wantNot: []string{"Roadster"}},
		{name: "any host name", path: "/vehicles/2", header: map[string]string{"Host": "garage.example"},
			wantStatus: http.StatusOK},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			method := test.method
			if method == "" {
				method = http.MethodGet
			}
			request := httptest.NewRequestWithContext(t.Context(), method, test.path, nil)
			if !test.anonymous {
				request.Header.Set("Cookie", "__Host-shadetree="+started.Secret)
			}
			for key, value := range test.header {
				request.Header.Set(key, value)
			}
			if host := test.header["Host"]; host != "" {
				request.Host = host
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

// TestSignInJourney follows a person from the link an operator gives them,
// through setting a password and signing in, to signing out, against the
// real accounts.
func TestSignInJourney(t *testing.T) {
	t.Parallel()
	handler, log, accounts := newHandler(t)
	link, err := accounts.CreatePasswordLink(t.Context(), "alice")
	if err != nil {
		t.Fatalf("CreatePasswordLink() error = %v", err)
	}
	// send returns the status, the Location, and the session cookie that
	// set, if any.
	send := func(method, path string, form url.Values, session string) (int, string, string) {
		t.Helper()
		var body io.Reader
		if form != nil {
			body = strings.NewReader(form.Encode())
		}
		request := httptest.NewRequestWithContext(t.Context(), method, path, body)
		if form != nil {
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if session != "" {
			request.Header.Set("Cookie", "__Host-shadetree="+session)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		response := recorder.Result()
		if err := response.Body.Close(); err != nil {
			t.Fatalf("close body: %v", err)
		}
		set := ""
		for _, cookie := range response.Cookies() {
			if cookie.Name == "__Host-shadetree" {
				set = cookie.Value
			}
		}
		return recorder.Code, recorder.Header().Get("Location"), set
	}
	const newPassword = "a much longer passphrase than before"
	if code, _, _ := send(http.MethodGet, web.PasswordLinkPath(link.Secret), nil, ""); code != http.StatusOK {
		t.Fatalf("GET the password link = %d, want 200", code)
	}
	code, location, _ := send(http.MethodPost, "/password", url.Values{"token": {link.Secret},
		"password": {newPassword}, "confirm": {newPassword}}, "")
	if code != http.StatusSeeOther || location != "/signin?password=set" {
		t.Fatalf("POST /password = %d to %q, want 303 to sign in", code, location)
	}
	if code, _, _ := send(http.MethodGet, web.PasswordLinkPath(link.Secret), nil, ""); code != http.StatusNotFound {
		t.Fatalf("GET the used password link = %d, want 404", code)
	}
	if code, _, _ := send(http.MethodPost, "/signin", url.Values{"username": {"alice"}, "password": {password}},
		""); code != http.StatusUnauthorized {
		t.Fatalf("sign in with the old password = %d, want 401", code)
	}
	code, location, session := send(http.MethodPost, "/signin", url.Values{"username": {"alice"},
		"password": {newPassword}, "next": {"/vehicles/1"}}, "")
	if code != http.StatusSeeOther || location != "/vehicles/1" || session == "" {
		t.Fatalf("sign in = %d to %q with a session %v, want 303 to the fuel log", code, location, session != "")
	}
	if code, _, _ := send(http.MethodGet, "/vehicles/1", nil, session); code != http.StatusOK {
		t.Fatalf("GET the fuel log signed in = %d, want 200", code)
	}
	if code, _, _ := send(http.MethodPost, "/signout", url.Values{}, session); code != http.StatusSeeOther {
		t.Fatalf("sign out = %d, want 303", code)
	}
	if code, _, _ := send(http.MethodGet, "/vehicles/1", nil, session); code != http.StatusSeeOther {
		t.Fatalf("GET the fuel log after signing out = %d, want 303 to sign in", code)
	}
	for _, secret := range []string{link.Secret, session, newPassword, password} {
		if strings.Contains(log.String(), secret) {
			t.Fatalf("the request log holds a secret:\n%s", log.String())
		}
	}
	for _, want := range []string{`"msg":"password set","username":"alice"`, `"msg":"signed in","username":"alice"`,
		`"msg":"sign-in refused","reason":"sign-in failed: wrong password for user \"alice\""`,
		`"msg":"session refused","path":"/vehicles/1","reason":"invalid session: session`} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("log lacks %s:\n%s", want, log.String())
		}
	}
}
