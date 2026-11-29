package database_test

import (
	"errors"
	"testing"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
)

// TestRequireCurrent checks each schema state against the embedded
// migrations, and that the check changes nothing.
func TestRequireCurrent(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		prepare string // SQL run on a migrated database first; empty for none
		fresh   bool   // use a database that was never migrated
		want    error
	}{
		{name: "never migrated", fresh: true, want: database.ErrSchemaBehind},
		{name: "current"},
		{name: "a migration pending", prepare: `DELETE FROM schema_migrations WHERE version = (SELECT max(version) FROM schema_migrations)`,
			want: database.ErrSchemaBehind},
		{name: "migrated by a newer binary", prepare: `INSERT INTO schema_migrations (version, name)
			SELECT max(version) + 1, 'future.sql' FROM schema_migrations`, want: database.ErrSchemaTooNew},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			var err error
			if test.fresh {
				pool := dbtest.OpenPool(t, dbtest.NewDatabase(t))
				err = database.RequireCurrent(ctx, pool)
				var exists bool
				if qerr := pool.QueryRow(ctx, `SELECT to_regclass('schema_migrations') IS NOT NULL`).Scan(&exists); qerr != nil || exists {
					t.Fatalf("schema_migrations exists = %v (%v) after the check, want it left uncreated", exists, qerr)
				}
			} else {
				pool := dbtest.NewPool(t)
				if test.prepare != "" {
					if _, perr := pool.Exec(ctx, test.prepare); perr != nil {
						t.Fatalf("prepare: %v", perr)
					}
				}
				err = database.RequireCurrent(ctx, pool)
			}
			if test.want == nil && err != nil {
				t.Fatalf("RequireCurrent() error = %v, want nil", err)
			}
			if test.want != nil && !errors.Is(err, test.want) {
				t.Fatalf("RequireCurrent() error = %v, want %v", err, test.want)
			}
		})
	}
}
