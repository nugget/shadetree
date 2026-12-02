package database_test

import (
	"maps"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
)

// TestMigration0004KeepsData applies 0004 to a database at 0003 that already
// holds records, a token, an attachment, and an event, and checks that every
// table keeps its rows unchanged beside the new documents table, which
// starts empty.
func TestMigration0004KeepsData(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := dbtest.OpenPool(t, dbtest.NewDatabase(t))
	migrations, err := database.LoadMigrations(database.EmbeddedMigrations)
	if err != nil || len(migrations) < 4 {
		t.Fatalf("load embedded migrations: %d, %v", len(migrations), err)
	}
	if err := database.RunMigrations(ctx, pool, migrations[:3], discardLogger()); err != nil {
		t.Fatalf("migrate to 3: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO users (id, username) OVERRIDING SYSTEM VALUE VALUES (1, 'tester');
		INSERT INTO auth_tokens (user_id, public_id, secret_hash, name, expires_at)
			VALUES (1, 'tok1', sha256('secret'), 'laptop', '2027-01-01T00:00:00Z');
		INSERT INTO vehicles (id, name, distance_unit, volume_unit, created_by) OVERRIDING SYSTEM VALUE
			VALUES (1, 'Example', 'mi', 'us_gal', 1);
		INSERT INTO work_records (id, vehicle_id, invoice_number) OVERRIDING SYSTEM VALUE VALUES (1, 1, 'EX-1');
		INSERT INTO work_record_lines (work_record_id, description, unit) VALUES (1, 'Oil filter', 'each');
		INSERT INTO attachments (owner_type, owner_id, file_sha256, content_type, byte_size)
			VALUES ('work_records', 1, encode(sha256('scan'), 'hex'), 'application/pdf', 4);
		INSERT INTO events (user_id, entity_type, entity_id, action, data)
			VALUES (1, 'vehicles', 1, 'vehicle_created', '{"after": {"id": 1}}')`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	before := tableContents(t, pool)
	if err := database.RunMigrations(ctx, pool, migrations[:4], discardLogger()); err != nil {
		t.Fatalf("migrate to 4: %v", err)
	}
	after := tableContents(t, pool)
	if after["documents"] != "[]" {
		t.Errorf("documents after 0004 = %q, want an empty table", after["documents"])
	}
	delete(after, "documents")
	if !maps.Equal(after, before) {
		t.Errorf("rows changed across 0004:\nbefore %v\nafter  %v", before, after)
	}
}

// TestMigration0005KeepsAttachments applies 0005 to a database at 0004 that
// holds an attachment as 0001 shaped it, its digest in hex text, and checks
// that the row keeps its file, now as bytes, and every other table its
// rows.
func TestMigration0005KeepsAttachments(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := dbtest.OpenPool(t, dbtest.NewDatabase(t))
	migrations, err := database.LoadMigrations(database.EmbeddedMigrations)
	if err != nil || len(migrations) < 5 {
		t.Fatalf("load embedded migrations: %d, %v", len(migrations), err)
	}
	if err := database.RunMigrations(ctx, pool, migrations[:4], discardLogger()); err != nil {
		t.Fatalf("migrate to 4: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO users (id, username) OVERRIDING SYSTEM VALUE VALUES (1, 'tester');
		INSERT INTO vehicles (id, name, distance_unit, volume_unit) OVERRIDING SYSTEM VALUE
			VALUES (1, 'Example', 'mi', 'us_gal');
		INSERT INTO attachments (owner_type, owner_id, file_sha256, content_type, byte_size, title, created_by)
			VALUES ('vehicles', 1, encode(sha256('scan'), 'hex'), 'application/pdf', 4, 'Title', 1)`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	before := tableContents(t, pool)
	if err := database.RunMigrations(ctx, pool, migrations[:5], discardLogger()); err != nil {
		t.Fatalf("migrate to 5: %v", err)
	}
	after := tableContents(t, pool)
	var kept bool
	if err := pool.QueryRow(ctx, `SELECT file_sha256 = sha256('scan') AND owner_type = 'vehicles' AND owner_id = 1
			AND content_type = 'application/pdf' AND byte_size = 4 AND title = 'Title' AND notes = ''
			AND paperless_id IS NULL AND created_by = 1 AND updated_by IS NULL
		FROM attachments`).Scan(&kept); err != nil || !kept {
		t.Errorf("attachment after 0005 kept its values: %t, %v; want true", kept, err)
	}
	delete(before, "attachments")
	delete(after, "attachments")
	if !maps.Equal(after, before) {
		t.Errorf("rows changed across 0005:\nbefore %v\nafter  %v", before, after)
	}
}

// TestMigration0006StartsPeriods applies 0006 to a database at 0005 that
// holds a registration, and checks that its period starts on its issue
// date, that a registration can now leave the issue date out, and that
// every other table keeps its rows.
func TestMigration0006StartsPeriods(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := dbtest.OpenPool(t, dbtest.NewDatabase(t))
	migrations, err := database.LoadMigrations(database.EmbeddedMigrations)
	if err != nil || len(migrations) < 6 {
		t.Fatalf("load embedded migrations: %d, %v", len(migrations), err)
	}
	if err := database.RunMigrations(ctx, pool, migrations[:5], discardLogger()); err != nil {
		t.Fatalf("migrate to 5: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO vehicles (id, name, distance_unit, volume_unit) OVERRIDING SYSTEM VALUE
			VALUES (1, 'Example', 'mi', 'us_gal');
		INSERT INTO registrations (vehicle_id, jurisdiction, issued_on, expires_on)
			VALUES (1, 'US-TX', '2024-01-30', '2025-01-31')`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	before := tableContents(t, pool)
	if err := database.RunMigrations(ctx, pool, migrations[:6], discardLogger()); err != nil {
		t.Fatalf("migrate to 6: %v", err)
	}
	after := tableContents(t, pool)
	var started bool
	if err := pool.QueryRow(ctx, `SELECT starts_on = '2024-01-30' AND issued_on = '2024-01-30'
		AND expires_on = '2025-01-31' FROM registrations`).Scan(&started); err != nil || !started {
		t.Errorf("registration after 0006 starts on its issue date: %t, %v; want true", started, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO registrations (vehicle_id, jurisdiction, starts_on)
		VALUES (1, 'US-TX', '2025-02-01')`); err != nil {
		t.Errorf("insert a registration without an issue date: %v", err)
	}
	delete(before, "registrations")
	delete(after, "registrations")
	if !maps.Equal(after, before) {
		t.Errorf("rows changed across 0006:\nbefore %v\nafter  %v", before, after)
	}
}

// tableContents returns each table's rows as JSON text, in an order that
// depends only on the rows, keyed by table. It leaves out the history that
// every migration adds to.
func tableContents(t *testing.T, pool *pgxpool.Pool) map[string]string {
	t.Helper()
	rows, err := pool.Query(t.Context(), `SELECT c.relname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = current_schema() AND c.relkind IN ('r', 'p') AND c.relname <> 'schema_migrations'`)
	if err != nil {
		t.Fatalf("list tables: %v", err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("list tables: %v", err)
	}
	contents := make(map[string]string, len(tables))
	for _, table := range tables {
		var text string
		if err := pool.QueryRow(t.Context(), `SELECT coalesce(jsonb_agg(to_jsonb(t) ORDER BY to_jsonb(t)::text), '[]')::text
			FROM `+pgx.Identifier{table}.Sanitize()+` t`).Scan(&text); err != nil {
			t.Fatalf("read %s: %v", table, err)
		}
		contents[table] = text
	}
	return contents
}
