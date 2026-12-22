package store

import (
	"log/slog"
	"slices"
	"testing"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
)

// Startup needs sufficient access. On a fresh archive also verify that the
// migrations never grant a writer access to extra columns.
func TestWriteGrants(t *testing.T) {
	t.Parallel()
	a := dbtest.NewArchive(t)
	db := dbtest.OpenPool(t, a.AppURL)
	ctx := t.Context()
	if err := database.Migrate(ctx, db, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	if err := CheckAccess(ctx, db); err != nil {
		t.Fatal(err)
	}
	for _, g := range archiveGrants() {
		var insert, update []string
		err := db.QueryRow(ctx, `SELECT
            array_agg(attname::text ORDER BY attname) FILTER (WHERE has_column_privilege(attrelid,attnum,'INSERT')),
            array_agg(attname::text ORDER BY attname) FILTER (WHERE has_column_privilege(attrelid,attnum,'UPDATE'))
            FROM pg_catalog.pg_attribute WHERE attrelid=$1::regclass AND attnum>0 AND NOT attisdropped`, g.table).Scan(&insert, &update)
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(g.insert)
		slices.Sort(g.update)
		if !slices.Equal(insert, g.insert) || !slices.Equal(update, g.update) {
			t.Errorf("%s grants differ from bindings: insert %v, update %v", g.table, insert, update)
		}
	}
}
