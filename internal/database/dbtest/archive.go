package dbtest

import (
	"crypto/rand"
	"net/url"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/nugget/shadetree/internal/database"
)

// Archive holds the private connection settings for a disposable database.
// AppURL uses a real restricted login. OwnerURL assumes the non-login owner
// for fixture setup. AdminURL retains the test administrator for role changes.
// Never log the URLs. Login and Owner are unquoted role names.
type Archive struct {
	AppURL, OwnerURL, AdminURL string
	Login, Owner               string
}

// NewArchive provisions an empty database with the default role membership
// for automatic upgrades. Cleanup drops the database before its two roles.
func NewArchive(t testing.TB) Archive {
	t.Helper()
	return newArchive(t, testCleanup(t))
}

func newArchive(t testing.TB, cleanup func(func() error)) Archive {
	t.Helper()
	_, config := admin(t)
	id := randomSuffix(t)
	a := Archive{Login: "app_" + id, Owner: "owner_" + id}
	login := pgx.Identifier{a.Login}.Sanitize()
	owner := pgx.Identifier{a.Owner}.Sanitize()
	password := rand.Text()
	conn := connect(t.Context(), t, config)
	defer closeConn(t, conn)
	// CREATE ROLE cannot bind a password. The generated test value uses
	// only the base32 alphabet. Create both roles in one transaction.
	if _, err := conn.Exec(t.Context(), "CREATE ROLE "+owner+" NOLOGIN; CREATE ROLE "+login+
		" LOGIN PASSWORD '"+password+"'; GRANT "+owner+" TO CURRENT_USER; GRANT "+owner+
		" TO "+login+" WITH INHERIT FALSE, SET TRUE"); err != nil {
		t.Fatalf("create test roles: %v", database.Redact(err))
	}
	cleanup(func() error {
		return drop(config, "DROP ROLE "+login+", "+owner)
	})
	a.AdminURL = newDatabase(t, "", cleanup)
	u := archiveURL(t, a.AdminURL)
	if _, err := conn.Exec(t.Context(), "ALTER DATABASE "+pgx.Identifier{u.Path[1:]}.Sanitize()+" OWNER TO "+owner); err != nil {
		t.Fatalf("assign test database: %v", database.Redact(err))
	}
	a.OwnerURL = WithSetting(t, a.AdminURL, "role", a.Owner)
	u.User = url.UserPassword(a.Login, password)
	q := u.Query()
	q.Del("user")
	q.Del("password")
	q.Del("role")
	u.RawQuery = q.Encode()
	a.AppURL = u.String()
	return a
}
