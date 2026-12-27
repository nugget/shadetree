package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/validation"
)

// ErrStaleRecord means another edit changed the record since it was read.
var ErrStaleRecord = errors.New("archive record has changed")

// ErrRecordNotFound covers missing records and withdrawn records or vehicles.
var ErrRecordNotFound = errors.New("archive record not found")

type rowReader interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// MaxRecordBytes is the default JSON request limit. A full replacement
// must fit even after PostgreSQL normalizes decimals and GET escapes text.
const MaxRecordBytes = 64 << 10

// Use the same JSON encoding as GET, including the final newline.
func checkReplacementSize(saved any, limit int, tooLarge validation.Error) error {
	data, err := json.Marshal(saved)
	if err != nil {
		return fmt.Errorf("encode saved record: %w", err)
	}
	if len(data)+1 > limit {
		return tooLarge
	}
	return nil
}

// Bind the version to the ID and the exact fields the editor read.
// Two edits can share a transaction timestamp.
func recordVersion(id pgtype.UUID, record any) (string, error) {
	data, err := json.Marshal(record)
	if err != nil {
		return "", fmt.Errorf("encode archive record: %w", err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(append(id.Bytes[:], data...))), nil
}

// A move committed while waiting for the row lock can invalidate the
// vehicle join. Only recheck a missed locking read. Never retry the write.
func historyReadError(ctx context.Context, db rowReader, id pgtype.UUID, lock bool, visible string, err error) error {
	if lock && errors.Is(err, pgx.ErrNoRows) {
		var found int
		err = db.QueryRow(ctx, "SELECT 1"+visible, id).Scan(&found)
		if err == nil {
			return ErrStaleRecord
		}
	}
	return recordError(err)
}

func recordError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrRecordNotFound
	}
	var pe *pgconn.PgError
	if !errors.As(err, &pe) {
		return database.Redact(err)
	}
	// Only describe violations with known remedies. PostgreSQL's message
	// and detail may contain private values, even for a simple uniqueness error.
	var detail validation.Error
	switch {
	case pe.Code == "22021":
		detail = "text fields cannot contain a zero byte"
	case pe.ConstraintName == "fuel_fills_vehicle_reading_fkey":
		detail = "the fill and its odometer reading must belong to the same vehicle"
	case pe.ConstraintName == "fuel_fills_odometer_reading_id_key":
		detail = "this odometer reading already belongs to a fill"
	case pe.ConstraintName == "wheel_installations_current_wheel_idx", pe.ConstraintName == "wheel_installations_current_position_idx":
		detail = "wheel or position is already in use"
	case pe.ConstraintName == "tire_mountings_current_wheel_idx", pe.ConstraintName == "tire_mountings_current_tire_idx":
		detail = "the wheel or tire already has a current mounting"
	case pe.ConstraintName == "media_attachments_media_target_key":
		detail = "this file has already been attached to that record"
	case pe.ConstraintName == "vehicles_odometer_in_fkey", pe.ConstraintName == "vehicles_odometer_out_fkey":
		detail = "odometer checkpoints must belong to the vehicle"
	default:
		return database.Redact(err)
	}
	return fmt.Errorf("%w: %w", detail, err)
}

// A missing URL target is a 404. An unavailable reference in a submitted
// field is a validation error. Keep driver failures on the normal error path.
func linkError(err error, detail validation.Error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return detail
	}
	return recordError(err)
}

func requireLink(row pgx.Row, detail validation.Error) error {
	var found int
	return linkError(row.Scan(&found), detail)
}

// A foreign key alone would allow a concurrent withdrawal while adding
// history. Hold the vehicle until the write commits. Retirement is allowed.
func lockVehicle(ctx context.Context, tx pgx.Tx, id pgtype.UUID) error {
	return requireLink(tx.QueryRow(ctx, "SELECT 1 FROM public.vehicles WHERE id=$1 AND deleted IS NULL FOR SHARE", id),
		"vehicle_id must identify an available vehicle")
}

// PostgreSQL normalizes the instant, losing the submitted offset. Keep
// a nonzero offset when no explicit source was supplied. The original
// request used for retry receipts must remain unchanged.
func sourceZone(at *time.Time, zone *string) *string {
	if zone != nil || at == nil {
		return zone
	}
	_, seconds := at.Zone()
	if seconds == 0 {
		return nil
	}
	offset := at.Format("-07:00")
	return &offset
}

// Request numeric text so even a zero keeps the column's decimal scale.
func numericText() pgx.QueryResultFormatsByOID {
	return pgx.QueryResultFormatsByOID{pgtype.NumericOID: pgx.TextFormatCode}
}

// HistoryPageSize limits how many records a vehicle history request returns.
const HistoryPageSize = 50

func historyPage[T any](ctx context.Context, db *pgxpool.Pool, vehicleID pgtype.UUID, offset int,
	query string, scan func(pgx.CollectableRow) (T, error), filters ...any) ([]T, *int, error) {
	return historyPageFor(ctx, db, vehicleID, offset, query, "SELECT 1 FROM public.vehicles WHERE id=$1 AND deleted IS NULL", scan, filters...)
}

// Read one extra row to distinguish the last full page from a continuation.
// Check the parent separately only for an empty page.
func historyPageFor[T any](ctx context.Context, db *pgxpool.Pool, parentID pgtype.UUID, offset int,
	query, parent string, scan func(pgx.CollectableRow) (T, error), filters ...any) ([]T, *int, error) {
	args := append([]any{numericText(), parentID, HistoryPageSize + 1, offset}, filters...)
	rows, err := db.Query(ctx, query, args...)
	if err != nil {
		return nil, nil, fmt.Errorf("query history: %w", database.Redact(err))
	}
	entries, err := pgx.CollectRows(rows, scan)
	if err != nil {
		return nil, nil, fmt.Errorf("read history: %w", database.Redact(err))
	}
	if len(entries) == 0 {
		var found int
		if err := db.QueryRow(ctx, parent, parentID).Scan(&found); err != nil {
			return nil, nil, recordError(err)
		}
	}
	return page(entries, offset)
}

func page[T any](entries []T, offset int) ([]T, *int, error) {
	if len(entries) > HistoryPageSize {
		next := offset + HistoryPageSize
		return entries[:HistoryPageSize], &next, nil
	}
	return entries, nil, nil
}

// Read the current version under the same row lock used for withdrawal.
func editHistory[T any](ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string,
	read func(context.Context, rowReader, pgtype.UUID, bool) (T, string, error), change func(pgx.Tx, T) error) error {
	return database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		old, current, err := read(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if current != version {
			return ErrStaleRecord
		}
		return change(tx, old)
	})
}

type actualDay struct {
	field string
	day   *pgtype.Date
}

// Only check new writes, inside the receipt callback for creates. A retry
// of an older entry must still return its original ID. Undated records
// need no calendar read.
func checkActualDays(ctx context.Context, tx pgx.Tx, days ...actualDay) error {
	var today pgtype.Date
	for _, d := range days {
		if d.day == nil {
			continue
		}
		if !today.Valid {
			if err := tx.QueryRow(ctx, "SELECT evaluated_on FROM public.workshop_calendar").Scan(&today); err != nil {
				return recordError(err)
			}
		}
		if err := validation.ActualDate(d.field, *d.day, today); err != nil {
			return err
		}
	}
	return nil
}
