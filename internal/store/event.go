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

// EventEntry identifies one fleet activity, including all known participants.
type EventEntry struct {
	ID pgtype.UUID `json:"id"`
	vehicle.Event
}

const visibleEvents = " FROM public.events e WHERE e.deleted IS NULL"

// Read the whole event in one snapshot. A stable vehicle order keeps the
// same version across query plans, including when vehicles are re-added.
const eventProjection = eventColumns + `,
    coalesce((SELECT json_agg(r ORDER BY r.vehicle_id) FROM (
        SELECT ` + participantColumns + `,
             (SELECT json_agg(l ORDER BY CASE l.role WHEN 'start' THEN 0 WHEN 'finish' THEN 2 ELSE 1 END,l.odometer_reading_id)
              FROM (SELECT a.odometer_reading_id,a.role FROM public.event_odometer_readings a
                    WHERE a.event_id=p.event_id AND a.vehicle_id=p.vehicle_id AND a.deleted IS NULL) l) AS odometer_readings
        FROM public.event_vehicles p
        JOIN public.vehicles v ON v.id=p.vehicle_id AND v.deleted IS NULL
        WHERE p.event_id=e.id AND p.deleted IS NULL
    ) r), '[]'::json)`
const eventList = "SELECT e.id," + eventProjection + visibleEvents
const eventOrder = " ORDER BY coalesce(e.started_on,e.finished_on,e.planned_start_on,e.planned_finish_on) DESC NULLS LAST,e.id DESC"

func eventFields(e *vehicle.Event) []any {
	return append(eventDest(&e.EventDetails), &e.Vehicles)
}

func scanEvent(row pgx.CollectableRow) (EventEntry, error) {
	var entry EventEntry
	err := row.Scan(append([]any{&entry.ID}, eventFields(&entry.Event)...)...)
	return entry, err
}

// ListEvents lists up to [HistoryPageSize] events from a nonnegative offset,
// including plans without vehicles. Sort by actual start or finish, falling
// back to the plan, latest first and undated last. A nil next offset ends the list.
func ListEvents(ctx context.Context, db *pgxpool.Pool, offset int) ([]EventEntry, *int, error) {
	rows, err := db.Query(ctx, eventList+eventOrder+" LIMIT $1 OFFSET $2", HistoryPageSize+1, offset)
	if err != nil {
		return nil, nil, recordError(err)
	}
	entries, err := pgx.CollectRows(rows, scanEvent)
	if err != nil {
		return nil, nil, recordError(err)
	}
	return page(entries, offset)
}

// EventHistory returns the events for one vehicle in [ListEvents] order.
// Each result includes the other participants. Retired vehicles retain history.
func EventHistory(ctx context.Context, db *pgxpool.Pool, vehicleID pgtype.UUID, offset int) ([]EventEntry, *int, error) {
	const query = eventList + ` AND EXISTS (SELECT FROM public.event_vehicles p
        JOIN public.vehicles v ON v.id=p.vehicle_id AND v.deleted IS NULL
        WHERE p.event_id=e.id AND p.vehicle_id=$1 AND p.deleted IS NULL)` + eventOrder + " LIMIT $2 OFFSET $3"
	return historyPage(ctx, db, vehicleID, offset, query, scanEvent)
}

// Event returns the shared details, participants in vehicle ID order and a
// version covering both. Independently linked records have their own versions.
func Event(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (vehicle.Event, string, error) {
	return event(ctx, db, id, false)
}

func event(ctx context.Context, db rowReader, id pgtype.UUID, lock bool) (vehicle.Event, string, error) {
	const byID = visibleEvents + " AND e.id=$1"
	if lock {
		// Take a fresh snapshot of participation after waiting for a concurrent edit.
		var found int
		if err := db.QueryRow(ctx, "SELECT 1"+byID+" FOR NO KEY UPDATE", id).Scan(&found); err != nil {
			return vehicle.Event{}, "", recordError(err)
		}
	}
	var e vehicle.Event
	if err := db.QueryRow(ctx, "SELECT "+eventProjection+byID, id).Scan(eventFields(&e)...); err != nil {
		return vehicle.Event{}, "", recordError(err)
	}
	version, err := recordVersion(id, eventFingerprint(e))
	return e, version, err
}

// Keep existing receipts and versions usable when the new request describes
// exactly the same single-vehicle record. This encoding is never served.
func eventFingerprint(e vehicle.Event) any {
	if len(e.Vehicles) != 1 || e.Location != nil {
		return e
	}
	p := e.Vehicles[0]
	if p.Planned != nil || p.Attended != nil || p.Notes != "" {
		return e
	}
	var start, finish *pgtype.UUID
	for _, link := range p.OdometerReadings {
		if link.Role == nil {
			return e
		}
		if *link.Role == "start" {
			start = &link.OdometerReadingID
		} else {
			finish = &link.OdometerReadingID
		}
	}
	return struct {
		VehicleID       pgtype.UUID  `json:"vehicle_id"`
		Kind            string       `json:"kind"`
		Name            string       `json:"name"`
		PlannedStartOn  *pgtype.Date `json:"planned_start_on,omitempty"`
		PlannedFinishOn *pgtype.Date `json:"planned_finish_on,omitempty"`
		StartedOn       *pgtype.Date `json:"started_on,omitempty"`
		FinishedOn      *pgtype.Date `json:"finished_on,omitempty"`
		OdometerInID    *pgtype.UUID `json:"odometer_in_id,omitempty"`
		OdometerOutID   *pgtype.UUID `json:"odometer_out_id,omitempty"`
		Notes           string       `json:"notes,omitempty"`
	}{p.VehicleID, e.Kind, e.Name, e.PlannedStartOn, e.PlannedFinishOn, e.StartedOn, e.FinishedOn, start, finish, e.Notes}
}

// CreateEvent records an activity and any known participants atomically.
// Retrying the original submission returns the same ID even after edits.
func CreateEvent(ctx context.Context, db *pgxpool.Pool, actor, key pgtype.UUID, e vehicle.Event) (pgtype.UUID, error) {
	if err := e.Validate(); err != nil {
		return pgtype.UUID{}, err
	}
	if e.Vehicles == nil {
		e.Vehicles = []vehicle.EventVehicle{}
	}
	return database.CreateRecord(ctx, db, actor, key, "POST /api/v1/events", eventFingerprint(e), func(tx pgx.Tx, id pgtype.UUID) error {
		return saveEvent(ctx, tx, id, nil, e, eventInsert)
	})
}

// ReplaceEvent saves all participants and shared details at the version
// from [Event]. Supply an explicit empty list to clear participation.
// Active linked records must be corrected before removing their vehicle.
func ReplaceEvent(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, e vehicle.Event) error {
	if err := e.Validate(); err != nil {
		return err
	}
	if e.Vehicles == nil {
		return validation.Error("supply the complete vehicles list when replacing an event")
	}
	return editHistory(ctx, db, actor, id, version, event, func(tx pgx.Tx, old vehicle.Event) error {
		return saveEvent(ctx, tx, id, old.Vehicles, e, eventUpdate)
	})
}

func saveEvent(ctx context.Context, tx pgx.Tx, id pgtype.UUID, old []vehicle.EventVehicle, e vehicle.Event, query string) error {
	if err := checkActualDays(ctx, tx, actualDay{"started_on", e.StartedOn}, actualDay{"finished_on", e.FinishedOn}); err != nil {
		return err
	}
	if err := checkReplacementSize(e, MaxRecordBytes, "the complete event must fit in 64 KiB"); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, query, eventArgs(id, e.EventDetails)...); err != nil {
		return recordError(err)
	}
	remaining := make(map[pgtype.UUID]vehicle.EventVehicle, len(old))
	for _, p := range old {
		remaining[p.VehicleID] = p
	}
	for _, p := range e.Vehicles {
		if err := saveParticipant(ctx, tx, id, remaining[p.VehicleID], p); err != nil {
			return err
		}
		delete(remaining, p.VehicleID)
	}
	for vehicleID, p := range remaining {
		if err := saveEventReadings(ctx, tx, id, vehicleID, p.OdometerReadings, nil); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE public.event_vehicles SET deleted=now()
            WHERE event_id=$1 AND vehicle_id=$2 AND deleted IS NULL AND NOT EXISTS
            (SELECT FROM public.active_event_references WHERE event_id=$1 AND vehicle_id=$2)`, id, vehicleID)
		if err != nil {
			return recordError(err)
		}
		if tag.RowsAffected() == 0 {
			return validation.Error("unlink active records before removing their vehicle from the event")
		}
	}
	return nil
}

func saveParticipant(ctx context.Context, tx pgx.Tx, id pgtype.UUID, old, p vehicle.EventVehicle) error {
	if err := lockVehicle(ctx, tx, p.VehicleID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, participantUpsert, participantArgs(id, p.Participation)...); err != nil {
		return recordError(err)
	}
	return saveEventReadings(ctx, tx, id, p.VehicleID, old.OdometerReadings, p.OdometerReadings)
}

// WithdrawEvent hides the activity and its attachments at the version from
// [Event]. Correct or withdraw active references first.
func WithdrawEvent(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string) error {
	return withdraw(ctx, db, actor, id, version, event, `UPDATE public.events SET deleted=now()
        WHERE id=$1 AND NOT EXISTS (SELECT FROM public.active_event_references WHERE event_id=$1)`)
}

// Hold the event through commit. Check participation in a fresh snapshot
// after waiting for an editor who may have removed this vehicle.
func checkEventLink(ctx context.Context, tx pgx.Tx, vehicleID pgtype.UUID, old, next *pgtype.UUID) error {
	if next == nil || sameID(old, next) {
		return nil
	}
	const detail = "event_id must identify a retained event on this vehicle"
	if err := requireLink(tx.QueryRow(ctx, "SELECT 1"+visibleEvents+" AND e.id=$1 FOR SHARE", next), detail); err != nil {
		return err
	}
	return requireLink(tx.QueryRow(ctx, `SELECT 1 FROM public.event_vehicles
        WHERE vehicle_id=$1 AND event_id=$2 AND deleted IS NULL`, vehicleID, next), detail)
}
