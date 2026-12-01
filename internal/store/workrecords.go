package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/workrecord"
)

// WorkRecords returns the work records that have not been deleted, with
// their lines: every vehicle's when vehicleID is 0, and otherwise that
// vehicle's alone, which is empty for an unknown vehicle. Records without a
// date come first, then the most recent; a tie goes to the newer record.
// Records and lines come from one snapshot, so a change that commits during
// the read is either wholly in the result or wholly absent.
func (s *Store) WorkRecords(ctx context.Context, vehicleID int64) ([]workrecord.WorkRecord, error) {
	query := `SELECT ` + workRecordColumns + ` FROM work_records WHERE deleted_at IS NULL`
	var args []any
	if vehicleID != 0 {
		query += ` AND vehicle_id = $1`
		args = append(args, vehicleID)
	}
	var records []workrecord.WorkRecord
	err := s.inTx(ctx, snapshot, func(tx pgx.Tx) error {
		var err error
		records, err = readWorkRecords(ctx, tx, query+` ORDER BY occurred_on DESC NULLS FIRST, id DESC`, args...)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("list work records: %w", err)
	}
	return records, nil
}

// WorkRecord returns the work record with the given ID and its lines, read
// from one snapshot as [Store.WorkRecords] reads them. It returns
// [ErrNotFound] if no such record exists or it has been deleted, and a
// wrapped error if the query fails.
func (s *Store) WorkRecord(ctx context.Context, id int64) (workrecord.WorkRecord, error) {
	var record workrecord.WorkRecord
	err := s.inTx(ctx, snapshot, func(tx pgx.Tx) error {
		var err error
		record, err = readWorkRecord(ctx, tx, id)
		return err
	})
	if err != nil && !errors.Is(err, ErrNotFound) {
		return workrecord.WorkRecord{}, fmt.Errorf("read work record %d: %w", id, err)
	}
	return record, err
}

// CreateWorkRecord normalizes and checks f, as
// [workrecord.Fields.Normalize] describes, and saves it as a new record,
// with actor as the user who created it, and records a "work_record_created"
// event. An actor of 0 records no user. It returns the record as saved.
// Invalid input, including a vehicle that does not exist, returns a
// *[check.Error] and changes nothing.
func (s *Store) CreateWorkRecord(ctx context.Context, actor int64, f workrecord.Fields) (workrecord.WorkRecord, error) {
	if err := f.Normalize(); err != nil {
		return workrecord.WorkRecord{}, err
	}
	var created workrecord.WorkRecord
	err := s.inTx(ctx, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if err := requireVehicle(ctx, tx, f.VehicleID); err != nil {
			return err
		}
		if err := requireStorableJSON(ctx, tx, "details", f.Details); err != nil {
			return err
		}
		var id int64
		if err := tx.QueryRow(ctx, `INSERT INTO work_records (vehicle_id, status, kind, occurred_on, odometer,
				description, vendor, invoice_number, cost_cents, notes, details, created_by, updated_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11::jsonb, NULLIF($12::bigint, 0), NULLIF($12::bigint, 0))
			RETURNING id`, f.VehicleID, f.Status, f.Kind, f.OccurredOn, f.Odometer, f.Description, f.Vendor,
			f.InvoiceNumber, f.CostCents, f.Notes, string(f.Details), actor).Scan(&id); err != nil {
			return fmt.Errorf("create work record: %w", database.Redact(err))
		}
		after, err := saveLines(ctx, tx, id, f.Lines)
		if err != nil {
			return err
		}
		created = after
		return writeEvent(ctx, tx, actor, "work_records", id, "work_record_created", nil, &after)
	})
	if err != nil {
		return workrecord.WorkRecord{}, err
	}
	return created, nil
}

// ReplaceWorkRecord normalizes and checks f, as
// [workrecord.Fields.Normalize] describes, and makes it the whole of record
// id, replacing its lines, with actor as the user who changed it, and
// records a "work_record_updated" event holding the record before and after.
// An actor of 0 records no user. It returns the record as saved. It returns
// [ErrNotFound] for a record that does not exist or has been deleted,
// [ErrReadOnly] for an imported one, and a *[check.Error] for invalid
// input; each changes nothing.
func (s *Store) ReplaceWorkRecord(ctx context.Context, actor, id int64, f workrecord.Fields) (workrecord.WorkRecord, error) {
	if err := f.Normalize(); err != nil {
		return workrecord.WorkRecord{}, err
	}
	var replaced workrecord.WorkRecord
	err := s.inTx(ctx, pgx.TxOptions{}, func(tx pgx.Tx) error {
		before, err := lockWorkRecord(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := requireVehicle(ctx, tx, f.VehicleID); err != nil {
			return err
		}
		if err := requireStorableJSON(ctx, tx, "details", f.Details); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE work_records SET vehicle_id = $2, status = $3, kind = $4,
				occurred_on = $5, odometer = $6, description = $7, vendor = $8, invoice_number = $9,
				cost_cents = $10, notes = $11, details = $12::jsonb, updated_by = NULLIF($13::bigint, 0), updated_at = now()
			WHERE id = $1`, id, f.VehicleID, f.Status, f.Kind, f.OccurredOn, f.Odometer, f.Description,
			f.Vendor, f.InvoiceNumber, f.CostCents, f.Notes, string(f.Details), actor); err != nil {
			return fmt.Errorf("update work record %d: %w", id, database.Redact(err))
		}
		if _, err := tx.Exec(ctx, `DELETE FROM work_record_lines WHERE work_record_id = $1`, id); err != nil {
			return fmt.Errorf("replace work record %d lines: %w", id, database.Redact(err))
		}
		after, err := saveLines(ctx, tx, id, f.Lines)
		if err != nil {
			return err
		}
		replaced = after
		return writeEvent(ctx, tx, actor, "work_records", id, "work_record_updated", &before, &after)
	})
	if err != nil {
		return workrecord.WorkRecord{}, err
	}
	return replaced, nil
}

// DeleteWorkRecord marks record id deleted, with actor as the user who
// deleted it, and records a "work_record_deleted" event holding the record
// as it was. An actor of 0 records no user. The row stays in the database,
// and the record no longer counts toward schedules. It returns [ErrNotFound]
// for a record that does not exist or is already deleted, and [ErrReadOnly]
// for an imported one; each changes nothing.
func (s *Store) DeleteWorkRecord(ctx context.Context, actor, id int64) error {
	return s.inTx(ctx, pgx.TxOptions{}, func(tx pgx.Tx) error {
		before, err := lockWorkRecord(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE work_records SET deleted_at = now(), updated_at = now(),
				updated_by = NULLIF($2::bigint, 0) WHERE id = $1`, id, actor); err != nil {
			return fmt.Errorf("delete work record %d: %w", id, database.Redact(err))
		}
		return writeEvent(ctx, tx, actor, "work_records", id, "work_record_deleted", &before, nil)
	})
}

// workRecordColumns are the columns scanWorkRecord reads, in its order.
const workRecordColumns = `id, vehicle_id, status, kind, occurred_on, odometer, description, vendor,
	invoice_number, cost_cents, notes, details, import_source, created_at, updated_at`

func scanWorkRecord(row pgx.CollectableRow) (workrecord.WorkRecord, error) {
	var w workrecord.WorkRecord
	err := row.Scan(&w.ID, &w.VehicleID, &w.Status, &w.Kind, &w.OccurredOn, &w.Odometer, &w.Description, &w.Vendor,
		&w.InvoiceNumber, &w.CostCents, &w.Notes, &w.Details, &w.ImportSource, &w.CreatedAt, &w.UpdatedAt)
	return w, err
}

// readWorkRecords runs query, which selects workRecordColumns, and attaches
// each record's lines. Its errors are redacted and carry no context of their
// own.
func readWorkRecords(ctx context.Context, q querier, query string, args ...any) ([]workrecord.WorkRecord, error) {
	rows, err := q.Query(ctx, query, args...)
	if err != nil {
		return nil, database.Redact(err)
	}
	records, err := pgx.CollectRows(rows, scanWorkRecord)
	if err != nil {
		return nil, database.Redact(err)
	}
	if len(records) == 0 {
		return records, nil
	}
	ids := make([]int64, len(records))
	for i, r := range records {
		ids[i] = r.ID
	}
	rows, err = q.Query(ctx, `SELECT work_record_id, kind, description, part_number, quantity, unit, cost_cents, job
		FROM work_record_lines WHERE work_record_id = ANY($1) ORDER BY work_record_id, id`, ids)
	if err != nil {
		return nil, database.Redact(err)
	}
	type lineRow struct {
		recordID int64
		line     workrecord.Line
	}
	lineRows, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (lineRow, error) {
		var r lineRow
		err := row.Scan(&r.recordID, &r.line.Kind, &r.line.Description, &r.line.PartNumber, &r.line.Quantity,
			&r.line.Unit, &r.line.CostCents, &r.line.Job)
		return r, err
	})
	if err != nil {
		return nil, database.Redact(err)
	}
	lines := map[int64][]workrecord.Line{}
	for _, r := range lineRows {
		lines[r.recordID] = append(lines[r.recordID], r.line)
	}
	for i := range records {
		records[i].Lines = lines[records[i].ID]
		if records[i].Lines == nil {
			records[i].Lines = []workrecord.Line{}
		}
	}
	return records, nil
}

// readWorkRecord returns record id, or [ErrNotFound] when it does not exist
// or has been deleted.
func readWorkRecord(ctx context.Context, q querier, id int64) (workrecord.WorkRecord, error) {
	records, err := readWorkRecords(ctx, q, `SELECT `+workRecordColumns+` FROM work_records
		WHERE id = $1 AND deleted_at IS NULL`, id)
	if err != nil {
		return workrecord.WorkRecord{}, err
	}
	if len(records) == 0 {
		return workrecord.WorkRecord{}, ErrNotFound
	}
	return records[0], nil
}

// lockWorkRecord locks record id for the rest of tx and returns it as it is
// now. It returns [ErrNotFound] for a record that does not exist or has been
// deleted, and [ErrReadOnly] for an imported one.
func lockWorkRecord(ctx context.Context, tx pgx.Tx, id int64) (workrecord.WorkRecord, error) {
	var imported bool
	err := tx.QueryRow(ctx, `SELECT import_source IS NOT NULL FROM work_records
		WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`, id).Scan(&imported)
	if errors.Is(err, pgx.ErrNoRows) {
		return workrecord.WorkRecord{}, ErrNotFound
	}
	if err != nil {
		return workrecord.WorkRecord{}, fmt.Errorf("lock work record %d: %w", id, database.Redact(err))
	}
	if imported {
		return workrecord.WorkRecord{}, ErrReadOnly
	}
	record, err := readWorkRecord(ctx, tx, id)
	if err != nil {
		return workrecord.WorkRecord{}, fmt.Errorf("read work record %d: %w", id, err)
	}
	return record, nil
}

// requireVehicle returns a *check.Error unless vehicle id exists and has
// not been deleted.
func requireVehicle(ctx context.Context, tx pgx.Tx, id int64) error {
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM vehicles WHERE id = $1 AND deleted_at IS NULL)`,
		id).Scan(&exists); err != nil {
		return fmt.Errorf("check vehicle %d: %w", id, database.Redact(err))
	}
	if !exists {
		return &check.Error{Field: "vehicle_id", Problem: "no such vehicle"}
	}
	return nil
}

// saveLines inserts lines, in order, for record id, and returns the record
// as it now reads. Each quantity binds through its own SQL method, which
// keeps its scale.
func saveLines(ctx context.Context, tx pgx.Tx, id int64, lines []workrecord.Line) (workrecord.WorkRecord, error) {
	for i, l := range lines {
		if _, err := tx.Exec(ctx, `INSERT INTO work_record_lines (work_record_id, kind, description, part_number,
				quantity, unit, cost_cents, job)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
			id, l.Kind, l.Description, l.PartNumber, l.Quantity, l.Unit, l.CostCents, l.Job); err != nil {
			return workrecord.WorkRecord{}, fmt.Errorf("save work record %d line %d: %w", id, i, database.Redact(err))
		}
	}
	record, err := readWorkRecord(ctx, tx, id)
	if err != nil {
		return workrecord.WorkRecord{}, fmt.Errorf("read work record %d: %w", id, err)
	}
	return record, nil
}
