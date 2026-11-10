package database_test

import (
	"errors"
	"testing"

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
