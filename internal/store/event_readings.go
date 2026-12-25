package store

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/vehicle"
)

// Both event lookups use actual local dates and the same attendance rule.
// Earlier records have neither flag. A plan alone cannot confirm attendance.
const eventWindow = `SELECT ev.vehicle_id,e.started_on,e.finished_on
    FROM public.event_vehicles ev JOIN public.events e ON e.id=ev.event_id
    WHERE e.id=$1 AND e.deleted IS NULL AND ev.deleted IS NULL
        AND (ev.attended OR (ev.attended IS NULL AND ev.planned IS NULL))`

// EventReadings lists readings by observation day between both actual event
// dates, inclusive. Missing dates yield no matches. Overlapping events can
// show the same reading. Explicit links on [Event] are independent of this
// lookup. Ordering and pagination follow [ReadingHistory].
func EventReadings(ctx context.Context, db *pgxpool.Pool, eventID pgtype.UUID, offset int) ([]ReadingEntry, *int, error) {
	const query = readingQuery + ` AND EXISTS (SELECT FROM (` + eventWindow + `) w
        WHERE w.vehicle_id=r.vehicle_id AND r.observed_on BETWEEN w.started_on AND w.finished_on)` + readingOrder
	return historyPageFor(ctx, db, eventID, offset, query, "SELECT 1"+visibleEvents+" AND e.id=$1", scanHistoryReading)
}

// Withdraw removed links before assigning replacement boundaries. Reactivate
// an identical link in place so it retains its original attribution.
func saveEventReadings(ctx context.Context, tx pgx.Tx, id, vehicleID pgtype.UUID, old, next []vehicle.EventReading) error {
	type key struct {
		reading pgtype.UUID
		role    pgtype.Text
	}
	identity := func(r vehicle.EventReading) key {
		k := key{reading: r.OdometerReadingID}
		if r.Role != nil {
			k.role = pgtype.Text{String: *r.Role, Valid: true}
		}
		return k
	}
	added := make(map[key]bool, len(next))
	for _, link := range next {
		added[identity(link)] = true
	}
	for _, link := range old {
		k := identity(link)
		if added[k] {
			delete(added, k)
			continue
		}
		if _, err := tx.Exec(ctx, `UPDATE public.event_odometer_readings SET deleted=now()
            WHERE event_id=$1 AND vehicle_id=$2 AND odometer_reading_id=$3 AND role IS NOT DISTINCT FROM $4 AND deleted IS NULL`,
			id, vehicleID, k.reading, k.role); err != nil {
			return recordError(err)
		}
	}
	for k := range added {
		if err := checkReadingLink(ctx, tx, vehicleID, nil, &k.reading, "odometer_reading_id"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO public.event_odometer_readings(event_id,vehicle_id,odometer_reading_id,role)
            VALUES ($1,$2,$3,$4) ON CONFLICT (event_id,vehicle_id,odometer_reading_id,role) DO UPDATE SET deleted=NULL`,
			id, vehicleID, k.reading, k.role); err != nil {
			return recordError(err)
		}
	}
	return nil
}
