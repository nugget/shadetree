package store

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/validation"
	"github.com/nugget/shadetree/internal/vehicle"
)

// LogbookItem identifies a dated contribution in vehicle history.
type LogbookItem struct {
	ID pgtype.UUID `json:"id"`
	vehicle.LogbookEntry
}

const visibleLogbook = ` FROM public.logbook_entries l JOIN public.vehicles v ON v.id=l.vehicle_id
    WHERE l.deleted IS NULL AND v.deleted IS NULL`

// LogbookHistory lists up to [HistoryPageSize] entries from a nonnegative
// offset, newest local day first, timed entries before date-only entries on
// that day. A nil next offset marks the last page.
func LogbookHistory(ctx context.Context, db *pgxpool.Pool, vehicleID pgtype.UUID, offset int) ([]LogbookItem, *int, error) {
	const query = "SELECT l.id," + logbookColumns + visibleLogbook + ` AND l.vehicle_id=$1
        ORDER BY l.occurred_on DESC,l.occurred_at DESC NULLS LAST,l.id DESC LIMIT $2 OFFSET $3`
	return historyPage(ctx, db, vehicleID, offset, query, func(row pgx.CollectableRow) (LogbookItem, error) {
		var entry LogbookItem
		err := row.Scan(append([]any{&entry.ID}, logbookDest(&entry.LogbookEntry)...)...)
		return entry, err
	})
}

// LogbookEntry returns the editable contribution and its version for correction or withdrawal.
func LogbookEntry(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (vehicle.LogbookEntry, string, error) {
	return logbook(ctx, db, id, false)
}

func logbook(ctx context.Context, db rowReader, id pgtype.UUID, lock bool) (vehicle.LogbookEntry, string, error) {
	const visible = visibleLogbook + " AND l.id=$1"
	query := "SELECT " + logbookColumns + visible
	if lock {
		query += " FOR NO KEY UPDATE OF l FOR SHARE OF v"
	}
	var e vehicle.LogbookEntry
	if err := db.QueryRow(ctx, query, id).Scan(logbookDest(&e)...); err != nil {
		return vehicle.LogbookEntry{}, "", historyReadError(ctx, db, id, lock, visible, err)
	}
	version, err := recordVersion(id, e)
	return e, version, err
}

// CreateLogbookEntry records a contribution, optionally crediting an active
// account as author. Retrying the original submission returns its first ID.
func CreateLogbookEntry(ctx context.Context, db *pgxpool.Pool, actor, key pgtype.UUID, e vehicle.LogbookEntry) (pgtype.UUID, error) {
	if err := e.Validate(); err != nil {
		return pgtype.UUID{}, err
	}
	return database.CreateRecord(ctx, db, actor, key, "POST /api/v1/logbook-entries", e, func(tx pgx.Tx, id pgtype.UUID) error {
		if err := lockVehicle(ctx, tx, e.VehicleID); err != nil {
			return err
		}
		return saveLogbook(ctx, tx, id, vehicle.LogbookEntry{}, e, logbookInsert)
	})
}

func saveLogbook(ctx context.Context, tx pgx.Tx, id pgtype.UUID, old, e vehicle.LogbookEntry, query string) error {
	if err := checkActualDays(ctx, tx, actualDay{"occurred_on", &e.OccurredOn}); err != nil {
		return err
	}
	if err := checkReadingLink(ctx, tx, e.VehicleID, old.OdometerReadingID, e.OdometerReadingID, "odometer_reading_id"); err != nil {
		return err
	}
	if err := checkEventLink(ctx, tx, e.VehicleID, old.EventID, e.EventID); err != nil {
		return err
	}
	if e.AuthorID != nil && !sameID(old.AuthorID, e.AuthorID) {
		if err := requireLink(tx.QueryRow(ctx, "SELECT 1 FROM public.users WHERE id=$1 AND disabled IS NULL", e.AuthorID),
			"author_id must identify an enabled account"); err != nil {
			return err
		}
	}
	e.TimeZone = sourceZone(e.OccurredAt, e.TimeZone)
	_, err := tx.Exec(ctx, query, logbookArgs(id, e)...)
	return recordError(err)
}

// ReplaceLogbookEntry corrects a contribution at the version from [LogbookEntry].
// An existing author credit can remain after the account is disabled.
func ReplaceLogbookEntry(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, e vehicle.LogbookEntry) error {
	if err := e.Validate(); err != nil {
		return err
	}
	return editHistory(ctx, db, actor, id, version, logbook, func(tx pgx.Tx, old vehicle.LogbookEntry) error {
		if old.VehicleID != e.VehicleID {
			return validation.Error("use PATCH to change vehicle_id")
		}
		return saveLogbook(ctx, tx, id, old, e, logbookUpdate)
	})
}

// ReassignLogbookEntry moves a contribution and its evidence at the
// version from [LogbookEntry]. Unlink its event and odometer first.
func ReassignLogbookEntry(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, move vehicle.Reassignment) error {
	return editHistory(ctx, db, actor, id, version, logbook, func(tx pgx.Tx, old vehicle.LogbookEntry) error {
		if old.OdometerReadingID != nil || old.EventID != nil {
			return validation.Error("unlink the reading and event before changing vehicles")
		}
		return moveLinkedRecord(ctx, tx, id, old.VehicleID, move.VehicleID, "UPDATE public.logbook_entries SET vehicle_id=$1 WHERE id=$2")
	})
}

// WithdrawLogbookEntry hides a contribution and its attachments at the
// version from [LogbookEntry]. Original files remain available.
func WithdrawLogbookEntry(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string) error {
	return withdraw(ctx, db, actor, id, version, logbook, "UPDATE public.logbook_entries SET deleted=now() WHERE id=$1")
}
