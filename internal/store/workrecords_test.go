package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/civil"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/workrecord"
)

// seedWorkRecordFixtures adds two vehicles, a deleted one, and a user, all
// synthetic, and returns the user's ID.
func seedWorkRecordFixtures(t *testing.T, pool *pgxpool.Pool) int64 {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO vehicles (id, name, distance_unit, volume_unit, deleted_at) OVERRIDING SYSTEM VALUE VALUES
			(1, 'Example Roadster', 'mi', 'us_gal', NULL),
			(2, 'Example Hauler', 'km', 'l', NULL),
			(3, 'Sold car', 'mi', 'us_gal', now());
		-- The explicit IDs leave the identity behind them; new vehicles follow.
		SELECT setval(pg_get_serial_sequence('vehicles', 'id'), 3)`); err != nil {
		t.Fatalf("seed vehicles: %v", err)
	}
	var user int64
	if err := pool.QueryRow(t.Context(), `INSERT INTO users (username) VALUES ('alice') RETURNING id`).Scan(&user); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	return user
}

func ptr[T any](v T) *T { return &v }

// event is one row of the events table as the tests read it.
type event struct {
	UserID *int64
	Action string
	Data   map[string]json.RawMessage
}

// events returns the events about row id of table entity, oldest first.
func events(t *testing.T, pool *pgxpool.Pool, entity string, id int64) []event {
	t.Helper()
	rows, err := pool.Query(t.Context(), `SELECT user_id, action, data FROM events
		WHERE entity_type = $1 AND entity_id = $2 ORDER BY id`, entity, id)
	if err != nil {
		t.Fatalf("read events: %v", err)
	}
	defer rows.Close()
	var list []event
	for rows.Next() {
		var e event
		if err := rows.Scan(&e.UserID, &e.Action, &e.Data); err != nil {
			t.Fatalf("scan event: %v", err)
		}
		list = append(list, e)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read events: %v", err)
	}
	return list
}

// sameJSON reports whether a and b hold equal JSON values.
func sameJSON(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatalf("unmarshal %s: %v", a, err)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatalf("unmarshal %s: %v", b, err)
	}
	return reflect.DeepEqual(x, y)
}

func TestWorkRecordLifecycle(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := dbtest.NewPool(t)
	alice := seedWorkRecordFixtures(t, pool)
	s := store.New(pool)

	invoice := workrecord.Fields{
		VehicleID: 1, Kind: workrecord.KindRepair, OccurredOn: day("2024-02-13"), Odometer: ptr(int64(22549)),
		Description: "  Battery replacement  ", Vendor: "Example Motors", InvoiceNumber: "14527",
		CostCents: ptr(int64(92325)), Notes: "Line one\nline two",
		Details: json.RawMessage(`{"jobs": [{"job": "B", "total_cents": 88800, "paid_by": "customer"}]}`),
		Lines: []workrecord.Line{
			// The first line leaves its kind to the default.
			{Description: "Battery", PartNumber: "EX-1234", Quantity: ptr(workrecord.Quantity(1500)), Unit: "each",
				CostCents: ptr(int64(31500)), Job: "B"},
			{Kind: workrecord.LineLabor, Description: "Replace battery", CostCents: ptr(int64(57000)), Job: "B"},
			{Kind: workrecord.LineDiscount, Description: "Loyalty discount", CostCents: ptr(int64(-1000))},
		},
	}
	created, err := s.CreateWorkRecord(ctx, alice, invoice)
	if err != nil {
		t.Fatalf("CreateWorkRecord() error = %v", err)
	}
	wantLines := []workrecord.Line{
		{Kind: workrecord.LinePart, Description: "Battery", PartNumber: "EX-1234", Quantity: ptr(workrecord.Quantity(1500)),
			Unit: "each", CostCents: ptr(int64(31500)), Job: "B"},
		{Kind: workrecord.LineLabor, Description: "Replace battery", CostCents: ptr(int64(57000)), Job: "B"},
		{Kind: workrecord.LineDiscount, Description: "Loyalty discount", CostCents: ptr(int64(-1000))},
	}
	// The invoice sets every field, so a value bound to the wrong column
	// shows.
	if created.ID == 0 || !sameWorkRecordFields(t, created.Fields, invoice) || !reflect.DeepEqual(created.Lines, wantLines) ||
		created.ImportSource != nil || created.CreatedAt.IsZero() {
		t.Fatalf("CreateWorkRecord() = %+v", created)
	}
	if invoice.Description != "  Battery replacement  " || invoice.Lines[0].Kind != "" {
		t.Fatalf("CreateWorkRecord() changed its input: %+v", invoice)
	}
	if got, err := s.WorkRecord(ctx, created.ID); err != nil || !reflect.DeepEqual(got, created) {
		t.Fatalf("WorkRecord(%d) = %+v, %v; want %+v", created.ID, got, err, created)
	}
	var createdBy, updatedBy *int64
	if err := pool.QueryRow(ctx, `SELECT created_by, updated_by FROM work_records WHERE id = $1`, created.ID).Scan(
		&createdBy, &updatedBy); err != nil || createdBy == nil || *createdBy != alice || updatedBy == nil || *updatedBy != alice {
		t.Fatalf("created_by, updated_by = %v, %v (%v), want %d for both", createdBy, updatedBy, err, alice)
	}
	if got := events(t, pool, "work_records", created.ID); len(got) != 1 || got[0].Action != "work_record_created" ||
		got[0].UserID == nil || *got[0].UserID != alice || got[0].Data["before"] != nil ||
		!sameJSON(t, got[0].Data["after"], recordJSON(t, created)) {
		t.Fatalf("events after create = %+v", got)
	}

	planned, err := s.CreateWorkRecord(ctx, 0, workrecord.Fields{VehicleID: 1, Status: workrecord.StatusPlanned,
		Description: "Oil change"})
	if err != nil {
		t.Fatalf("CreateWorkRecord(planned) error = %v", err)
	}
	if planned.OccurredOn != nil || planned.Odometer != nil || string(planned.Details) != "{}" || len(planned.Lines) != 0 ||
		planned.Lines == nil {
		t.Fatalf("CreateWorkRecord(planned) = %+v", planned)
	}
	if got := events(t, pool, "work_records", planned.ID); len(got) != 1 || got[0].UserID != nil {
		t.Fatalf("events for an actor of 0 = %+v, want one without a user", got)
	}
	older, err := s.CreateWorkRecord(ctx, alice, workrecord.Fields{VehicleID: 2, OccurredOn: day("2023-07-06")})
	if err != nil {
		t.Fatalf("CreateWorkRecord(older) error = %v", err)
	}

	listIDs := func(vehicleID int64) []int64 {
		t.Helper()
		records, err := s.WorkRecords(ctx, vehicleID)
		if err != nil {
			t.Fatalf("WorkRecords(%d) error = %v", vehicleID, err)
		}
		ids := []int64{}
		for _, r := range records {
			ids = append(ids, r.ID)
		}
		return ids
	}
	if got, want := listIDs(0), []int64{planned.ID, created.ID, older.ID}; !reflect.DeepEqual(got, want) {
		t.Fatalf("WorkRecords(0) IDs = %v, want undated first, then newest: %v", got, want)
	}
	if got, want := listIDs(1), []int64{planned.ID, created.ID}; !reflect.DeepEqual(got, want) {
		t.Fatalf("WorkRecords(1) IDs = %v, want %v", got, want)
	}
	if got := listIDs(99); len(got) != 0 {
		t.Fatalf("WorkRecords(99) IDs = %v, want none", got)
	}

	// Replacing moves the record to vehicle 2 and changes every field, so a
	// value bound to the wrong column shows.
	changed := workrecord.Fields{VehicleID: 2, Status: workrecord.StatusInProgress, Kind: workrecord.KindInspection,
		OccurredOn: day("2024-02-12"), Odometer: ptr(int64(22600)), Description: "Inspection", Vendor: "Example Garage",
		InvoiceNumber: "14600", CostCents: ptr(int64(5000)), Notes: "Second visit", Details: json.RawMessage(`{"bay": 3}`),
		Lines: []workrecord.Line{{Kind: workrecord.LineFee, Description: "Shop supplies", PartNumber: "SS-1",
			Quantity: ptr(workrecord.Quantity(250)), Unit: "lot", CostCents: ptr(int64(1155)), Job: "C"}}}
	replaced, err := s.ReplaceWorkRecord(ctx, alice, created.ID, changed)
	if err != nil {
		t.Fatalf("ReplaceWorkRecord() error = %v", err)
	}
	if replaced.ID != created.ID || !sameWorkRecordFields(t, replaced.Fields, changed) ||
		!replaced.CreatedAt.Equal(created.CreatedAt) {
		t.Fatalf("ReplaceWorkRecord() = %+v", replaced)
	}
	got := events(t, pool, "work_records", created.ID)
	if len(got) != 2 || got[1].Action != "work_record_updated" || !sameJSON(t, got[1].Data["before"], recordJSON(t, created)) ||
		!sameJSON(t, got[1].Data["after"], recordJSON(t, replaced)) {
		t.Fatalf("events after replace = %+v", got)
	}
	// The change history must read back as the type that wrote it.
	var after workrecord.WorkRecord
	if err := json.Unmarshal(got[1].Data["after"], &after); err != nil || !reflect.DeepEqual(after, replaced) {
		t.Fatalf("the update event's after reads back as %+v, %v; want %+v", after, err, replaced)
	}
	// Replacing it again with only what a record needs clears the rest.
	cleared := workrecord.Fields{VehicleID: 2, OccurredOn: day("2024-02-12")}
	emptied, err := s.ReplaceWorkRecord(ctx, alice, created.ID, cleared)
	if err != nil {
		t.Fatalf("ReplaceWorkRecord(cleared) error = %v", err)
	}
	if !sameWorkRecordFields(t, emptied.Fields, cleared) || emptied.Lines == nil {
		t.Fatalf("ReplaceWorkRecord(cleared) = %+v", emptied)
	}

	if err := s.DeleteWorkRecord(ctx, alice, created.ID); err != nil {
		t.Fatalf("DeleteWorkRecord() error = %v", err)
	}
	if _, err := s.WorkRecord(ctx, created.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("WorkRecord(deleted) error = %v, want ErrNotFound", err)
	}
	if got, want := listIDs(0), []int64{planned.ID, older.ID}; !reflect.DeepEqual(got, want) {
		t.Fatalf("WorkRecords(0) after delete = %v, want %v", got, want)
	}
	if got := events(t, pool, "work_records", created.ID); len(got) != 4 || got[3].Action != "work_record_deleted" ||
		!sameJSON(t, got[3].Data["before"], recordJSON(t, emptied)) || got[3].Data["after"] != nil {
		t.Fatalf("events after delete = %+v", got)
	}
	if err := s.DeleteWorkRecord(ctx, alice, created.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("DeleteWorkRecord(deleted) error = %v, want ErrNotFound", err)
	}
	if _, err := s.ReplaceWorkRecord(ctx, alice, created.ID, cleared); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("ReplaceWorkRecord(deleted) error = %v, want ErrNotFound", err)
	}
	if got := events(t, pool, "work_records", created.ID); len(got) != 4 {
		t.Fatalf("a refused change wrote events: %+v", got)
	}
}

// sameWorkRecordFields reports whether got is want as the store saves it:
// want normalized, with details compared as JSON values, since PostgreSQL
// rewrites their spacing, and no lines the same as an empty list.
func sameWorkRecordFields(t *testing.T, got, want workrecord.Fields) bool {
	t.Helper()
	if err := want.Normalize(); err != nil {
		t.Fatalf("Normalize() error = %v", err)
	}
	if !sameJSON(t, got.Details, want.Details) {
		return false
	}
	got.Details, want.Details = nil, nil
	if len(got.Lines) == 0 && len(want.Lines) == 0 {
		got.Lines, want.Lines = nil, nil
	}
	return reflect.DeepEqual(got, want)
}

// TestWorkRecordTypedRoundTrip checks that typed values reach PostgreSQL and
// come back unchanged: quantities to the column's last place, the extreme
// dates and odometer reading, and NULL. PostgreSQL must hold each quantity
// as the decimal it stands for, since reports and other readers see the
// column, not the Go type.
func TestWorkRecordTypedRoundTrip(t *testing.T) {
	t.Parallel()
	pool := dbtest.NewPool(t)
	seedWorkRecordFixtures(t, pool)
	s := store.New(pool)
	var lines []workrecord.Line
	for _, q := range []*workrecord.Quantity{ptr(workrecord.Quantity(0)), ptr(workrecord.Quantity(1)),
		ptr(workrecord.Quantity(1500)), ptr(workrecord.MaxQuantity), nil} {
		lines = append(lines, workrecord.Line{Kind: workrecord.LinePart, Quantity: q})
	}
	for _, on := range []string{"1900-01-01", "9999-12-31"} {
		created, err := s.CreateWorkRecord(t.Context(), 0, workrecord.Fields{VehicleID: 1, OccurredOn: day(on),
			Odometer: ptr(int64(check.MaxReading)), Lines: lines})
		if err != nil {
			t.Fatalf("CreateWorkRecord(%s) error = %v", on, err)
		}
		if created.OccurredOn == nil || *created.OccurredOn != civil.MustParse(on) || created.Odometer == nil ||
			*created.Odometer != check.MaxReading || !reflect.DeepEqual(created.Lines, lines) {
			t.Errorf("CreateWorkRecord(%s) = %+v", on, created)
		}
		rows, err := pool.Query(t.Context(), `SELECT coalesce(quantity::text, 'NULL') FROM work_record_lines
			WHERE work_record_id = $1 ORDER BY id`, created.ID)
		if err != nil {
			t.Fatalf("read quantities: %v", err)
		}
		stored, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatalf("read quantities: %v", err)
		}
		if want := []string{"0.000", "0.001", "1.500", "9999999.999", "NULL"}; !reflect.DeepEqual(stored, want) {
			t.Errorf("work_record_lines.quantity holds %v, want %v", stored, want)
		}
	}
}

func TestWorkRecordRefusals(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := dbtest.NewPool(t)
	alice := seedWorkRecordFixtures(t, pool)
	s := store.New(pool)
	var imported int64
	if err := pool.QueryRow(ctx, `INSERT INTO work_records (vehicle_id, occurred_on, import_source)
		VALUES (1, '2020-01-01', 'lubelogger:servicerecords:1') RETURNING id`).Scan(&imported); err != nil {
		t.Fatalf("seed imported record: %v", err)
	}
	valid := workrecord.Fields{VehicleID: 1, OccurredOn: day("2024-01-01")}

	if _, err := s.ReplaceWorkRecord(ctx, alice, imported, valid); !errors.Is(err, store.ErrReadOnly) {
		t.Fatalf("ReplaceWorkRecord(imported) error = %v, want ErrReadOnly", err)
	}
	if err := s.DeleteWorkRecord(ctx, alice, imported); !errors.Is(err, store.ErrReadOnly) {
		t.Fatalf("DeleteWorkRecord(imported) error = %v, want ErrReadOnly", err)
	}
	if got, err := s.WorkRecord(ctx, imported); err != nil || got.ImportSource == nil ||
		*got.ImportSource != "lubelogger:servicerecords:1" {
		t.Fatalf("WorkRecord(imported) = %+v, %v", got, err)
	}

	for _, vehicleID := range []int64{3, 99} {
		_, err := s.CreateWorkRecord(ctx, alice, workrecord.Fields{VehicleID: vehicleID, OccurredOn: day("2024-01-01")})
		var invalid *check.Error
		if !errors.As(err, &invalid) || invalid.Field != "vehicle_id" {
			t.Fatalf("CreateWorkRecord(vehicle %d) error = %v, want a vehicle_id check.Error", vehicleID, err)
		}
	}
	record, err := s.CreateWorkRecord(ctx, alice, valid)
	if err != nil {
		t.Fatalf("CreateWorkRecord() error = %v", err)
	}
	moved := valid
	moved.VehicleID = 3
	var invalid *check.Error
	if _, err := s.ReplaceWorkRecord(ctx, alice, record.ID, moved); !errors.As(err, &invalid) || invalid.Field != "vehicle_id" {
		t.Fatalf("ReplaceWorkRecord(to a deleted vehicle) error = %v, want a vehicle_id check.Error", err)
	}
	if got, err := s.WorkRecord(ctx, record.ID); err != nil || got.VehicleID != 1 {
		t.Fatalf("a refused replace changed the record: %+v, %v", got, err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM work_records`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("work_records holds %d rows (%v), want the imported one and the one created", count, err)
	}
}

// TestWorkRecordReadsAreConsistent reads a record while another goroutine
// keeps replacing it, and checks that every read returns a version that was
// written, with its fields and its lines from the same moment.
func TestWorkRecordReadsAreConsistent(t *testing.T) {
	t.Parallel()
	pool := dbtest.NewPool(t)
	seedWorkRecordFixtures(t, pool)
	s := store.New(pool)
	// Each version's description is its number of lines.
	versions := []workrecord.Fields{
		{VehicleID: 1, OccurredOn: day("2024-01-01"), Description: "1", Lines: make([]workrecord.Line, 1)},
		{VehicleID: 1, OccurredOn: day("2024-01-01"), Description: "2", Lines: make([]workrecord.Line, 2)},
	}
	created, err := s.CreateWorkRecord(t.Context(), 0, versions[0])
	if err != nil {
		t.Fatalf("CreateWorkRecord() error = %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	var writer sync.WaitGroup
	var writeErr error
	writer.Go(func() {
		for i := 1; ctx.Err() == nil; i++ {
			if _, err := s.ReplaceWorkRecord(ctx, 0, created.ID, versions[i%2]); err != nil && ctx.Err() == nil {
				writeErr = err
				return
			}
		}
	})
	defer func() {
		cancel()
		writer.Wait()
		if writeErr != nil {
			t.Errorf("ReplaceWorkRecord() error = %v", writeErr)
		}
	}()
	consistent := func(read string, r workrecord.WorkRecord) {
		t.Helper()
		if r.Description != strconv.Itoa(len(r.Lines)) {
			t.Fatalf("%s() = description %q with %d lines, a version never written", read, r.Description, len(r.Lines))
		}
	}
	for range 200 {
		record, err := s.WorkRecord(t.Context(), created.ID)
		if err != nil {
			t.Fatalf("WorkRecord() error = %v", err)
		}
		consistent("WorkRecord", record)
		records, err := s.WorkRecords(t.Context(), 1)
		if err != nil || len(records) != 1 {
			t.Fatalf("WorkRecords() = %d records, error %v; want 1 record", len(records), err)
		}
		consistent("WorkRecords", records[0])
	}
}

// TestWorkRecordValidation checks that the store applies
// workrecord.Fields.Normalize and the rules only the database can check,
// and that a refusal writes nothing. The package workrecord tests the rules
// themselves.
func TestWorkRecordValidation(t *testing.T) {
	t.Parallel()
	pool := dbtest.NewPool(t)
	seedWorkRecordFixtures(t, pool)
	s := store.New(pool)
	tests := []struct {
		name    string
		details string
		lines   []workrecord.Line
		field   string // empty when the input is valid
	}{
		{name: "valid", details: `{}`},
		{name: "details with a surrogate pair and a large number", details: `{"note": "🚗", "total": 1e30}`},
		{name: "a rule Normalize checks", details: `[]`, field: "details"},
		{name: "a line rule Normalize checks", details: `{}`, lines: []workrecord.Line{{Kind: "labour"}}, field: "lines[0].kind"},
		{name: "NUL in details", details: `{"note": "a\u0000b"}`, field: "details"},
		{name: "NUL in a details key", details: `{"note\u0000": 1}`, field: "details"},
		// Go allows any digits without an exponent; numeric keeps at most
		// 16383 after the point.
		{name: "a number beyond numeric", details: `{"total": 0.` + strings.Repeat("0", 16383) + `1}`, field: "details"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := workrecord.Fields{VehicleID: 1, OccurredOn: day("2024-01-01"), Description: tt.name,
				Details: json.RawMessage(tt.details), Lines: tt.lines}
			_, err := s.CreateWorkRecord(t.Context(), 0, f)
			var invalid *check.Error
			switch {
			case tt.field == "" && err != nil:
				t.Fatalf("CreateWorkRecord() error = %v, want none", err)
			case tt.field != "" && (!errors.As(err, &invalid) || invalid.Field != tt.field):
				t.Fatalf("CreateWorkRecord() error = %v, want a check.Error for %s", err, tt.field)
			}
			for _, input := range []string{"note", "total", "labour"} {
				if invalid != nil && strings.Contains(invalid.Error(), input) {
					t.Fatalf("check.Error %q repeats the input", invalid.Error())
				}
			}
			var count int
			if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM work_records WHERE description = $1`,
				tt.name).Scan(&count); err != nil {
				t.Fatalf("count work records: %v", err)
			}
			if want := map[bool]int{true: 1, false: 0}[tt.field == ""]; count != want {
				t.Fatalf("%d work records described %q, want %d", count, tt.name, want)
			}
		})
	}
}
