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

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/store"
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

	invoice := store.WorkRecordInput{
		VehicleID: 1, Kind: "repair", OccurredOn: "2024-02-13", Odometer: ptr(int64(22549)),
		Description: "  Battery replacement  ", Vendor: "Example Motors", InvoiceNumber: "14527",
		CostCents: ptr(int64(92325)), Notes: "Line one\nline two",
		Details: json.RawMessage(`{"jobs": [{"job": "B", "total_cents": 88800, "paid_by": "customer"}]}`),
		Lines: []store.WorkRecordLine{
			{Kind: "part", Description: "Battery", PartNumber: "EX-1234", Quantity: "1.500", Unit: "each",
				CostCents: ptr(int64(31500)), Job: "B"},
			{Kind: "labor", Description: "Replace battery", CostCents: ptr(int64(57000)), Job: "B"},
			{Description: "Loyalty discount", Kind: "discount", CostCents: ptr(int64(-1000))},
		},
	}
	created, err := s.CreateWorkRecord(ctx, alice, invoice)
	if err != nil {
		t.Fatalf("CreateWorkRecord() error = %v", err)
	}
	wantLines := []store.WorkRecordLine{
		{Kind: "part", Description: "Battery", PartNumber: "EX-1234", Quantity: "1.5", Unit: "each",
			CostCents: ptr(int64(31500)), Job: "B"},
		{Kind: "labor", Description: "Replace battery", CostCents: ptr(int64(57000)), Job: "B"},
		{Kind: "discount", Description: "Loyalty discount", CostCents: ptr(int64(-1000))},
	}
	if created.ID == 0 || created.VehicleID != 1 || created.Status != "done" || created.Kind != "repair" ||
		created.OccurredOn != "2024-02-13" || *created.Odometer != 22549 || created.Description != "Battery replacement" ||
		created.InvoiceNumber != "14527" || *created.CostCents != 92325 || created.Notes != invoice.Notes ||
		created.ImportSource != "" || created.CreatedAt.IsZero() || !reflect.DeepEqual(created.Lines, wantLines) ||
		!sameJSON(t, created.Details, invoice.Details) {
		t.Fatalf("CreateWorkRecord() = %+v", created)
	}
	if invoice.Description != "  Battery replacement  " || invoice.Lines[0].Quantity != "1.500" {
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
		got[0].UserID == nil || *got[0].UserID != alice || got[0].Data["before"] != nil {
		t.Fatalf("events after create = %+v", got)
	}

	planned, err := s.CreateWorkRecord(ctx, 0, store.WorkRecordInput{VehicleID: 1, Status: "planned",
		Description: "Oil change"})
	if err != nil {
		t.Fatalf("CreateWorkRecord(planned) error = %v", err)
	}
	if planned.OccurredOn != "" || planned.Odometer != nil || string(planned.Details) != "{}" || len(planned.Lines) != 0 ||
		planned.Lines == nil {
		t.Fatalf("CreateWorkRecord(planned) = %+v", planned)
	}
	if got := events(t, pool, "work_records", planned.ID); len(got) != 1 || got[0].UserID != nil {
		t.Fatalf("events for an actor of 0 = %+v, want one without a user", got)
	}
	older, err := s.CreateWorkRecord(ctx, alice, store.WorkRecordInput{VehicleID: 2, OccurredOn: "2023-07-06"})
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

	// Replacing moves the record to vehicle 2 and replaces its lines and details.
	replaced, err := s.ReplaceWorkRecord(ctx, alice, created.ID, store.WorkRecordInput{VehicleID: 2, Kind: "repair",
		OccurredOn: "2024-02-12", Odometer: ptr(int64(22549)), Description: "Battery replacement",
		Lines: []store.WorkRecordLine{{Kind: "fee", Description: "Shop supplies", CostCents: ptr(int64(1155))}}})
	if err != nil {
		t.Fatalf("ReplaceWorkRecord() error = %v", err)
	}
	if replaced.ID != created.ID || replaced.VehicleID != 2 || replaced.OccurredOn != "2024-02-12" ||
		replaced.InvoiceNumber != "" || replaced.CostCents != nil || string(replaced.Details) != "{}" ||
		!replaced.CreatedAt.Equal(created.CreatedAt) ||
		!reflect.DeepEqual(replaced.Lines, []store.WorkRecordLine{{Kind: "fee", Description: "Shop supplies", CostCents: ptr(int64(1155))}}) {
		t.Fatalf("ReplaceWorkRecord() = %+v", replaced)
	}
	got := events(t, pool, "work_records", created.ID)
	if len(got) != 2 || got[1].Action != "work_record_updated" || got[1].Data["before"] == nil || got[1].Data["after"] == nil {
		t.Fatalf("events after replace = %+v", got)
	}
	var before, after store.WorkRecord
	if err := json.Unmarshal(got[1].Data["before"], &before); err != nil {
		t.Fatalf("unmarshal before: %v", err)
	}
	if err := json.Unmarshal(got[1].Data["after"], &after); err != nil {
		t.Fatalf("unmarshal after: %v", err)
	}
	if before.InvoiceNumber != "14527" || before.VehicleID != 1 || len(before.Lines) != 3 || after.VehicleID != 2 ||
		len(after.Lines) != 1 {
		t.Fatalf("update event before = %+v, after = %+v", before, after)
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
	if got := events(t, pool, "work_records", created.ID); len(got) != 3 || got[2].Action != "work_record_deleted" ||
		got[2].Data["before"] == nil || got[2].Data["after"] != nil {
		t.Fatalf("events after delete = %+v", got)
	}
	if err := s.DeleteWorkRecord(ctx, alice, created.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("DeleteWorkRecord(deleted) error = %v, want ErrNotFound", err)
	}
	if _, err := s.ReplaceWorkRecord(ctx, alice, created.ID, store.WorkRecordInput{VehicleID: 1, OccurredOn: "2024-01-01"}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("ReplaceWorkRecord(deleted) error = %v, want ErrNotFound", err)
	}
	if got := events(t, pool, "work_records", created.ID); len(got) != 3 {
		t.Fatalf("a refused change wrote events: %+v", got)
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
	valid := store.WorkRecordInput{VehicleID: 1, OccurredOn: "2024-01-01"}

	if _, err := s.ReplaceWorkRecord(ctx, alice, imported, valid); !errors.Is(err, store.ErrReadOnly) {
		t.Fatalf("ReplaceWorkRecord(imported) error = %v, want ErrReadOnly", err)
	}
	if err := s.DeleteWorkRecord(ctx, alice, imported); !errors.Is(err, store.ErrReadOnly) {
		t.Fatalf("DeleteWorkRecord(imported) error = %v, want ErrReadOnly", err)
	}
	if got, err := s.WorkRecord(ctx, imported); err != nil || got.ImportSource != "lubelogger:servicerecords:1" {
		t.Fatalf("WorkRecord(imported) = %+v, %v", got, err)
	}

	for _, vehicle := range []int64{3, 99} {
		_, err := s.CreateWorkRecord(ctx, alice, store.WorkRecordInput{VehicleID: vehicle, OccurredOn: "2024-01-01"})
		var invalid *check.Error
		if !errors.As(err, &invalid) || invalid.Field != "vehicle_id" {
			t.Fatalf("CreateWorkRecord(vehicle %d) error = %v, want a vehicle_id check.Error", vehicle, err)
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
	versions := []store.WorkRecordInput{
		{VehicleID: 1, OccurredOn: "2024-01-01", Description: "1", Lines: make([]store.WorkRecordLine, 1)},
		{VehicleID: 1, OccurredOn: "2024-01-01", Description: "2", Lines: make([]store.WorkRecordLine, 2)},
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
	check := func(read string, r store.WorkRecord) {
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
		check("WorkRecord", record)
		records, err := s.WorkRecords(t.Context(), 1)
		if err != nil || len(records) != 1 {
			t.Fatalf("WorkRecords() = %d records, error %v; want 1 record", len(records), err)
		}
		check("WorkRecords", records[0])
	}
}

func TestWorkRecordValidation(t *testing.T) {
	t.Parallel()
	pool := dbtest.NewPool(t)
	seedWorkRecordFixtures(t, pool)
	s := store.New(pool)
	base := func() store.WorkRecordInput { return store.WorkRecordInput{VehicleID: 1, OccurredOn: "2024-01-01"} }
	tests := []struct {
		name  string
		edit  func(*store.WorkRecordInput)
		field string // empty when the input is valid
	}{
		{name: "valid with defaults", edit: func(*store.WorkRecordInput) {}},
		{name: "planned without a date", edit: func(in *store.WorkRecordInput) { in.Status, in.OccurredOn = "planned", "" }},
		{name: "notes with line breaks and tabs", edit: func(in *store.WorkRecordInput) { in.Notes = "a\r\nb\tc" }},
		{name: "quantity with three places", edit: func(in *store.WorkRecordInput) {
			in.Lines = []store.WorkRecordLine{{Quantity: "9999999.999"}}
		}},
		{name: "no vehicle", edit: func(in *store.WorkRecordInput) { in.VehicleID = 0 }, field: "vehicle_id"},
		{name: "unknown status", edit: func(in *store.WorkRecordInput) { in.Status = "finished" }, field: "status"},
		{name: "unknown kind", edit: func(in *store.WorkRecordInput) { in.Kind = "maintenance" }, field: "kind"},
		{name: "done without a date", edit: func(in *store.WorkRecordInput) { in.OccurredOn = "" }, field: "occurred_on"},
		{name: "unpadded date", edit: func(in *store.WorkRecordInput) { in.OccurredOn = "2024-2-13" }, field: "occurred_on"},
		{name: "date before 1900", edit: func(in *store.WorkRecordInput) { in.OccurredOn = "0204-02-13" }, field: "occurred_on"},
		{name: "impossible date", edit: func(in *store.WorkRecordInput) { in.OccurredOn = "2024-02-30" }, field: "occurred_on"},
		{name: "negative odometer", edit: func(in *store.WorkRecordInput) { in.Odometer = ptr(int64(-1)) }, field: "odometer"},
		{name: "odometer too large", edit: func(in *store.WorkRecordInput) { in.Odometer = ptr(int64(1) << 31) }, field: "odometer"},
		{name: "negative cost", edit: func(in *store.WorkRecordInput) { in.CostCents = ptr(int64(-1)) }, field: "cost_cents"},
		{name: "control character", edit: func(in *store.WorkRecordInput) { in.Description = "bell\a" }, field: "description"},
		{name: "line break in a short field", edit: func(in *store.WorkRecordInput) { in.Vendor = "a\nb" }, field: "vendor"},
		{name: "long text", edit: func(in *store.WorkRecordInput) { in.Description = strings.Repeat("x", 501) }, field: "description"},
		{name: "invalid UTF-8", edit: func(in *store.WorkRecordInput) { in.InvoiceNumber = "\xff" }, field: "invoice_number"},
		{name: "NUL in notes", edit: func(in *store.WorkRecordInput) { in.Notes = "a\x00b" }, field: "notes"},
		{name: "long notes", edit: func(in *store.WorkRecordInput) { in.Notes = strings.Repeat("x", 20001) }, field: "notes"},
		{name: "details array", edit: func(in *store.WorkRecordInput) { in.Details = json.RawMessage(`[]`) }, field: "details"},
		// The API has always read null details as {}; now every caller does.
		{name: "details null", edit: func(in *store.WorkRecordInput) { in.Details = json.RawMessage(`null`) }},
		{name: "details not JSON", edit: func(in *store.WorkRecordInput) { in.Details = json.RawMessage(`{`) }, field: "details"},
		{name: "details with a surrogate pair and a large number", edit: func(in *store.WorkRecordInput) {
			in.Details = json.RawMessage(`{"note": "🚗", "total": 1e30}`)
		}},
		{name: "NUL in details", edit: func(in *store.WorkRecordInput) {
			in.Details = json.RawMessage(`{"note": "a\u0000b"}`)
		}, field: "details"},
		{name: "NUL in a details key", edit: func(in *store.WorkRecordInput) {
			in.Details = json.RawMessage(`{"a\u0000": 1}`)
		}, field: "details"},
		{name: "unpaired surrogate in details", edit: func(in *store.WorkRecordInput) {
			in.Details = json.RawMessage(`{"note": "\ud800"}`)
		}, field: "details"},
		{name: "invalid UTF-8 in details", edit: func(in *store.WorkRecordInput) {
			in.Details = json.RawMessage("{\"note\": \"\xff\"}")
		}, field: "details"},
		// Go allows any digits without an exponent; PostgreSQL's numeric keeps
		// at most 16383 after the point.
		{name: "details number beyond numeric", edit: func(in *store.WorkRecordInput) {
			in.Details = json.RawMessage(`{"total": 0.` + strings.Repeat("0", 16383) + `1}`)
		}, field: "details"},
		{name: "unknown line kind", edit: func(in *store.WorkRecordInput) {
			in.Lines = []store.WorkRecordLine{{Kind: "labour"}}
		}, field: "lines[0].kind"},
		{name: "negative quantity", edit: func(in *store.WorkRecordInput) {
			in.Lines = []store.WorkRecordLine{{}, {Quantity: "-1"}}
		}, field: "lines[1].quantity"},
		{name: "quantity with four places", edit: func(in *store.WorkRecordInput) {
			in.Lines = []store.WorkRecordLine{{Quantity: "1.2345"}}
		}, field: "lines[0].quantity"},
		{name: "quantity too large", edit: func(in *store.WorkRecordInput) {
			in.Lines = []store.WorkRecordLine{{Quantity: "10000000"}}
		}, field: "lines[0].quantity"},
		{name: "quantity not a number", edit: func(in *store.WorkRecordInput) {
			in.Lines = []store.WorkRecordLine{{Quantity: "1e3"}}
		}, field: "lines[0].quantity"},
		{name: "control character in a line", edit: func(in *store.WorkRecordInput) {
			in.Lines = []store.WorkRecordLine{{PartNumber: "x\ty"}}
		}, field: "lines[0].part_number"},
		{name: "too many lines", edit: func(in *store.WorkRecordInput) { in.Lines = make([]store.WorkRecordLine, 1001) }, field: "lines"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			in := base()
			tt.edit(&in)
			_, err := s.CreateWorkRecord(t.Context(), 0, in)
			var invalid *check.Error
			switch {
			case tt.field == "" && err != nil:
				t.Fatalf("CreateWorkRecord() error = %v, want none", err)
			case tt.field != "" && (!errors.As(err, &invalid) || invalid.Field != tt.field):
				t.Fatalf("CreateWorkRecord() error = %v, want a check.Error for %s", err, tt.field)
			case tt.field != "" && strings.Contains(invalid.Error(), "\a"):
				t.Fatalf("check.Error %q repeats the input", invalid.Error())
			}
		})
	}
}
