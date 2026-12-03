package account_test

import (
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
)

// clock is a settable time source for a [account.Service].
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// newService returns a Service on a fresh, migrated database, with a clock
// that starts at the database's current time. The clock starts on a whole
// microsecond, as PostgreSQL stores times, so a time read back from the
// database equals the one written, even where clocks tell nanoseconds.
func newService(t *testing.T) (*account.Service, *clock, *pgxpool.Pool) {
	t.Helper()
	pool := dbtest.NewPool(t)
	c := &clock{now: time.Now().Truncate(time.Microsecond)}
	return account.New(pool, account.Options{Now: c.Now, CheapHashes: true}), c, pool
}

func count(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	return n
}

func TestAddUser(t *testing.T) {
	t.Parallel()
	s, _, pool := newService(t)
	ctx := t.Context()
	user, err := s.AddUser(ctx, "alice", "  Alice Example ", true)
	if err != nil {
		t.Fatalf("AddUser() error = %v", err)
	}
	if user.ID == 0 || user.Username != "alice" || user.DisplayName != "Alice Example" || !user.Admin {
		t.Fatalf("AddUser() = %+v, want alice, trimmed display name, admin", user)
	}
	tests := []struct {
		name, username, display string
		wantErr                 error
		wantText                string
	}{
		{name: "taken", username: "alice", wantErr: account.ErrExists},
		{name: "uppercase", username: "Alice", wantText: "lowercase"},
		{name: "starts with a digit", username: "1alice", wantText: "starting with a letter"},
		{name: "too long", username: "a" + strings.Repeat("b", 32), wantText: "1 to 32"},
		{name: "empty", username: "", wantText: "1 to 32"},
		{name: "control character in display name", username: "bob", display: "Bob\x07", wantText: "unprintable"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := s.AddUser(ctx, test.username, test.display, false)
			if test.wantErr != nil && !errors.Is(err, test.wantErr) {
				t.Fatalf("AddUser() error = %v, want %v", err, test.wantErr)
			}
			if test.wantText != "" && (err == nil || !strings.Contains(err.Error(), test.wantText)) {
				t.Fatalf("AddUser() error = %v, want one mentioning %q", err, test.wantText)
			}
		})
	}
	if n := count(t, pool, `SELECT count(*) FROM events WHERE action = 'user_added'`); n != 1 {
		t.Errorf("user_added events = %d, want 1", n)
	}
}

func TestTokenLifecycle(t *testing.T) {
	t.Parallel()
	s, c, pool := newService(t)
	ctx := t.Context()
	if _, err := s.AddUser(ctx, "alice", "", false); err != nil {
		t.Fatalf("AddUser() error = %v", err)
	}
	issued, err := s.CreateToken(ctx, "alice", "laptop", 2*time.Hour)
	if err != nil {
		t.Fatalf("CreateToken() error = %v", err)
	}
	if !strings.HasPrefix(issued.Token, account.TokenPrefix+issued.PublicID+"_") || len(issued.Token) != 91 {
		t.Fatalf("token %q does not have the expected layout for public ID %s", issued.Token, issued.PublicID)
	}
	// Only the secret's SHA-256 is stored, and no event holds the secret.
	secret := issued.Token[strings.LastIndex(issued.Token, "_")+1:]
	if n := count(t, pool, `SELECT count(*) FROM auth_tokens
		WHERE public_id = $2 AND secret_hash = sha256(convert_to($1, 'UTF8'))`, secret, issued.PublicID); n != 1 {
		t.Fatalf("auth_tokens has %d rows whose secret_hash is the SHA-256 of the secret, want 1", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM events WHERE position($1 IN data::text) > 0`, secret); n != 0 {
		t.Fatalf("the secret appears in %d events", n)
	}

	principal, err := s.Authenticate(ctx, issued.Token)
	if err != nil {
		t.Fatalf("Authenticate() error = %v", err)
	}
	if principal.Username != "alice" || principal.TokenPublicID != issued.PublicID || principal.TokenName != "laptop" {
		t.Fatalf("Authenticate() = %+v, want alice's laptop token", principal)
	}
	lastUsed := func() string {
		var at *time.Time
		if err := pool.QueryRow(ctx, `SELECT last_used_at FROM auth_tokens WHERE public_id = $1`, issued.PublicID).Scan(&at); err != nil {
			t.Fatalf("read last_used_at: %v", err)
		}
		if at == nil {
			return ""
		}
		return at.UTC().Format(time.RFC3339Nano)
	}
	first := lastUsed()
	if first == "" {
		t.Fatal("last_used_at is still empty after a successful Authenticate")
	}
	c.Advance(30 * time.Second)
	if _, err := s.Authenticate(ctx, issued.Token); err != nil {
		t.Fatalf("Authenticate() 30s later error = %v", err)
	}
	if got := lastUsed(); got != first {
		t.Errorf("last_used_at moved from %s to %s within a minute", first, got)
	}
	c.Advance(time.Minute)
	if _, err := s.Authenticate(ctx, issued.Token); err != nil {
		t.Fatalf("Authenticate() 90s later error = %v", err)
	}
	if got := lastUsed(); got == first {
		t.Errorf("last_used_at stayed %s after more than a minute", first)
	}

	// Change the secret's last digit to get a well-formed token with the
	// wrong secret.
	last := "0"
	if strings.HasSuffix(issued.Token, "0") {
		last = "1"
	}
	wrongSecret := issued.Token[:len(issued.Token)-1] + last
	unknown := account.TokenPrefix + strings.Repeat("0", 16) + "_" + secret
	refusals := []struct{ name, token, reason string }{
		{name: "malformed", token: "Bearer " + issued.Token, reason: "malformed"},
		{name: "uppercase hex", token: strings.ToUpper(issued.Token), reason: "malformed"},
		{name: "empty", token: "", reason: "malformed"},
		{name: "wrong secret", token: wrongSecret, reason: "wrong secret"},
		{name: "unknown public ID", token: unknown, reason: "unknown token"},
	}
	for _, test := range refusals {
		t.Run(test.name, func(t *testing.T) {
			_, err := s.Authenticate(ctx, test.token)
			if !errors.Is(err, account.ErrInvalidToken) || !strings.Contains(err.Error(), test.reason) {
				t.Fatalf("Authenticate() error = %v, want ErrInvalidToken for %s", err, test.reason)
			}
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("Authenticate() error %q repeats the secret", err)
			}
		})
	}

	c.Advance(2 * time.Hour)
	if _, err := s.Authenticate(ctx, issued.Token); !errors.Is(err, account.ErrInvalidToken) || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("Authenticate() after expiry error = %v, want expired", err)
	}
}

func TestRevocation(t *testing.T) {
	t.Parallel()
	s, _, pool := newService(t)
	ctx := t.Context()
	for _, name := range []string{"alice", "bob"} {
		if _, err := s.AddUser(ctx, name, "", false); err != nil {
			t.Fatalf("AddUser(%s) error = %v", name, err)
		}
	}
	issue := func(user, name string) account.Issued {
		t.Helper()
		issued, err := s.CreateToken(ctx, user, name, account.DefaultTokenLifetime)
		if err != nil {
			t.Fatalf("CreateToken(%s, %s) error = %v", user, name, err)
		}
		return issued
	}
	aliceLaptop, aliceScript, bobLaptop := issue("alice", "laptop"), issue("alice", "script"), issue("bob", "laptop")

	if id, err := s.RevokeToken(ctx, aliceLaptop.PublicID); err != nil || id != aliceLaptop.PublicID {
		t.Fatalf("RevokeToken() = %q, %v; want %q", id, err, aliceLaptop.PublicID)
	}
	if _, err := s.RevokeToken(ctx, aliceLaptop.PublicID); err != nil {
		t.Fatalf("RevokeToken() again error = %v, want nil", err)
	}
	if _, err := s.Authenticate(ctx, aliceLaptop.Token); !errors.Is(err, account.ErrInvalidToken) || !strings.Contains(err.Error(), "revoked") {
		t.Fatalf("Authenticate(revoked) error = %v, want revoked", err)
	}
	for _, id := range []string{strings.Repeat("0", 16), "not-a-token-id", "shadetree_secret-looking-text"} {
		_, err := s.RevokeToken(ctx, id)
		if !errors.Is(err, account.ErrNotFound) {
			t.Errorf("RevokeToken(%q) error = %v, want ErrNotFound", id, err)
		}
		if id != strings.Repeat("0", 16) && strings.Contains(err.Error(), id) {
			t.Errorf("RevokeToken(%q) error %q repeats an argument that is not a token ID", id, err)
		}
	}
	// A whole token, such as a leaked one, revokes that token.
	if id, err := s.RevokeToken(ctx, aliceScript.Token); err != nil || id != aliceScript.PublicID {
		t.Fatalf("RevokeToken(whole token) = %q, %v; want %q", id, err, aliceScript.PublicID)
	}
	if _, err := s.Authenticate(ctx, aliceScript.Token); !errors.Is(err, account.ErrInvalidToken) {
		t.Fatalf("Authenticate after revoking by whole token error = %v, want ErrInvalidToken", err)
	}
	// A token pasted where a username belongs is never echoed back.
	if _, err := s.Tokens(ctx, bobLaptop.Token); err == nil || strings.Contains(err.Error(), bobLaptop.Token[len(bobLaptop.Token)-64:]) {
		t.Fatalf("Tokens(a token) error = %v, want one that does not repeat it", err)
	}

	ended, err := s.DisableUser(ctx, "alice")
	if err != nil || ended != (account.Ended{}) {
		t.Fatalf("DisableUser(alice) = %+v, %v; want nothing ended, since both her tokens are revoked", ended, err)
	}
	if again, err := s.DisableUser(ctx, "alice"); err != nil || again != (account.Ended{}) {
		t.Fatalf("DisableUser(alice) again = %+v, %v; want nothing ended, nil", again, err)
	}
	if _, err := s.CreateToken(ctx, "alice", "new", account.DefaultTokenLifetime); !errors.Is(err, account.ErrUserDisabled) {
		t.Fatalf("CreateToken(disabled user) error = %v, want ErrUserDisabled", err)
	}
	if _, err := s.DisableUser(ctx, "nobody"); !errors.Is(err, account.ErrNotFound) {
		t.Fatalf("DisableUser(nobody) error = %v, want ErrNotFound", err)
	}

	all, err := s.RevokeAll(ctx)
	if err != nil || all != (account.Ended{Tokens: 1}) {
		t.Fatalf("RevokeAll() = %+v, %v; want bob's one token", all, err)
	}
	if _, err := s.Authenticate(ctx, bobLaptop.Token); !errors.Is(err, account.ErrInvalidToken) {
		t.Fatalf("Authenticate after revoke-all error = %v, want ErrInvalidToken", err)
	}
	if n := count(t, pool, `SELECT count(*) FROM events WHERE action = 'token_revoked'`); n != 3 {
		t.Errorf("token_revoked events = %d, want 3, one per revoked token", n)
	}
	tokens, err := s.Tokens(ctx, "")
	if err != nil || len(tokens) != 3 {
		t.Fatalf("Tokens() = %d tokens, %v; want 3", len(tokens), err)
	}
	for _, token := range tokens {
		if token.RevokedAt == nil {
			t.Errorf("token %s is not revoked after revoke-all", token.PublicID)
		}
	}
	if _, err := s.Tokens(ctx, "nobody"); !errors.Is(err, account.ErrNotFound) {
		t.Errorf("Tokens(nobody) error = %v, want ErrNotFound", err)
	}
}

func TestCreateTokenRefuses(t *testing.T) {
	t.Parallel()
	s, _, _ := newService(t)
	ctx := t.Context()
	if _, err := s.AddUser(ctx, "alice", "", false); err != nil {
		t.Fatalf("AddUser() error = %v", err)
	}
	tests := []struct {
		name, user, token string
		lifetime          time.Duration
		wantErr           error
		wantText          string
	}{
		{name: "unknown user", user: "nobody", token: "laptop", lifetime: time.Hour, wantErr: account.ErrNotFound},
		{name: "no name", user: "alice", token: "  ", lifetime: time.Hour, wantText: "required"},
		{name: "too short", user: "alice", token: "laptop", lifetime: time.Minute, wantText: "outside"},
		{name: "too long", user: "alice", token: "laptop", lifetime: account.MaxTokenLifetime + time.Hour, wantText: "outside"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := s.CreateToken(ctx, test.user, test.token, test.lifetime)
			if test.wantErr != nil && !errors.Is(err, test.wantErr) {
				t.Fatalf("CreateToken() error = %v, want %v", err, test.wantErr)
			}
			if test.wantText != "" && (err == nil || !strings.Contains(err.Error(), test.wantText)) {
				t.Fatalf("CreateToken() error = %v, want one mentioning %q", err, test.wantText)
			}
		})
	}
}

// TestAuthenticateDisabledUser checks that a disabled user's token is
// refused even when the token itself was never revoked, as when a user is
// disabled outside DisableUser.
func TestAuthenticateDisabledUser(t *testing.T) {
	t.Parallel()
	s, _, pool := newService(t)
	ctx := t.Context()
	if _, err := s.AddUser(ctx, "carol", "", false); err != nil {
		t.Fatalf("AddUser() error = %v", err)
	}
	issued, err := s.CreateToken(ctx, "carol", "laptop", account.DefaultTokenLifetime)
	if err != nil {
		t.Fatalf("CreateToken() error = %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET disabled_at = now() WHERE username = 'carol'`); err != nil {
		t.Fatalf("disable carol: %v", err)
	}
	if _, err := s.Authenticate(ctx, issued.Token); !errors.Is(err, account.ErrInvalidToken) || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("Authenticate(disabled user's token) error = %v, want ErrInvalidToken for a disabled user", err)
	}
}

// TestRedactsConnectionFailures checks that when the pool must open a
// connection and the server refuses it, as after a restart, no method's
// error repeats the connection's user, database, or host.
func TestRedactsConnectionFailures(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	raw := dbtest.NewDatabase(t)
	pool := dbtest.OpenPool(t, raw)
	if err := database.Migrate(ctx, pool, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	s := account.New(pool, account.Options{})
	if _, err := s.AddUser(ctx, "alice", "", true); err != nil {
		t.Fatalf("AddUser() error = %v", err)
	}
	issued, err := s.CreateToken(ctx, "alice", "laptop", account.DefaultTokenLifetime)
	if err != nil {
		t.Fatalf("CreateToken() error = %v", err)
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatal("test database URL is not a URL")
	}
	// From here the server refuses new connections to the database and the
	// pool holds none, so every call must connect and fails. PostgreSQL takes
	// that change only from a session in another database, so a second
	// scratch database issues it. Both are dropped at the end all the same.
	var name string
	if err := pool.QueryRow(ctx, `SELECT current_database()`).Scan(&name); err != nil {
		t.Fatalf("read the database name: %v", err)
	}
	other := dbtest.OpenPool(t, dbtest.NewDatabase(t))
	if _, err := other.Exec(ctx, "ALTER DATABASE "+pgx.Identifier{name}.Sanitize()+" ALLOW_CONNECTIONS false"); err != nil {
		t.Fatalf("refuse new connections: %v", err)
	}
	pool.Reset()

	tests := []struct {
		name string
		call func() error
	}{
		{name: "AddUser", call: func() error { _, err := s.AddUser(ctx, "bob", "", false); return err }},
		{name: "DisableUser", call: func() error { _, err := s.DisableUser(ctx, "alice"); return err }},
		{name: "CreateToken", call: func() error {
			_, err := s.CreateToken(ctx, "alice", "phone", account.DefaultTokenLifetime)
			return err
		}},
		{name: "RevokeToken", call: func() error { _, err := s.RevokeToken(ctx, issued.PublicID); return err }},
		{name: "RevokeAll", call: func() error { _, err := s.RevokeAll(ctx); return err }},
		{name: "Users", call: func() error { _, err := s.Users(ctx); return err }},
		{name: "Tokens", call: func() error { _, err := s.Tokens(ctx, ""); return err }},
		{name: "Authenticate", call: func() error { _, err := s.Authenticate(ctx, issued.Token); return err }},
		{name: "SignIn", call: func() error { _, err := s.SignIn(ctx, "alice", "correct horse battery staple"); return err }},
		{name: "Session", call: func() error { _, _, err := s.Session(ctx, strings.Repeat("a", 64)); return err }},
		{name: "EndSession", call: func() error { return s.EndSession(ctx, strings.Repeat("a", 64)) }},
		{name: "CreatePasswordLink", call: func() error { _, err := s.CreatePasswordLink(ctx, "alice"); return err }},
		{name: "PasswordLink", call: func() error { _, err := s.PasswordLink(ctx, strings.Repeat("a", 64)); return err }},
		{name: "SetPassword", call: func() error {
			_, err := s.SetPassword(ctx, strings.Repeat("a", 64), "correct horse battery staple")
			return err
		}},
	}
	for _, test := range tests {
		err := test.call()
		var connectErr *pgconn.ConnectError
		if !errors.As(err, &connectErr) {
			t.Errorf("%s() error = %v, want a connection failure", test.name, err)
			continue
		}
		for _, leaked := range []string{"user=", name, parsed.Hostname()} {
			if strings.Contains(err.Error(), leaked) {
				t.Errorf("%s() error %q repeats %q", test.name, err, leaked)
			}
		}
	}
}
