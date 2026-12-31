package database_test

import (
	"embed"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
)

//go:embed testdata/*.sql
var scenarios embed.FS

func scenario(t *testing.T, name string) string {
	t.Helper()
	b, err := scenarios.ReadFile("testdata/" + name + ".sql")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(strings.TrimSpace(string(b)), ";")
}

func TestArchiveRequiresFreshDatabase(t *testing.T) {
	for _, test := range []struct {
		name, preparation, reason, originalTable string
	}{
		{"legacy history", "CREATE TABLE schema_migrations (version integer PRIMARY KEY, name text NOT NULL); INSERT INTO schema_migrations VALUES(1, '0001_initial.sql')", "0001_initial.sql", "schema_migrations"},
		{"unversioned tables", "CREATE TABLE existing_data (id integer)", "fresh public schema", "existing_data"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			pool := dbtest.OpenPool(t, dbtest.NewDatabase(t))
			if _, err := pool.Exec(ctx, test.preparation); err != nil {
				t.Fatal(err)
			}
			err := database.Migrate(ctx, pool, discardLogger())
			if err == nil || !strings.Contains(err.Error(), test.reason) {
				t.Fatalf("expected refusal for %s, got %v", test.reason, err)
			}
			var names []string
			err = pool.QueryRow(ctx, "SELECT array_agg(tablename::text) FROM pg_tables WHERE schemaname='public'").Scan(&names)
			if err != nil || len(names) != 1 || names[0] != test.originalTable {
				t.Fatalf("unexpected tables after refusal %v, %v", names, err)
			}
		})
	}
}

func TestArchiveDefaults(t *testing.T) {
	t.Parallel()
	pool := dbtest.NewPool(t)
	if err := database.Migrate(t.Context(), pool, discardLogger()); err != nil {
		t.Fatal(err)
	}
	var ok bool
	err := pool.QueryRow(t.Context(), `SELECT
		(SELECT count(*) = 1 FROM site_settings) AND
		(SELECT array_agg(name ORDER BY name) = ARRAY['Tire Mounting', 'Tire Rotation', 'Wheel Change']
			AND count(*) FILTER (WHERE indicator='tires' AND indicator_png IS NULL) = 3 FROM services) AND
		NOT EXISTS (SELECT FROM users) AND NOT EXISTS (SELECT FROM vehicles) AND
		NOT EXISTS (SELECT FROM media) AND NOT EXISTS (SELECT FROM api_tokens)`).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("unexpected installation defaults, %v", err)
	}
}

// Roll back even successful fixtures, including any cluster-wide test roles.
// Run the assertions in PostgreSQL so a NULL condition also fails the test.
func TestArchiveScenarios(t *testing.T) {
	for _, name := range []string{"attribution", "reporting", "deadline", "guide", "logbook"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			pool := dbtest.NewPool(t)
			if _, err := pool.Exec(t.Context(), "BEGIN; SET LOCAL plpgsql.check_asserts = on;\n"+scenario(t, name)+";\nROLLBACK;"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestArchiveFieldConventions(t *testing.T) {
	t.Parallel()
	pool := dbtest.NewPool(t)
	for _, test := range []struct {
		name, unexpected string
	}{
		{"type-audit", `review IS NOT NULL AND NOT (family = 'Measured quantity'
			AND review = 'Variable scale by design. Preserve exact input in API')`},
		{"field-audit", `naming_note IS NOT NULL AND (relation_name, column_name) NOT IN
			(('registration_renewals', 'renew_by'), ('squawks', 'scheduled_for'))`},
	} {
		t.Run(test.name, func(t *testing.T) {
			query := "SELECT count(*), array_agg(relation_name || '.' || column_name) FILTER (WHERE " +
				test.unexpected + ") FROM (" + scenario(t, test.name) + ") AS fields"
			var n int
			var issues []string
			if err := pool.QueryRow(t.Context(), query).Scan(&n, &issues); err != nil {
				t.Fatal(err)
			}
			if n == 0 || len(issues) != 0 {
				t.Fatalf("audited %d columns, unexpected findings %v", n, issues)
			}
		})
	}
}
