package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/auth"
	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/passkey"
	"github.com/nugget/shadetree/internal/preview"
	"github.com/nugget/shadetree/internal/store"
)

const (
	enroll       = "/auth/enroll/"
	loginPath    = "/auth/login/"
	keysPath     = "/me/passkeys"
	sessionsPath = "/me/sessions"
)

type browser struct {
	h                          http.Handler
	cookie, challenge, session string
	persistent                 bool
}

func webFixture(t *testing.T) (*browser, *pgxpool.Pool, string) {
	t.Helper()
	return browserFixture(t, testOrigin, nil)
}

func browserFixture(t *testing.T, origin string, previews *preview.Client) (*browser, *pgxpool.Pool, string) {
	t.Helper()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	db := dbtest.OpenPool(t, a.AppURL)
	owner := dbtest.OpenPool(t, a.OwnerURL)
	logger := slog.New(slog.DiscardHandler)
	if err := database.Migrate(ctx, db, logger); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddUser(ctx, db, "reader", store.Viewer); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddUser(ctx, db, "other", store.Admin); err != nil {
		t.Fatal(err)
	}
	site, err := passkey.New(origin)
	if err != nil {
		t.Fatal(err)
	}
	link, err := store.Provision(ctx, db, site, "reader", false)
	if err != nil {
		t.Fatal(err)
	}
	admin := dbtest.OpenPool(t, a.AdminURL)
	if _, err := admin.Exec(ctx, "REVOKE "+a.Owner+" FROM "+a.Login); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckAccess(ctx, db); err != nil {
		t.Fatal(err)
	}
	return &browser{h: NewWithPreviews(db, logger, site, previews)}, owner, strings.TrimPrefix(link.URL, origin+"/api/v1/auth/#")
}

func (b *browser) request(t *testing.T, method, path string, body any) *http.Request {
	t.Helper()
	var data []byte
	if body != nil {
		var err error
		data, err = json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
	}
	r := httptest.NewRequestWithContext(t.Context(), method, testOrigin+"/api/v1"+path, bytes.NewReader(data))
	r.Header.Set("Origin", testOrigin)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if b.cookie != "" {
		r.AddCookie(&http.Cookie{Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, Name: auth.SessionCookie, Value: b.cookie})
		if !strings.HasPrefix(path, loginPath) && path != enroll+"finish" {
			r.Header.Set(auth.SessionHeader, b.session)
		}
	}
	if b.challenge != "" {
		r.AddCookie(&http.Cookie{Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, Name: challengeCookie, Value: b.challenge})
	}
	return r
}

func (b *browser) send(t *testing.T, r *http.Request, want int) []byte {
	t.Helper()
	rec := httptest.NewRecorder()
	b.h.ServeHTTP(rec, r)
	if rec.Code != want {
		t.Fatalf("%s %s returned %d, want %d", r.Method, r.URL.Path, rec.Code, want)
	}
	if rec.Code == http.StatusUnauthorized {
		challenge := `Bearer realm="shadetree"`
		if _, ok := (server{}).webRoutes()[r.Pattern]; ok {
			challenge = `ShadetreeBrowser realm="shadetree"`
		}
		if got := rec.Header().Get("WWW-Authenticate"); got != challenge {
			t.Fatalf("%s returned challenge %q, want %q", r.Pattern, got, challenge)
		}
	}
	if rec.Code == http.StatusNoContent && rec.Header().Get("Set-Cookie") != "" {
		t.Fatalf("%s could overwrite another tab's cookie", r.Pattern)
	}
	res := rec.Result()
	if err := res.Body.Close(); err != nil {
		t.Fatal(err)
	}
	for _, c := range res.Cookies() {
		if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Domain != "" {
			t.Fatal("insecure cookie")
		}
		switch c.Name {
		case auth.SessionCookie:
			b.cookie = c.Value
			b.persistent = !c.Expires.IsZero()
		case challengeCookie:
			b.challenge = c.Value
		default:
			t.Fatal("unexpected cookie")
		}
	}
	if b.cookie != "" && strings.Contains(rec.Body.String(), b.cookie) {
		t.Fatal("leaked secret")
	}
	return rec.Body.Bytes()
}

func (b *browser) call(t *testing.T, status int, method, path string, body any) []byte {
	t.Helper()
	return b.send(t, b.request(t, method, path, body), status)
}

func (b *browser) begin(t *testing.T, path, link string) optionsJSON {
	t.Helper()
	r := b.request(t, "POST", path+"begin", nil)
	if link != "" {
		r.Header.Set("X-Shadetree-Provision", link)
	}
	var o optionsJSON
	if err := json.Unmarshal(b.send(t, r, 200), &o); err != nil || o.PublicKey.Challenge == "" || b.challenge == "" {
		t.Fatalf("missing options or challenge: %v", err)
	}
	return o
}

func (b *browser) finish(t *testing.T, path string, opts optionsJSON, k *testKeyPair, want int) {
	t.Helper()
	payload := map[string]any{"credential": k.response(t, opts, path == enroll), "device": map[string]any{"name": "Test device", "personal": path == loginPath}}
	if path == enroll {
		payload["name"] = "Test key"
	}
	raw := b.call(t, want, "POST", path+"finish", payload)
	if want != 200 {
		return
	}
	var receipt sessionReceipt
	if err := json.Unmarshal(raw, &receipt); err != nil || !receipt.ID.Valid || b.cookie == "" {
		t.Fatalf("missing login: %v", err)
	}
	b.session = receipt.ID.String()
}

func (b *browser) register(t *testing.T, link string) *testKeyPair {
	t.Helper()
	k := generatePasskey(t)
	b.finish(t, enroll, b.begin(t, enroll, link), k, 200)
	return k
}

func (b *browser) login(t *testing.T, k *testKeyPair) {
	t.Helper()
	b.finish(t, loginPath, b.begin(t, loginPath, ""), k, 200)
}

func TestWebPasskeys(t *testing.T) {
	t.Parallel()
	b, owner, link := webFixture(t)
	first := b.register(t, link)
	if b.persistent {
		t.Fatal("shared browser received a persistent cookie")
	}
	raw := b.call(t, 200, "GET", "/me", nil)
	if !bytes.Contains(raw, []byte(`"role":"viewer"`)) {
		t.Fatal("expected viewer")
	}
	r := b.request(t, "GET", "/auth/session", nil)
	r.Header.Set(auth.SessionHeader, "current")
	r.Header.Del("Origin")
	if !bytes.Contains(b.send(t, r, 200), []byte(b.session)) {
		t.Fatal("session discovery failed")
	}
	b.call(t, 403, "POST", "/vehicles", nil)
	b.call(t, 200, "GET", "/vehicles", nil)
	second := &browser{h: b.h}
	second.login(t, first)
	if !second.persistent {
		t.Fatal("personal browser received a temporary cookie")
	}
	previous := *second
	second.login(t, first)
	previous.call(t, 401, "GET", "/me", nil)
	var sessions sessionList
	if err := json.Unmarshal(b.call(t, 200, "GET", sessionsPath, nil), &sessions); err != nil || len(sessions.Sessions) != 2 {
		t.Fatalf("expected two devices: %v", err)
	}
	for _, session := range sessions.Sessions {
		duration := 12 * time.Hour
		if session.Personal {
			duration = 90 * 24 * time.Hour
		}
		if session.Expires.Sub(session.Added) != duration || session.Current != (session.ID.String() == b.session) {
			t.Fatal("unexpected browser lifetime or identity")
		}
	}
	var keys passkeyList
	if err := json.Unmarshal(b.call(t, 200, "GET", keysPath, nil), &keys); err != nil || len(keys.Passkeys) != 1 || keys.Passkeys[0].LastUsed == nil {
		t.Fatal("expected one key with login")
	}
	for _, session := range sessions.Sessions {
		if session.PasskeyID == nil || *session.PasskeyID != keys.Passkeys[0].ID {
			t.Fatal("browser session lost its signing passkey")
		}
	}
	path := keysPath + "/" + keys.Passkeys[0].ID.String()
	b.call(t, 204, "PATCH", path, accessLabel{"Backup"})
	b.call(t, 409, "DELETE", path, nil)
	old := b.session
	other := b.register(t, "")
	if b.session != old {
		t.Fatal("additional registration replaced the session")
	}
	third := &browser{h: b.h}
	third.login(t, other)
	third.call(t, 204, "DELETE", path, nil)
	b.call(t, 401, "GET", "/me", nil)
	second.call(t, 401, "GET", "/me", nil)
	third.call(t, 200, "GET", "/me", nil)
	b.finish(t, loginPath, b.begin(t, loginPath, ""), first, 401)
	b.login(t, other)
	third.call(t, 204, "DELETE", sessionsPath+"/"+b.session, nil)
	b.call(t, 401, "GET", "/me", nil)
	b.login(t, other)
	third.call(t, 204, "DELETE", sessionsPath+"/others", nil)
	b.call(t, 401, "GET", "/me", nil)
	if _, err := owner.Exec(t.Context(), `UPDATE users SET role='member' WHERE username='reader'`); err != nil {
		t.Fatal(err)
	}
	third.call(t, 400, "POST", "/vehicles", nil)
	third.call(t, 204, "POST", "/auth/logout", nil)
	third.call(t, 401, "GET", "/me", nil)
}

func TestRenameSession(t *testing.T) {
	t.Parallel()
	b, _, link := webFixture(t)
	key := b.register(t, link)
	other := &browser{h: b.h}
	other.login(t, key)
	path := sessionsPath + "/" + b.session
	label := accessLabel{"Lift 2"}
	b.call(t, 400, "PATCH", sessionsPath+"/invalid", label)
	for _, name := range []string{"", " Lift", "Lift\n2", strings.Repeat("x", 101)} {
		b.call(t, 400, "PATCH", path, accessLabel{name})
	}
	other.call(t, 404, "PATCH", path, label)
	b.call(t, 204, "PATCH", path, label)
	var list sessionList
	if err := json.Unmarshal(other.call(t, 200, "GET", sessionsPath, nil), &list); err != nil || len(list.Sessions) != 2 {
		t.Fatalf("expected both sessions after rename: %v", err)
	}
	for _, session := range list.Sessions {
		want := "Test device"
		if session.ID.String() == b.session {
			want = label.Name
		}
		if session.Name != want || session.Personal != session.Current {
			t.Fatal("rename changed the wrong browser or session type")
		}
	}
	other.call(t, 204, "DELETE", path, nil)
	b.call(t, 401, "PATCH", path, label)
}

func TestBrowserRevocation(t *testing.T) {
	t.Parallel()
	b, _, link := webFixture(t)
	b.register(t, link)
	var keys passkeyList
	if err := json.Unmarshal(b.call(t, 200, "GET", keysPath, nil), &keys); err != nil || len(keys.Passkeys) != 1 {
		t.Fatalf("expected one signing key: %v", err)
	}
	backup := b.register(t, "")
	check := func(method, path string) {
		t.Helper()
		previous := b.cookie
		b.call(t, 204, method, path, nil)
		b.call(t, 401, "GET", "/me", nil)
		b.login(t, backup)
		if b.cookie == previous {
			t.Fatalf("sign-in after %s did not replace the revoked cookie", path)
		}
		b.call(t, 200, "GET", "/me", nil)
	}
	check("DELETE", keysPath+"/"+keys.Passkeys[0].ID.String())
	check("POST", "/auth/logout")
	check("DELETE", sessionsPath+"/"+b.session)
}

func TestSessionWithoutPasskeyID(t *testing.T) {
	t.Parallel()
	raw, err := json.Marshal(store.Session{})
	if err != nil || bytes.Contains(raw, []byte("passkey_id")) {
		t.Fatalf("absent credential should be omitted from the session representation: %v", err)
	}
}

func TestEnrollmentVerification(t *testing.T) {
	t.Parallel()
	b, _, link := webFixture(t)
	for _, tc := range []struct {
		name   string
		change func(*testKeyPair)
	}{
		{"origin", func(k *testKeyPair) { k.origin = "https://other.example" }},
		{"RP", func(k *testKeyPair) { k.host = "other.example" }},
		{"verification", func(k *testKeyPair) { k.flags = 1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			k := generatePasskey(t)
			tc.change(k)
			opts := b.begin(t, enroll, link)
			b.finish(t, enroll, opts, k, 401)
			b.finish(t, enroll, opts, generatePasskey(t), 401)
		})
	}
	// A failed attempt consumes its challenge but leaves the invitation usable.
	b.register(t, link)
}

func TestWebVerification(t *testing.T) {
	t.Parallel()
	b, _, link := webFixture(t)
	key := b.register(t, link)
	other := &browser{h: b.h}
	r := other.request(t, "POST", enroll+"begin", nil)
	r.Header.Set("X-Shadetree-Provision", link)
	other.send(t, r, 401)
	for _, tc := range []struct {
		name   string
		change func(*testKeyPair)
	}{
		{"origin", func(k *testKeyPair) { k.origin = "https://other.example" }},
		{"RP", func(k *testKeyPair) { k.host = "other.example" }},
		{"verification", func(k *testKeyPair) { k.flags = 1 }},
		{"owner", func(k *testKeyPair) { k.handle = base64.RawURLEncoding.EncodeToString(make([]byte, 32)) }},
		{"signature", func(k *testKeyPair) { k.private = generatePasskey(t).private }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wrong := *key
			tc.change(&wrong)
			other.finish(t, loginPath, other.begin(t, loginPath, ""), &wrong, 401)
		})
	}
	opts := other.begin(t, loginPath, "")
	stale := *other
	other.finish(t, loginPath, opts, key, 200)
	stale.finish(t, loginPath, opts, key, 401)
	opts = other.begin(t, loginPath, "")
	b.finish(t, loginPath, opts, key, 401)
	other.call(t, 401, "POST", enroll+"finish", nil)
	key.count = 4
	b.login(t, key)
	other.finish(t, loginPath, other.begin(t, loginPath, ""), key, 401)
}

func TestChallengeExpiry(t *testing.T) {
	t.Parallel()
	a := newWebAuth(nil)
	now := time.Now()
	a.now = func() time.Time { return now }
	r := httptest.NewRequestWithContext(t.Context(), "POST", testOrigin, nil)
	secret := a.start(r, attempt{})
	r.AddCookie(&http.Cookie{Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, Name: challengeCookie, Value: secret})
	now = now.Add(passkey.Lifetime)
	if _, ok := a.take(r, false); ok {
		t.Fatal("expired challenge accepted")
	}
}

func TestEnrollmentChallengeReserve(t *testing.T) {
	t.Parallel()
	a := newWebAuth(nil)
	now := time.Now()
	a.now = func() time.Time { return now }
	r := httptest.NewRequestWithContext(t.Context(), "POST", testOrigin, nil)
	for range maxLoginChallenges {
		if a.start(r, attempt{}) == "" {
			t.Fatal("login limit reached early")
		}
	}
	if a.start(r, attempt{}) != "" {
		t.Fatal("anonymous login used an enrollment slot")
	}
	enrollment := attempt{enrollment: &store.Enrollment{}}
	var secret string
	for range maxChallenges - maxLoginChallenges {
		secret = a.start(r, enrollment)
		if secret == "" {
			t.Fatal("login surge blocked authorized enrollment")
		}
	}
	if a.start(r, enrollment) != "" || len(a.pending) != maxChallenges {
		t.Fatal("total challenge limit exceeded")
	}
	r.AddCookie(&http.Cookie{Name: challengeCookie, Value: secret, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	if a.start(r, attempt{}) != "" {
		t.Fatal("converted a reserved enrollment slot to an anonymous login")
	}
	if _, ok := a.take(r, true); !ok {
		t.Fatal("rejected login displaced an authorized enrollment")
	}
	now = now.Add(passkey.Lifetime)
	if a.start(r, attempt{}) == "" || len(a.pending) != 1 {
		t.Fatal("expired challenges still occupy capacity")
	}
}
