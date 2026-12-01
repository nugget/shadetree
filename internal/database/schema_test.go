package database_test

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/fuel"
)

// SQLSTATE codes for the violations the schema itself raises.
const (
	notNullViolation    = "23502"
	foreignKeyViolation = "23503"
	uniqueViolation     = "23505"
)

// parents holds one row of each table that other rows refer to.
type parents struct {
	user, vehicle, jobType, vehicleJob, workRecord int64
}

// seedParents inserts a user, a vehicle, a job type paired with the vehicle,
// and a work record that covers the pairing.
func seedParents(t *testing.T, pool *pgxpool.Pool) parents {
	t.Helper()
	var p parents
	err := pool.QueryRow(t.Context(), `WITH
			u AS (INSERT INTO users (username) VALUES ('tester') RETURNING id),
			v AS (INSERT INTO vehicles (name, distance_unit, volume_unit) VALUES ('Test car', 'mi', 'us_gal') RETURNING id),
			j AS (INSERT INTO job_types (name) VALUES ('Oil change') RETURNING id),
			vj AS (INSERT INTO vehicle_jobs (vehicle_id, job_type_id) SELECT v.id, j.id FROM v, j RETURNING id),
			w AS (INSERT INTO work_records (vehicle_id) SELECT id FROM v RETURNING id),
			wj AS (INSERT INTO work_record_jobs (work_record_id, vehicle_job_id) SELECT w.id, vj.id FROM w, vj)
		SELECT u.id, v.id, j.id, vj.id, w.id FROM u, v, j, vj, w`).Scan(
		&p.user, &p.vehicle, &p.jobType, &p.vehicleJob, &p.workRecord)
	if err != nil {
		t.Fatalf("insert parent rows: %v", err)
	}
	return p
}

// TestSchemaRejects checks the rules the schema enforces itself: the columns
// every row needs, references to parent rows, and the unique keys that
// imports, tokens, and job pairings rely on. Go validates everything else.
func TestSchemaRejects(t *testing.T) {
	t.Parallel()
	pool := dbtest.NewPool(t)
	p := seedParents(t, pool)

	tests := []struct {
		name string
		sql  string
		args []any
		code string
		// want is the violated constraint or, for a missing value, the column.
		want string
	}{
		{
			name: "vehicle without a name",
			sql:  `INSERT INTO vehicles (distance_unit, volume_unit) VALUES ('mi', 'us_gal')`,
			code: notNullViolation, want: "name",
		},
		{
			name: "vehicle without a distance unit",
			sql:  `INSERT INTO vehicles (name, volume_unit) VALUES ('x', 'us_gal')`,
			code: notNullViolation, want: "distance_unit",
		},
		{
			name: "vehicles sharing an import source",
			sql: `INSERT INTO vehicles (name, distance_unit, volume_unit, import_source)
				VALUES ('x', 'mi', 'us_gal', 'test:1'), ('y', 'mi', 'us_gal', 'test:1')`,
			code: uniqueViolation, want: "vehicles_import_source_key",
		},
		{
			name: "author who is not a user",
			sql:  `INSERT INTO vehicles (name, distance_unit, volume_unit, created_by) VALUES ('x', 'mi', 'us_gal', -1)`,
			code: foreignKeyViolation, want: "vehicles_created_by_fkey",
		},
		{
			name: "fill for an unknown vehicle",
			sql:  `INSERT INTO fuel_logs (vehicle_id, filled_at, odometer, volume) VALUES (-1, now(), 1, 1)`,
			code: foreignKeyViolation, want: "fuel_logs_vehicle_id_fkey",
		},
		{
			name: "fill without an odometer",
			sql:  `INSERT INTO fuel_logs (vehicle_id, filled_at, volume) VALUES ($1, now(), 1)`,
			args: []any{p.vehicle},
			code: notNullViolation, want: "odometer",
		},
		{
			name: "fills sharing an import source",
			sql: `INSERT INTO fuel_logs (vehicle_id, filled_at, odometer, volume, import_source)
				VALUES ($1, now(), 1, 1, 'test:1'), ($1, now(), 2, 1, 'test:1')`,
			args: []any{p.vehicle},
			code: uniqueViolation, want: "fuel_logs_import_source_key",
		},
		{
			name: "registration for an unknown vehicle",
			sql:  `INSERT INTO registrations (vehicle_id, jurisdiction, issued_on) VALUES (-1, 'US-TX', '2026-01-01')`,
			code: foreignKeyViolation, want: "registrations_vehicle_id_fkey",
		},
		{
			name: "registration without a jurisdiction",
			sql:  `INSERT INTO registrations (vehicle_id, issued_on) VALUES ($1, '2026-01-01')`,
			args: []any{p.vehicle},
			code: notNullViolation, want: "jurisdiction",
		},
		{
			name: "registration without an issue date",
			sql:  `INSERT INTO registrations (vehicle_id, jurisdiction) VALUES ($1, 'US-TX')`,
			args: []any{p.vehicle},
			code: notNullViolation, want: "issued_on",
		},
		{
			name: "users sharing a username",
			sql:  `INSERT INTO users (username) VALUES ('tester')`,
			code: uniqueViolation, want: "users_username_key",
		},
		{
			name: "token without an expiry",
			sql:  `INSERT INTO auth_tokens (user_id, public_id, secret_hash, name) VALUES ($1, 'tok1', '\x00', 'laptop')`,
			args: []any{p.user},
			code: notNullViolation, want: "expires_at",
		},
		{
			name: "tokens sharing a public ID",
			sql: `INSERT INTO auth_tokens (user_id, public_id, secret_hash, name, expires_at)
				VALUES ($1, 'tok1', '\x00', 'laptop', now()), ($1, 'tok1', '\x01', 'script', now())`,
			args: []any{p.user},
			code: uniqueViolation, want: "auth_tokens_public_id_key",
		},
		{
			name: "job paired twice with a vehicle",
			sql:  `INSERT INTO vehicle_jobs (vehicle_id, job_type_id) VALUES ($1, $2)`,
			args: []any{p.vehicle, p.jobType},
			code: uniqueViolation, want: "vehicle_jobs_vehicle_id_job_type_id_key",
		},
		{
			name: "vehicle job for an unknown job type",
			sql:  `INSERT INTO vehicle_jobs (vehicle_id, job_type_id) VALUES ($1, -1)`,
			args: []any{p.vehicle},
			code: foreignKeyViolation, want: "vehicle_jobs_job_type_id_fkey",
		},
		{
			name: "work record for an unknown vehicle",
			sql:  `INSERT INTO work_records (vehicle_id) VALUES (-1)`,
			code: foreignKeyViolation, want: "work_records_vehicle_id_fkey",
		},
		{
			name: "job listed twice on a work record",
			sql:  `INSERT INTO work_record_jobs (work_record_id, vehicle_job_id) VALUES ($1, $2)`,
			args: []any{p.workRecord, p.vehicleJob},
			code: uniqueViolation, want: "work_record_jobs_pkey",
		},
		{
			name: "work record job for an unknown vehicle job",
			sql:  `INSERT INTO work_record_jobs (work_record_id, vehicle_job_id) VALUES ($1, -1)`,
			args: []any{p.workRecord},
			code: foreignKeyViolation, want: "work_record_jobs_vehicle_job_id_fkey",
		},
		{
			name: "work record line without a unit",
			sql:  `INSERT INTO work_record_lines (work_record_id, unit) VALUES ($1, NULL)`,
			args: []any{p.workRecord},
			code: notNullViolation, want: "unit",
		},
		{
			name: "attachment without an owner",
			sql:  `INSERT INTO attachments (owner_id, url) VALUES (1, 'https://example.com/manual.pdf')`,
			code: notNullViolation, want: "owner_type",
		},
		{
			name: "event without an action",
			sql:  `INSERT INTO events (entity_type, entity_id) VALUES ('vehicle_jobs', 1)`,
			code: notNullViolation, want: "action",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			_, err := pool.Exec(t.Context(), test.sql, test.args...)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) {
				t.Fatalf("Exec() error = %v, want SQLSTATE %s on %s", err, test.code, test.want)
			}
			got := pgErr.ConstraintName
			if pgErr.Code == notNullViolation {
				// PostgreSQL reports a missing value by its column.
				got = pgErr.ColumnName
			}
			if pgErr.Code != test.code || got != test.want {
				t.Fatalf("Exec() error = %v (SQLSTATE %s on %q), want SQLSTATE %s on %q",
					err, pgErr.Code, got, test.code, test.want)
			}
		})
	}
}

// TestWorkRecordDeleteCascades checks that hard-deleting a work record, as a
// re-run import replaces its rows, also deletes its lines and job links but
// keeps the vehicle job they pointed at.
func TestWorkRecordDeleteCascades(t *testing.T) {
	t.Parallel()
	pool := dbtest.NewPool(t)
	ctx := t.Context()
	p := seedParents(t, pool)
	if _, err := pool.Exec(ctx, `INSERT INTO work_record_lines (work_record_id, description, part_number, quantity, unit)
		VALUES ($1, 'Oil filter', 'TEST-OF-1', 1, 'each')`, p.workRecord); err != nil {
		t.Fatalf("insert work record line: %v", err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM work_records WHERE id = $1`, p.workRecord); err != nil {
		t.Fatalf("delete work record: %v", err)
	}
	var lines, jobs, vehicleJobs int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM work_record_lines),
			(SELECT count(*) FROM work_record_jobs), (SELECT count(*) FROM vehicle_jobs)`).Scan(
		&lines, &jobs, &vehicleJobs); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if lines != 0 || jobs != 0 || vehicleJobs != 1 {
		t.Fatalf("after delete: %d lines, %d job links, %d vehicle jobs; want 0, 0, 1", lines, jobs, vehicleJobs)
	}
}

// TestFuelLogScales pins the decimal places of fuel_logs' numeric columns.
// Readers scale them to integers by a power of ten fixed in Go and a ::bigint
// cast, which would round away any extra places without an error.
func TestFuelLogScales(t *testing.T) {
	t.Parallel()
	pool := dbtest.NewPool(t)
	tests := []struct {
		column string
		want   int
	}{
		{column: "volume", want: fuel.VolumeScale},
		// store reads unit prices with its own scale of 4.
		{column: "unit_price", want: 4},
	}
	for _, test := range tests {
		var scale int
		if err := pool.QueryRow(t.Context(), `SELECT numeric_scale FROM information_schema.columns
			WHERE table_schema = current_schema() AND table_name = 'fuel_logs' AND column_name = $1`,
			test.column).Scan(&scale); err != nil {
			t.Fatalf("read fuel_logs.%s scale: %v", test.column, err)
		}
		if scale != test.want {
			t.Errorf("fuel_logs.%s numeric_scale = %d, want %d", test.column, scale, test.want)
		}
	}
}
