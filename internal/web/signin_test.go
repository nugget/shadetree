package web

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/nugget/shadetree/internal/account"
)

// Synthetic secrets that stubAccounts accepts.
const (
	goodSession  = "1111111111111111111111111111111111111111111111111111111111111111"
	goodLink     = "2222222222222222222222222222222222222222222222222222222222222222"
	goodPassword = "correct horse battery staple"
)

// stubAccounts is a synthetic [Accounts]. It signs alice in with
// goodPassword, knows the session goodSession and the password link
// goodLink, and refuses everything else. With err set, every call fails
// with it instead, as an outage would. ended, when set, collects the
// secrets that EndSession was given. With admin set, alice is an
// administrator.
type stubAccounts struct {
	err   error
	ended *[]string
	admin bool
}

var alice = account.Principal{UserID: 7, Username: "alice", DisplayName: "Alice Example"}

func (s stubAccounts) SignIn(_ context.Context, username, password string) (account.Started, error) {
	if s.err != nil {
		return account.Started{}, s.err
	}
	if username != "alice" || password != goodPassword {
		return account.Started{}, fmt.Errorf("%w: synthetic", account.ErrSignInFailed)
	}
	return account.Started{Secret: goodSession, ExpiresAt: time.Now().Add(account.SessionLifetime), Principal: alice}, nil
}

func (s stubAccounts) Session(_ context.Context, secret string) (account.Principal, time.Time, error) {
	if s.err != nil {
		return account.Principal{}, time.Time{}, s.err
	}
	if secret != goodSession {
		return account.Principal{}, time.Time{}, fmt.Errorf("%w: synthetic", account.ErrInvalidSession)
	}
	p := alice
	p.Admin = s.admin
	return p, time.Now().Add(account.SessionLifetime), nil
}

func (s stubAccounts) EndSession(_ context.Context, secret string) error {
	if s.err != nil {
		return s.err
	}
	if s.ended != nil {
		*s.ended = append(*s.ended, secret)
	}
	return nil
}

func (s stubAccounts) PasswordLink(_ context.Context, secret string) (string, error) {
	if s.err != nil {
		return "", s.err
	}
	if secret != goodLink {
		return "", fmt.Errorf("%w: synthetic", account.ErrInvalidLink)
	}
	return "alice", nil
}

func (s stubAccounts) SetPassword(ctx context.Context, secret, _ string) (string, error) {
	return s.PasswordLink(ctx, secret)
}

// signInRequest is one request in TestSignInRoutes. A form makes it a POST.
type signInRequest struct {
	name, method, path string
	form               url.Values
	session            string
	header             map[string]string
	accounts           stubAccounts
	wantStatus         int
	wantLocation       string
	// wantCookie is "set" for a session cookie holding goodSession,
	// "cleared" for one that deletes it, and "" for none.
	wantCookie string
	want       []string
	wantNot    []string
}

// answer is what a handler answered.
type answer struct {
	status  int
	header  http.Header
	cookies []*http.Cookie
	body    string
}

// do sends test's request to a handler over a store with no vehicles and
// returns its answer.
func (test signInRequest) do(t *testing.T) answer {
	t.Helper()
	handler, err := New(stubStore{}, test.accounts, Options{Location: time.UTC},
		slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	method := cmp.Or(test.method, http.MethodGet)
	var body io.Reader
	if test.form != nil {
		method = cmp.Or(test.method, http.MethodPost)
		body = strings.NewReader(test.form.Encode())
	}
	request := httptest.NewRequestWithContext(t.Context(), method, test.path, body)
	if test.form != nil {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if test.session != "" {
		request.Header.Set("Cookie", sessionCookie+"="+test.session)
	}
	for key, value := range test.header {
		request.Header.Set(key, value)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	response := recorder.Result()
	if err := response.Body.Close(); err != nil {
		t.Fatalf("close body: %v", err)
	}
	return answer{status: recorder.Code, header: recorder.Header(), cookies: response.Cookies(), body: recorder.Body.String()}
}

func TestSignInRoutes(t *testing.T) {
	t.Parallel()
	outage := stubAccounts{err: fmt.Errorf("synthetic outage")}
	signIn := func(username, password, next string) url.Values {
		return url.Values{"username": {username}, "password": {password}, "next": {next}}
	}
	setPassword := func(token, password, confirm string) url.Values {
		return url.Values{"token": {token}, "password": {password}, "confirm": {confirm}}
	}
	tests := []signInRequest{
		// Every page but the public ones needs a session.
		{name: "fleet without a session", path: "/", wantStatus: http.StatusSeeOther, wantLocation: "/signin?next=%2F"},
		{name: "vehicle without a session", path: "/vehicles/1?sort=date", wantStatus: http.StatusSeeOther,
			wantLocation: "/signin?next=%2Fvehicles%2F1%3Fsort%3Ddate"},
		{name: "HEAD without a session", method: http.MethodHead, path: "/", wantStatus: http.StatusSeeOther,
			wantLocation: "/signin?next=%2F"},
		{name: "unknown page without a session", path: "/settings", wantStatus: http.StatusSeeOther,
			wantLocation: "/signin?next=%2Fsettings"},
		{name: "POST without a session", path: "/", form: url.Values{}, wantStatus: http.StatusSeeOther,
			wantLocation: "/signin"},
		{name: "unknown session", path: "/", session: strings.Repeat("3", 64), wantStatus: http.StatusSeeOther,
			wantLocation: "/signin?next=%2F", wantCookie: "cleared"},
		{name: "session during an outage", path: "/", session: goodSession, accounts: outage,
			wantStatus: http.StatusInternalServerError, want: []string{"Something went wrong"}},
		{name: "fleet with a session", path: "/", session: goodSession, wantStatus: http.StatusOK, wantCookie: "set",
			want: []string{`<form class="signout" method="post" action="/signout"><span>Alice Example</span>`, "0 vehicles"}},
		{name: "stylesheet without a session", path: "/static/app.css", wantStatus: http.StatusOK},
		{name: "health without a session", path: "/healthz", wantStatus: http.StatusOK, want: []string{"ok"}},

		{name: "sign-in form", path: "/signin?next=%2Fvehicles%2F1", wantStatus: http.StatusOK,
			want: []string{"<title>Sign in · Example Garage</title>", `name="next" value="/vehicles/1"`}},
		{name: "sign-in form sends nowhere else", path: "/signin?next=https%3A%2F%2Fattacker.example%2F",
			wantStatus: http.StatusOK, want: []string{`name="next" value="/"`}},
		{name: "sign-in form after a password is set", path: "/signin?password=set", wantStatus: http.StatusOK,
			want: []string{"Your password is set."}},
		{name: "sign in", path: "/signin", form: signIn("alice", goodPassword, "/vehicles/1"),
			wantStatus: http.StatusSeeOther, wantLocation: "/vehicles/1", wantCookie: "set"},
		{name: "sign in with a capitalized username", path: "/signin", form: signIn(" Alice ", goodPassword, ""),
			wantStatus: http.StatusSeeOther, wantLocation: "/", wantCookie: "set"},
		{name: "sign in sends nowhere else", path: "/signin", form: signIn("alice", goodPassword, "//attacker.example/"),
			wantStatus: http.StatusSeeOther, wantLocation: "/", wantCookie: "set"},
		{name: "wrong password", path: "/signin", form: signIn("alice", "wrong horse battery staple", "/"),
			wantStatus: http.StatusUnauthorized, want: []string{"That username and password don&#39;t match.", `value="alice"`}},
		{name: "sign in during an outage", path: "/signin", form: signIn("alice", goodPassword, "/"), accounts: outage,
			wantStatus: http.StatusInternalServerError},
		{name: "sign in from another site", path: "/signin", form: signIn("alice", goodPassword, "/"),
			header: map[string]string{"Sec-Fetch-Site": "cross-site"}, wantStatus: http.StatusForbidden},

		{name: "sign out", path: "/signout", form: url.Values{}, session: goodSession, wantStatus: http.StatusSeeOther,
			wantLocation: "/signin", wantCookie: "cleared"},
		{name: "sign out without a session", path: "/signout", form: url.Values{}, wantStatus: http.StatusSeeOther,
			wantLocation: "/signin", wantCookie: "cleared"},
		{name: "sign out during an outage", path: "/signout", form: url.Values{}, session: goodSession,
			accounts: outage, wantStatus: http.StatusInternalServerError},
		{name: "sign out from another site", path: "/signout", form: url.Values{}, session: goodSession,
			header: map[string]string{"Sec-Fetch-Site": "cross-site"}, wantStatus: http.StatusForbidden},

		{name: "password form", path: PasswordLinkPath(goodLink), wantStatus: http.StatusOK,
			want: []string{`name="token" value="` + goodLink + `"`, `name="username" value="alice"`},
			// Browsers count UTF-16 units, so a length limit would refuse
			// passwords the server takes.
			wantNot: []string{"minlength", "maxlength"}},
		{name: "password form for a dead link", path: PasswordLinkPath(strings.Repeat("4", 64)),
			wantStatus: http.StatusNotFound, want: []string{"This link doesn't work"}},
		{name: "password form during an outage", path: PasswordLinkPath(goodLink), accounts: outage,
			wantStatus: http.StatusInternalServerError},
		{name: "set a password", path: "/password", form: setPassword(goodLink, goodPassword, goodPassword),
			wantStatus: http.StatusSeeOther, wantLocation: "/signin?password=set"},
		{name: "passwords that differ", path: "/password", form: setPassword(goodLink, goodPassword, goodPassword+"!"),
			wantStatus: http.StatusBadRequest, want: []string{"The two passwords differ.", `value="` + goodLink + `"`}},
		{name: "a short password", path: "/password", form: setPassword(goodLink, "short", "short"),
			wantStatus: http.StatusBadRequest, want: []string{"Use 15 to 256 characters."}},
		{name: "set a password with a dead link", path: "/password",
			form:       setPassword(strings.Repeat("4", 64), goodPassword, goodPassword),
			wantStatus: http.StatusNotFound, want: []string{"This link doesn't work"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got := test.do(t)
			if got.status != test.wantStatus {
				t.Fatalf("status = %d, want %d; body:\n%s", got.status, test.wantStatus, got.body)
			}
			if location := got.header.Get("Location"); location != test.wantLocation {
				t.Errorf("Location = %q, want %q", location, test.wantLocation)
			}
			checkSessionCookie(t, got.cookies, test.wantCookie)
			for _, want := range test.want {
				if !strings.Contains(got.body, want) {
					t.Errorf("body lacks %q; body:\n%s", want, got.body)
				}
			}
			for _, unwanted := range test.wantNot {
				if strings.Contains(got.body, unwanted) {
					t.Errorf("body holds %q", unwanted)
				}
			}
			if !strings.HasPrefix(test.path, "/static/") && got.header.Get("Cache-Control") != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store", got.header.Get("Cache-Control"))
			}
		})
	}
}

// checkSessionCookie checks the session cookie among cookies against want,
// as signInRequest describes it.
func checkSessionCookie(t *testing.T, cookies []*http.Cookie, want string) {
	t.Helper()
	var got *http.Cookie
	for _, cookie := range cookies {
		if cookie.Name == sessionCookie {
			got = cookie
		}
	}
	switch {
	case want == "" && got != nil:
		t.Errorf("Set-Cookie = %v, want none", got)
	case want == "":
	case got == nil:
		t.Errorf("no session cookie, want one %s", want)
	case !got.Secure || !got.HttpOnly || got.SameSite != http.SameSiteLaxMode || got.Path != "/" || got.Domain != "":
		t.Errorf("Set-Cookie = %v, want Secure, HttpOnly, SameSite=Lax, and Path=/ without a Domain", got)
	case want == "set" && (got.Value != goodSession || got.MaxAge < int(account.SessionLifetime/time.Second)-60):
		t.Errorf("Set-Cookie = %v, want the session lasting %v", got, account.SessionLifetime)
	case want == "cleared" && got.MaxAge >= 0:
		t.Errorf("Set-Cookie = %v, want it deleted", got)
	}
}

func TestSignOutEndsTheSession(t *testing.T) {
	t.Parallel()
	var ended []string
	got := signInRequest{path: "/signout", form: url.Values{}, session: goodSession,
		accounts: stubAccounts{ended: &ended}}.do(t)
	if got.status != http.StatusSeeOther || !slices.Equal(ended, []string{goodSession}) {
		t.Fatalf("POST /signout = %d, ended %q; want 303 having ended the session", got.status, ended)
	}
}

// TestSignInThrottle checks that a burst of attempts on one account, or
// from one address, is cut off, and that a refused attempt never reaches
// the password check.
func TestSignInThrottle(t *testing.T) {
	t.Parallel()
	handler, err := New(stubStore{}, stubAccounts{}, Options{Location: time.UTC},
		slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	attempt := func(address, username, password string) int {
		form := url.Values{"username": {username}, "password": {password}}
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/signin", strings.NewReader(form.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		request.RemoteAddr = address
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder.Code
	}
	for i := range 10 {
		if code := attempt(fmt.Sprintf("192.0.2.%d:1234", i), "alice", "wrong"); code != http.StatusUnauthorized {
			t.Fatalf("attempt %d on alice = %d, want 401", i+1, code)
		}
	}
	// Even the right password waits once the account's burst is spent.
	if code := attempt("192.0.2.99:1234", "alice", goodPassword); code != http.StatusTooManyRequests {
		t.Fatalf("11th attempt on alice = %d, want 429", code)
	}
	for i := range 30 {
		if code := attempt("198.51.100.1:1234", fmt.Sprintf("user%d", i), "wrong"); code != http.StatusUnauthorized {
			t.Fatalf("attempt %d from one address = %d, want 401", i+1, code)
		}
	}
	if code := attempt("198.51.100.1:1234", "bob", "wrong"); code != http.StatusTooManyRequests {
		t.Fatalf("31st attempt from one address = %d, want 429", code)
	}
	// Names too long to be usernames share one account key, so each new
	// one counts against the others rather than adding a key of its own.
	for i := range 10 {
		name := strings.Repeat("x", 40) + strconv.Itoa(i)
		if code := attempt(fmt.Sprintf("203.0.113.%d:1234", i), name, "wrong"); code != http.StatusUnauthorized {
			t.Fatalf("attempt %d with a long name = %d, want 401", i+1, code)
		}
	}
	if code := attempt("203.0.113.99:1234", strings.Repeat("y", 1000), "wrong"); code != http.StatusTooManyRequests {
		t.Fatalf("11th attempt with a long name = %d, want 429", code)
	}
}

func TestAccountKey(t *testing.T) {
	t.Parallel()
	body := "username=alice&password=" + strings.Repeat("p", 1<<20)
	name := body[len("username="):len("username=alice")]
	got := accountKey(name)
	// A key that pointed into the body would keep all of it alive.
	shared := unsafe.StringData(got) == unsafe.StringData(name) //nolint:gosec // G103: compares two data pointers and reads nothing through them.
	if got != "alice" || shared {
		t.Errorf("accountKey(alice) = %q sharing the body's memory %v, want a copy", got, shared)
	}
	if got := accountKey(strings.Repeat("a", 33)); got != tooLong {
		t.Errorf("accountKey(33 bytes) = %q, want the shared key", got)
	}
	if got := accountKey(strings.Repeat("a", 32)); got != strings.Repeat("a", 32) {
		t.Errorf("accountKey(32 bytes) = %q, want the name", got)
	}
}

func TestLocalPath(t *testing.T) {
	t.Parallel()
	for next, want := range map[string]string{
		"":                         "/",
		"/":                        "/",
		"/vehicles/1?sort=date":    "/vehicles/1?sort=date",
		"vehicles/1":               "/",
		"//attacker.example/":      "/",
		"/\\attacker.example/":     "/",
		"https://attacker.example": "/",
		"/%0d%0aSet-Cookie:x":      "/%0d%0aSet-Cookie:x",
		"/\r\nSet-Cookie: x":       "/",
	} {
		if got := localPath(next); got != want {
			t.Errorf("localPath(%q) = %q, want %q", next, got, want)
		}
	}
}

func TestLimiter(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	l := newLimiter(3, time.Minute, func() time.Time { return now })
	tries := func(n int) []bool {
		var got []bool
		for range n {
			got = append(got, l.allow("alice"))
		}
		return got
	}
	if got := tries(4); !slices.Equal(got, []bool{true, true, true, false}) {
		t.Fatalf("a burst = %v, want three allowed", got)
	}
	if !l.allow("bob") {
		t.Fatal("another key was refused")
	}
	now = now.Add(time.Minute)
	if got := tries(2); !slices.Equal(got, []bool{true, false}) {
		t.Fatalf("a minute later = %v, want one allowed", got)
	}
	now = now.Add(3 * time.Minute)
	if got := tries(4); !slices.Equal(got, []bool{true, true, true, false}) {
		t.Fatalf("once refilled = %v, want the whole burst", got)
	}
	for i := range sweepAt {
		l.allow(fmt.Sprint(i))
	}
	now = now.Add(time.Hour)
	l.allow("carol")
	if len(l.next) != 1 {
		t.Fatalf("after a quiet hour the limiter holds %d keys, want only the newest", len(l.next))
	}
}
