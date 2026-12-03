package account_test

import (
	"crypto/rand"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/database/dbtest"
)

const (
	password      = "correct horse battery staple"
	otherPassword = "staple battery horse correct"
)

// setPassword gives username password through a new link, as an operator
// and then the user would.
func setPassword(t *testing.T, s *account.Service, username, password string) {
	t.Helper()
	link, err := s.CreatePasswordLink(t.Context(), username)
	if err != nil {
		t.Fatalf("CreatePasswordLink(%s) error = %v", username, err)
	}
	if got, err := s.SetPassword(t.Context(), link.Secret, password); err != nil || got != username {
		t.Fatalf("SetPassword() = %q, %v; want %q", got, err, username)
	}
}

func TestPasswordLinks(t *testing.T) {
	t.Parallel()
	s, c, pool := newService(t)
	ctx := t.Context()
	if _, err := s.AddUser(ctx, "alice", "Alice Example", false); err != nil {
		t.Fatalf("AddUser() error = %v", err)
	}
	if _, err := s.SignIn(ctx, "alice", password); !errors.Is(err, account.ErrSignInFailed) ||
		!strings.Contains(err.Error(), "no password") {
		t.Fatalf("SignIn() before a password is set error = %v, want no password", err)
	}

	first, err := s.CreatePasswordLink(ctx, "alice")
	if err != nil {
		t.Fatalf("CreatePasswordLink() error = %v", err)
	}
	if first.Username != "alice" || len(first.Secret) != 64 || !first.ExpiresAt.Equal(c.Now().Add(24*time.Hour)) {
		t.Fatalf("CreatePasswordLink() = %+v", first)
	}
	// A newer link replaces it, and only the newer one works.
	second, err := s.CreatePasswordLink(ctx, "alice")
	if err != nil {
		t.Fatalf("CreatePasswordLink() again error = %v", err)
	}
	if _, err := s.PasswordLink(ctx, first.Secret); !errors.Is(err, account.ErrInvalidLink) {
		t.Fatalf("PasswordLink(replaced) error = %v, want ErrInvalidLink", err)
	}
	if got, err := s.PasswordLink(ctx, second.Secret); err != nil || got != "alice" {
		t.Fatalf("PasswordLink() = %q, %v; want alice", got, err)
	}
	// A password that breaks the rules leaves the link usable.
	if _, err := s.SetPassword(ctx, second.Secret, "too short"); !errors.Is(err, account.ErrPasswordRules) {
		t.Fatalf("SetPassword(short) error = %v, want ErrPasswordRules", err)
	}
	session := signIn(t, s, "alice", "", false)
	if session != "" {
		t.Fatal("signed in before any password was set")
	}
	if got, err := s.SetPassword(ctx, second.Secret, password); err != nil || got != "alice" {
		t.Fatalf("SetPassword() = %q, %v; want alice", got, err)
	}
	if _, err := s.SetPassword(ctx, second.Secret, otherPassword); !errors.Is(err, account.ErrInvalidLink) {
		t.Fatalf("SetPassword() with a used link error = %v, want ErrInvalidLink", err)
	}
	session = signIn(t, s, "alice", password, true)

	// Setting a password again ends every session the user had.
	setPassword(t, s, "alice", otherPassword)
	if _, _, err := s.Session(ctx, session); !errors.Is(err, account.ErrInvalidSession) {
		t.Fatalf("Session() after a new password error = %v, want ErrInvalidSession", err)
	}
	signIn(t, s, "alice", password, false)
	signIn(t, s, "alice", otherPassword, true)

	expiring, err := s.CreatePasswordLink(ctx, "alice")
	if err != nil {
		t.Fatalf("CreatePasswordLink() error = %v", err)
	}
	c.Advance(account.PasswordLinkLifetime)
	if _, err := s.SetPassword(ctx, expiring.Secret, password); !errors.Is(err, account.ErrInvalidLink) ||
		!strings.Contains(err.Error(), "expired") {
		t.Fatalf("SetPassword() with an expired link error = %v, want expired", err)
	}
	for _, secret := range []string{"", "not hex", strings.Repeat("0", 64), strings.Repeat("A", 64)} {
		if _, err := s.PasswordLink(ctx, secret); !errors.Is(err, account.ErrInvalidLink) {
			t.Errorf("PasswordLink(%q) error = %v, want ErrInvalidLink", secret, err)
		}
	}
	if _, err := s.CreatePasswordLink(ctx, "nobody"); !errors.Is(err, account.ErrNotFound) {
		t.Errorf("CreatePasswordLink(nobody) error = %v, want ErrNotFound", err)
	}
	if n := count(t, pool, `SELECT count(*) FROM events WHERE action = 'password_link_created'`); n != 4 {
		t.Errorf("password_link_created events = %d, want 4", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM events WHERE action = 'password_set'
		AND data->>'username' = 'alice' AND NOT data::text LIKE '%argon2id%'`); n != 2 {
		t.Errorf("password_set events = %d, want 2 holding no hash", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM users WHERE password_hash LIKE '$argon2id$v=19$%'`); n != 1 {
		t.Errorf("users with an Argon2id hash = %d, want 1", n)
	}
}

// signIn signs username in with password and returns the session's
// secret, or "" when ok is false and sign-in must fail.
func signIn(t *testing.T, s *account.Service, username, password string, ok bool) string {
	t.Helper()
	started, err := s.SignIn(t.Context(), username, password)
	if !ok {
		if !errors.Is(err, account.ErrSignInFailed) {
			t.Fatalf("SignIn(%s) error = %v, want ErrSignInFailed", username, err)
		}
		return ""
	}
	if err != nil || started.Principal.Username != username || len(started.Secret) != 64 {
		t.Fatalf("SignIn(%s) = %+v, %v", username, started.Principal, err)
	}
	return started.Secret
}

func TestSessions(t *testing.T) {
	t.Parallel()
	s, c, pool := newService(t)
	ctx := t.Context()
	for _, name := range []string{"alice", "bob"} {
		if _, err := s.AddUser(ctx, name, "", false); err != nil {
			t.Fatalf("AddUser(%s) error = %v", name, err)
		}
		setPassword(t, s, name, password)
	}
	for _, test := range []struct{ username, password, reason string }{
		{"alice", otherPassword, "wrong password"},
		{"nobody", password, "unknown user"},
		// A password typed where the username belongs is never repeated.
		{password, password, "unknown user"},
		{"Alice", password, "unknown user"},
	} {
		_, err := s.SignIn(ctx, test.username, test.password)
		if !errors.Is(err, account.ErrSignInFailed) || !strings.Contains(err.Error(), test.reason) ||
			strings.Contains(err.Error(), "horse") {
			t.Errorf("SignIn(%q) error = %v, want %s without the password", test.username, err, test.reason)
		}
	}

	session := signIn(t, s, "alice", password, true)
	start := c.Now()
	p, expiresAt, err := s.Session(ctx, session)
	if err != nil || p.Username != "alice" || p.TokenPublicID != "" || !expiresAt.Equal(start.Add(account.SessionLifetime)) {
		t.Fatalf("Session() = %+v, %v, %v", p, expiresAt, err)
	}
	// Using a session moves its end, but at most once an hour.
	c.Advance(30 * time.Minute)
	if _, got, err := s.Session(ctx, session); err != nil || !got.Equal(expiresAt) {
		t.Fatalf("Session() after 30 minutes = %v, %v; want the end unchanged at %v", got, err, expiresAt)
	}
	c.Advance(31 * time.Minute)
	if _, got, err := s.Session(ctx, session); err != nil || !got.Equal(c.Now().Add(account.SessionLifetime)) {
		t.Fatalf("Session() after 61 minutes = %v, %v; want it moved", got, err)
	}
	c.Advance(account.SessionLifetime)
	if _, _, err := s.Session(ctx, session); !errors.Is(err, account.ErrInvalidSession) ||
		!strings.Contains(err.Error(), "expired") {
		t.Fatalf("Session() after a month unused error = %v, want expired", err)
	}

	// Signing out ends one session; disabling a user ends them all.
	first, second := signIn(t, s, "alice", password, true), signIn(t, s, "alice", password, true)
	if err := s.EndSession(ctx, first); err != nil {
		t.Fatalf("EndSession() error = %v", err)
	}
	if err := s.EndSession(ctx, first); err != nil {
		t.Fatalf("EndSession() again error = %v, want nil", err)
	}
	checkEnded(t, s, first, "ended")
	if _, _, err := s.Session(ctx, second); err != nil {
		t.Fatalf("Session(second) error = %v, want it still open", err)
	}
	ended, err := s.DisableUser(ctx, "alice")
	if err != nil || ended != (account.Ended{Sessions: 1}) {
		t.Fatalf("DisableUser() = %+v, %v; want one session ended", ended, err)
	}
	checkEnded(t, s, second, "ended")
	signIn(t, s, "alice", password, false)

	// revoke-all ends every session and unused link.
	bobs := signIn(t, s, "bob", password, true)
	link, err := s.CreatePasswordLink(ctx, "bob")
	if err != nil {
		t.Fatalf("CreatePasswordLink(bob) error = %v", err)
	}
	if all, err := s.RevokeAll(ctx); err != nil || all != (account.Ended{Sessions: 1}) {
		t.Fatalf("RevokeAll() = %+v, %v; want bob's session ended", all, err)
	}
	checkEnded(t, s, bobs, "ended")
	if _, err := s.PasswordLink(ctx, link.Secret); !errors.Is(err, account.ErrInvalidLink) {
		t.Fatalf("PasswordLink() after revoke-all error = %v, want ErrInvalidLink", err)
	}
	// Expired sessions are ended too, though no count includes them.
	if n := count(t, pool, `SELECT count(*) FROM sessions WHERE ended_at IS NULL`); n != 0 {
		t.Errorf("%d sessions left open after revoke-all, want none", n)
	}
	checkNoSecrets(t, pool)
}

// TestRenewalLosesToAnEnd ends a session after Session has checked it and
// before it renews it, and requires the renewal to fail rather than give
// the ended session another month.
func TestRenewalLosesToAnEnd(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := dbtest.NewPool(t)
	var (
		mu   sync.Mutex
		now  = time.Now().Truncate(time.Microsecond)
		then func()
	)
	// Session reads the clock once, between its check and its renewal.
	clock := func() time.Time {
		mu.Lock()
		hook := then
		then = nil
		mu.Unlock()
		if hook != nil {
			hook()
		}
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	s := account.New(pool, account.Options{Now: clock, CheapHashes: true})
	if _, err := s.AddUser(ctx, "alice", "", false); err != nil {
		t.Fatalf("AddUser() error = %v", err)
	}
	setPassword(t, s, "alice", password)
	session := signIn(t, s, "alice", password, true)
	mu.Lock()
	now = now.Add(2 * time.Hour)
	then = func() {
		if _, err := pool.Exec(ctx, `UPDATE sessions SET ended_at = now()`); err != nil {
			t.Errorf("end the session: %v", err)
		}
	}
	mu.Unlock()
	checkEnded(t, s, session, "ended during use")
	checkEnded(t, s, session, "ended")
}

// checkEnded requires Session to refuse secret for reason.
func checkEnded(t *testing.T, s *account.Service, secret, reason string) {
	t.Helper()
	if _, _, err := s.Session(t.Context(), secret); !errors.Is(err, account.ErrInvalidSession) ||
		!strings.Contains(err.Error(), reason) {
		t.Fatalf("Session() error = %v, want ErrInvalidSession for %s", err, reason)
	}
}

// checkNoSecrets requires the stored hashes to be 32 bytes, so no secret
// was stored in their place.
func checkNoSecrets(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	if n := count(t, pool, `SELECT count(*) FROM sessions WHERE length(secret_hash) <> 32`) +
		count(t, pool, `SELECT count(*) FROM password_links WHERE length(secret_hash) <> 32`); n != 0 {
		t.Errorf("%d stored secret hashes are not SHA-256 hashes", n)
	}
}

// armedReader reads from crypto/rand, but first runs the function it was
// armed with, once, so a test can change the database at the moment a
// Service draws a secret.
type armedReader struct {
	mu   sync.Mutex
	then func()
}

func (r *armedReader) arm(then func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.then = then
}

func (r *armedReader) Read(p []byte) (int, error) {
	r.mu.Lock()
	then := r.then
	r.then = nil
	r.mu.Unlock()
	if then != nil {
		then()
	}
	return rand.Read(p)
}

// TestSignInLosesToAPasswordChange sets a new password while a sign-in
// with the old one is between checking it and starting its session, and
// requires the sign-in to fail rather than leave a session the reset
// should have ended.
func TestSignInLosesToAPasswordChange(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := dbtest.NewPool(t)
	random := &armedReader{}
	s := account.New(pool, account.Options{Random: random, CheapHashes: true})
	if _, err := s.AddUser(ctx, "alice", "", false); err != nil {
		t.Fatalf("AddUser() error = %v", err)
	}
	setPassword(t, s, "alice", password)
	link, err := s.CreatePasswordLink(ctx, "alice")
	if err != nil {
		t.Fatalf("CreatePasswordLink() error = %v", err)
	}
	// SignIn draws its session's secret once the password checks out.
	random.arm(func() {
		if _, err := s.SetPassword(ctx, link.Secret, otherPassword); err != nil {
			t.Errorf("SetPassword() during sign-in error = %v", err)
		}
	})
	if _, err := s.SignIn(ctx, "alice", password); !errors.Is(err, account.ErrSignInFailed) ||
		!strings.Contains(err.Error(), "changed during sign-in") {
		t.Fatalf("SignIn() across a password change error = %v, want it refused", err)
	}
	if n := count(t, pool, `SELECT count(*) FROM sessions`); n != 0 {
		t.Fatalf("%d sessions after the refused sign-in, want none", n)
	}
	signIn(t, s, "alice", otherPassword, true)
}

func TestCheckPassword(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		password string
		ok       bool
	}{
		{strings.Repeat("a", 14), false},
		{strings.Repeat("a", 15), true},
		{strings.Repeat("é", 15), true},
		{strings.Repeat("a", 256), true},
		{strings.Repeat("a", 257), false},
		{strings.Repeat("a", 14) + "\xff", false},
	} {
		if err := account.CheckPassword(test.password); (err == nil) != test.ok {
			t.Errorf("CheckPassword(%d bytes) error = %v, want ok %v", len(test.password), err, test.ok)
		}
	}
}
