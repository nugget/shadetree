package database_test

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
)

func TestOpenReadOnlyRejectsWrites(t *testing.T) {
	t.Parallel()
	url := dbtest.NewDatabase(t)
	writable := dbtest.OpenPool(t, url)
	if _, err := writable.Exec(t.Context(), "CREATE TABLE t (id integer)"); err != nil {
		t.Fatalf("create table: %v", err)
	}
	readOnly, err := database.OpenReadOnly(t.Context(), dbtest.WithSetting(t, url, "pool_max_conns", "1"))
	if err != nil {
		t.Fatalf("OpenReadOnly() error = %v", err)
	}
	t.Cleanup(readOnly.Close)
	_, err = readOnly.Exec(t.Context(), "INSERT INTO t VALUES (1)")
	var pgErr *pgconn.PgError
	// 25006 is read_only_sql_transaction.
	if !errors.As(err, &pgErr) || pgErr.Code != "25006" {
		t.Fatalf("insert through read-only pool: error = %v, want read_only_sql_transaction", err)
	}
}

// TestOpenScansTimestampsInUTC checks that an instant comes back in UTC
// whatever the server's or the host's zone, so timestamps
// don't vary with where Shadetree runs.
func TestOpenScansTimestampsInUTC(t *testing.T) {
	t.Parallel()
	pool := dbtest.OpenPool(t, dbtest.NewDatabase(t))
	var at time.Time
	if err := pool.QueryRow(t.Context(), `SELECT '2024-02-13 10:00:00-06'::timestamptz`).Scan(&at); err != nil {
		t.Fatalf("scan: %v", err)
	}
	if want := time.Date(2024, 2, 13, 16, 0, 0, 0, time.UTC); at.Location() != time.UTC || !at.Equal(want) {
		t.Fatalf("scanned %v in %v, want %v in UTC", at, at.Location(), want)
	}
}

func TestIdentity(t *testing.T) {
	t.Parallel()
	url := dbtest.NewDatabase(t)
	identify := func(url string) string {
		t.Helper()
		id, err := database.Identity(t.Context(), dbtest.OpenPool(t, url))
		if err != nil {
			t.Fatalf("Identity() error = %v", err)
		}
		return id
	}
	first, again, other := identify(url), identify(url), identify(dbtest.NewDatabase(t))
	if first != again {
		t.Fatalf("two pools to one database: identities %q and %q differ", first, again)
	}
	if first == other {
		t.Fatalf("two databases share identity %q", first)
	}
}

// TestIdentityAsOrdinaryRole checks that a role with no privileges beyond
// PostgreSQL's defaults can run Identity, as the owner of a Shadetree or
// restored LubeLogger database usually is.
func TestIdentityAsOrdinaryRole(t *testing.T) {
	t.Parallel()
	pool := dbtest.OpenPool(t, dbtest.NewDatabase(t))
	want, err := database.Identity(t.Context(), pool)
	if err != nil {
		t.Fatalf("Identity() as the test administrator: %v", err)
	}
	// Roles belong to the whole server, so the name is random.
	role := pgx.Identifier{"shadetree_test_" + strings.ToLower(rand.Text())}.Sanitize()
	if _, err := pool.Exec(t.Context(), "CREATE ROLE "+role+" NOLOGIN NOSUPERUSER NOINHERIT"); err != nil {
		t.Fatalf("create role: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := pool.Exec(ctx, "DROP ROLE "+role); err != nil {
			t.Errorf("drop role: %v", err)
		}
	})
	var got string
	err = pgx.BeginFunc(t.Context(), pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(t.Context(), "SET LOCAL ROLE "+role); err != nil {
			return err
		}
		got, err = database.Identity(t.Context(), tx)
		return err
	})
	if err != nil {
		t.Fatalf("Identity() as an ordinary role: %v", err)
	}
	if got != want {
		t.Fatalf("Identity() as an ordinary role = %q, want %q", got, want)
	}
}
