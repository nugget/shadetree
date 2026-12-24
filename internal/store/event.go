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

// EventEntry identifies a planned or historical activity in vehicle history.
type EventEntry struct {
	ID pgtype.UUID `json:"id"`
	vehicle.Event
}

const visibleEvents = ` FROM public.events e JOIN public.vehicles v ON v.id=e.vehicle_id
    WHERE e.deleted IS NULL AND v.deleted IS NULL`

// EventHistory lists up to [HistoryPageSize] activities from a nonnegative
// offset. Sort by actual start or finish, falling back to the plan, latest
// first and undated last. A nil next offset marks the last page.
func EventHistory(ctx context.Context, db *pgxpool.Pool, vehicleID pgtype.UUID, offset int) ([]EventEntry, *int, error) {
	const query = "SELECT e.id," + eventColumns + visibleEvents + ` AND e.vehicle_id=$1
        ORDER BY coalesce(e.started_on,e.finished_on,e.planned_start_on,e.planned_finish_on) DESC NULLS LAST,
            e.id DESC LIMIT $2 OFFSET $3`
	return historyPage(ctx, db, vehicleID, offset, query, func(row pgx.CollectableRow) (EventEntry, error) {
		var entry EventEntry
		err := row.Scan(append([]any{&entry.ID}, eventDest(&entry.Event)...)...)
		return entry, err
	})
}

// Event returns the editable activity and its version for correction or withdrawal.
// Changing linked history independently leaves this version intact.
func Event(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (vehicle.Event, string, error) {
	return event(ctx, db, id, false)
}

func event(ctx context.Context, db rowReader, id pgtype.UUID, lock bool) (vehicle.Event, string, error) {
	const visible = visibleEvents + " AND e.id=$1"
	query := "SELECT " + eventColumns + visible
	if lock {
		query += " FOR NO KEY UPDATE OF e FOR SHARE OF v"
	}
	var e vehicle.Event
	if err := db.QueryRow(ctx, query, id).Scan(eventDest(&e)...); err != nil {
		return vehicle.Event{}, "", historyReadError(ctx, db, id, lock, visible, err)
	}
	version, err := recordVersion(id, e)
	return e, version, err
}

// CreateEvent records a plan or actual trip without filing work requests.
// Retrying the original submission returns the same ID even after edits.
func CreateEvent(ctx context.Context, db *pgxpool.Pool, actor, key pgtype.UUID, e vehicle.Event) (pgtype.UUID, error) {
	if err := e.Validate(); err != nil {
		return pgtype.UUID{}, err
	}
	return database.CreateRecord(ctx, db, actor, key, "POST /api/v1/events", e, func(tx pgx.Tx, id pgtype.UUID) error {
		if err := lockVehicle(ctx, tx, e.VehicleID); err != nil {
			return err
		}
		return saveEvent(ctx, tx, id, vehicle.Event{}, e, eventInsert)
	})
}

func saveEvent(ctx context.Context, tx pgx.Tx, id pgtype.UUID, old, e vehicle.Event, query string) error {
	if err := checkActualDays(ctx, tx, actualDay{"started_on", e.StartedOn}, actualDay{"finished_on", e.FinishedOn}); err != nil {
		return err
	}
	if err := checkReadingLink(ctx, tx, e.VehicleID, old.OdometerInID, e.OdometerInID, "odometer_in_id"); err != nil {
		return err
	}
	if err := checkReadingLink(ctx, tx, e.VehicleID, old.OdometerOutID, e.OdometerOutID, "odometer_out_id"); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, query, eventArgs(id, e)...)
	return recordError(err)
}

// ReplaceEvent saves a complete plan and actual dates at the version from
// [Event]. Rescheduling or finishing never alters linked squawks.
func ReplaceEvent(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, e vehicle.Event) error {
	if err := e.Validate(); err != nil {
		return err
	}
	return editHistory(ctx, db, actor, id, version, event, func(tx pgx.Tx, old vehicle.Event) error {
		if old.VehicleID != e.VehicleID {
			return validation.Error("use PATCH to change vehicle_id")
		}
		return saveEvent(ctx, tx, id, old, e, eventUpdate)
	})
}

// ReassignEvent moves an activity and its files at the version from [Event].
// Linked history and odometer checkpoints prevent the move.
func ReassignEvent(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, move vehicle.Reassignment) error {
	return editHistory(ctx, db, actor, id, version, event, func(tx pgx.Tx, old vehicle.Event) error {
		if old.OdometerInID != nil || old.OdometerOutID != nil {
			return validation.Error("unlink both checkpoints before changing vehicles")
		}
		return moveLinkedRecord(ctx, tx, id, old.VehicleID, move.VehicleID, "UPDATE public.events SET vehicle_id=$1 WHERE id=$2")
	})
}

// WithdrawEvent hides the activity and its attachments at the version from
// [Event]. Correct or withdraw active references first.
func WithdrawEvent(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string) error {
	return withdraw(ctx, db, actor, id, version, event, `UPDATE public.events SET deleted=now()
        WHERE id=$1 AND NOT EXISTS (SELECT FROM public.active_event_references WHERE event_id=$1)`)
}

// Hold a new link through commit so the withdrawal check sees it. Preparation
// and follow-up on the same vehicle can fall outside the event dates.
func checkEventLink(ctx context.Context, tx pgx.Tx, vehicleID pgtype.UUID, old, next *pgtype.UUID) error {
	if next == nil || sameID(old, next) {
		return nil
	}
	return requireLink(tx.QueryRow(ctx, `SELECT 1 FROM public.events
        WHERE vehicle_id=$1 AND id=$2 AND deleted IS NULL FOR SHARE`, vehicleID, next),
		"event_id must identify a retained event on this vehicle")
}
