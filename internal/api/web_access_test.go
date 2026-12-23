package api

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/nugget/shadetree/internal/auth"
	"github.com/nugget/shadetree/internal/passkey"
	"github.com/nugget/shadetree/internal/store"
)

func TestSessionBoundary(t *testing.T) {
	t.Parallel()
	b, owner, link := webFixture(t)
	b.register(t, link)
	_, token, err := store.IssueToken(t.Context(), owner, "reader", "robot", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		status int
		change func(*http.Request)
	}{
		{"ambient cookie", 401, func(r *http.Request) { r.Header.Del(auth.SessionHeader) }},
		{"stale tab", 401, func(r *http.Request) { r.Header.Set(auth.SessionHeader, carID) }},
		{"ambiguous cookie", 401, func(r *http.Request) { r.Header.Add("Cookie", auth.SessionCookie+"=another") }},
		{"duplicate session", 401, func(r *http.Request) { r.Header.Add(auth.SessionHeader, b.session) }},
		{"wrong host", 403, func(r *http.Request) { r.Host = "other.example" }},
		{"no origin", 403, func(r *http.Request) { r.Header.Del("Origin") }},
		{"null origin", 403, func(r *http.Request) { r.Header.Set("Origin", "null") }},
		{"ambiguous origin", 403, func(r *http.Request) { r.Header.Add("Origin", testOrigin) }},
		{"same site", 403, func(r *http.Request) { r.Header.Set("Origin", "https://shop."+testHost) }},
		{"cross site", 403, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }},
		{"mixed", 401, func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := b.request(t, "POST", "/auth/logout", nil)
			tc.change(r)
			b.send(t, r, tc.status)
		})
	}
	// A bearer token is never a browser session, even on an admin account.
	for pattern := range (server{}).webRoutes() {
		method, path, _ := strings.Cut(pattern, " /api/v1")
		r := b.request(t, method, strings.ReplaceAll(path, "{id}", carID), nil)
		r.Header.Del(auth.SessionHeader)
		r.Header.Set("Authorization", "Bearer "+token)
		b.send(t, r, 401)
	}
	r := b.request(t, "GET", "/me", nil)
	r.Header.Del(auth.SessionHeader)
	r.Header.Set("Authorization", "Bearer "+token)
	b.send(t, r, 200)
	// A role change and disablement apply to the next ordinary request.
	if _, err := owner.Exec(t.Context(), `UPDATE users SET disabled=now() WHERE username='reader'`); err != nil {
		t.Fatal(err)
	}
	b.call(t, 401, "GET", "/me", nil)
}

func TestWebRecovery(t *testing.T) {
	t.Parallel()
	b, owner, link := webFixture(t)
	ctx := t.Context()
	site, err := passkey.New(testOrigin)
	if err != nil {
		t.Fatal(err)
	}
	key := b.register(t, link)
	_, token, err := store.IssueToken(ctx, owner, "reader", "robot", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Provision(ctx, owner, site, "reader", false); err == nil {
		t.Fatal("invite accepted for an enrolled account")
	}
	newLink := func() string {
		recovery, err := store.Provision(ctx, owner, site, "reader", true)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimPrefix(recovery.URL, testOrigin+"/api/v1/auth/#")
	}
	other := &browser{h: b.h}
	old := other.begin(t, enroll, newLink())
	replacement := newLink()
	other.finish(t, enroll, old, generatePasskey(t), 401)
	// A duplicate credential fails after revocation has been attempted.
	// The original key and link must both survive the rollback.
	other.finish(t, enroll, other.begin(t, enroll, replacement), key, 401)
	b.call(t, 200, "GET", "/me", nil)
	b.login(t, key)
	pending := b.begin(t, enroll, "")
	fresh := other.register(t, replacement)
	b.finish(t, enroll, pending, generatePasskey(t), 401)
	b.call(t, 401, "GET", "/me", nil)
	b.finish(t, loginPath, b.begin(t, loginPath, ""), key, 401)
	other.login(t, fresh)
	r := b.request(t, "GET", "/me", nil)
	r.Header.Del(auth.SessionHeader)
	r.Header.Set("Authorization", "Bearer "+token)
	b.send(t, r, 200)
}

func TestWebAccessScope(t *testing.T) {
	t.Parallel()
	b, owner, link := webFixture(t)
	ctx := t.Context()
	site, err := passkey.New(testOrigin)
	if err != nil {
		t.Fatal(err)
	}
	key := b.register(t, link)
	otherLink, err := store.Provision(ctx, owner, site, "other", false)
	if err != nil {
		t.Fatal(err)
	}
	other := &browser{h: b.h}
	other.register(t, strings.TrimPrefix(otherLink.URL, testOrigin+"/api/v1/auth/#"))
	var id string
	if err := owner.QueryRow(ctx, `SELECT id::text FROM passkeys WHERE user_id=(SELECT id FROM users WHERE username='reader')`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	other.call(t, 404, "DELETE", sessionsPath+"/"+b.session, nil)
	other.call(t, 404, "PATCH", sessionsPath+"/"+b.session, accessLabel{"Not mine"})
	other.call(t, 404, "DELETE", keysPath+"/"+id, nil)
	other.call(t, 404, "PATCH", keysPath+"/"+id, accessLabel{"Not mine"})
	b.call(t, 200, "GET", "/me", nil)
	for _, change := range []string{
		`UPDATE sessions SET last_active_at=now()-interval '16 minutes' WHERE id=$1`,
		`UPDATE sessions SET last_active_at=now()-interval '31 days' WHERE id=$1`,
		`UPDATE sessions SET added=now()-interval '100 days',expires=now()-interval '1 day' WHERE id=$1`,
	} {
		if _, err := owner.Exec(ctx, change, b.session); err != nil {
			t.Fatal(err)
		}
		b.call(t, 401, "GET", "/me", nil)
		b.login(t, key)
	}
}

func TestPasskeyVerificationIsLocalToSession(t *testing.T) {
	t.Parallel()
	b, owner, link := webFixture(t)
	key := b.register(t, link)
	var id string
	if err := owner.QueryRow(t.Context(), `SELECT passkey_id::text FROM sessions WHERE id=$1`, b.session).Scan(&id); err != nil {
		t.Fatal(err)
	}
	other := &browser{h: b.h}
	for _, change := range []string{
		`UPDATE sessions SET passkey_verified_at=now()-interval '6 minutes' WHERE id=$1`,
		`UPDATE sessions SET passkey_verified_at=NULL WHERE id=$1`,
	} {
		pending := b.begin(t, enroll, "")
		if _, err := owner.Exec(t.Context(), change, b.session); err != nil {
			t.Fatal(err)
		}
		// A new sign-in with the same synced key must not renew this browser's proof.
		other.login(t, key)
		b.call(t, 200, "GET", "/me", nil)
		b.finish(t, enroll, pending, generatePasskey(t), 401)
		b.call(t, 401, "POST", enroll+"begin", nil)
		b.call(t, 401, "DELETE", keysPath+"/"+id, nil)
		b.login(t, key)
	}
	b.register(t, "")
}

func TestLinkRace(t *testing.T) {
	t.Parallel()
	b, _, link := webFixture(t)
	var wg sync.WaitGroup
	results := make(chan int, 2)
	var requests []*http.Request
	for range 2 {
		client := browser{h: b.h}
		opts := client.begin(t, enroll, link)
		key := generatePasskey(t)
		r := client.request(t, "POST", enroll+"finish", map[string]any{
			"credential": key.response(t, opts, true), "name": "Test", "device": store.Device{Name: "Browser"},
		})
		requests = append(requests, r)
	}
	for _, r := range requests {
		wg.Go(func() {
			rec := httptest.NewRecorder()
			b.h.ServeHTTP(rec, r)
			results <- rec.Code
		})
	}
	wg.Wait()
	a, c := <-results, <-results
	if min(a, c) != 200 || max(a, c) != 401 {
		t.Fatalf("expected one successful registration, got %d and %d", a, c)
	}
}

func TestWebOptIn(t *testing.T) {
	t.Parallel()
	logger := slog.New(slog.DiscardHandler)
	b, _, _ := webFixture(t)
	for _, path := range []string{"/auth/", "/auth/auth.js"} {
		r := httptest.NewRequestWithContext(t.Context(), "GET", testOrigin+"/api/v1"+path, nil)
		rec := httptest.NewRecorder()
		New(nil, logger).ServeHTTP(rec, r)
		if rec.Code != 404 {
			t.Fatal("unexpected sign-in page")
		}
		rec = httptest.NewRecorder()
		b.h.ServeHTTP(rec, r)
		if rec.Code != 200 || rec.Header().Get("Referrer-Policy") != "no-referrer" || bytes.Contains(rec.Body.Bytes(), []byte("https://")) {
			t.Fatal("landing page must be local")
		}
	}
}
