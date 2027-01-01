package store

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/media"
	"github.com/nugget/shadetree/internal/validation"
)

// CreateAttachment links one existing original to a visible history record.
// A retry returns the original link ID. A new key for the same pair returns
// a [validation.Error] while that link is active.
func CreateAttachment(ctx context.Context, db *pgxpool.Pool, actor, key pgtype.UUID, a media.HistoryAttachment) (pgtype.UUID, error) {
	if err := a.Validate(); err != nil {
		return pgtype.UUID{}, err
	}
	return database.CreateRecord(ctx, db, actor, key, "POST /api/v1/media-attachments", a, func(tx pgx.Tx, id pgtype.UUID) error {
		return insertAttachment(ctx, tx, id, a)
	})
}

// A link saved with its parent gets a separate ID from PostgreSQL.
func insertAttachment(ctx context.Context, tx pgx.Tx, id pgtype.UUID, a media.HistoryAttachment) error {
	if err := lockEndpoints(ctx, tx, a); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, attachmentInsert, attachmentArgs(id, a)...)
	return recordError(err)
}

// Foreign keys survive withdrawal. Hold both endpoints and the vehicle
// through commit so an edit cannot reach a newly hidden record.
func lockEndpoints(ctx context.Context, tx pgx.Tx, a media.HistoryAttachment) error {
	if err := requireLink(tx.QueryRow(ctx, `SELECT 1 FROM public.media WHERE id=$1 AND deleted IS NULL FOR SHARE`, a.MediaID),
		"media_id must identify an available original"); err != nil {
		return err
	}
	switch {
	case a.TireID != nil:
		return requireLink(tx.QueryRow(ctx, "SELECT 1 FROM public.tires WHERE id=$1 AND deleted IS NULL FOR SHARE", a.TireID),
			"tire_id must identify an available record")
	case a.TireMountingID != nil:
		return requireLink(tx.QueryRow(ctx, "SELECT 1 FROM public.tire_mountings WHERE id=$1 AND deleted IS NULL FOR SHARE", a.TireMountingID),
			"tire_mounting_id must identify an available record")
	case a.ExpenseID != nil:
		return requireLink(tx.QueryRow(ctx, "SELECT 1"+visibleExpense+" AND x.id=$1 FOR SHARE", a.ExpenseID),
			"expense_id must identify an available record")
	case a.EventID != nil:
		return requireLink(tx.QueryRow(ctx, "SELECT 1"+visibleEvents+" AND e.id=$1 FOR SHARE", a.EventID),
			"event_id must identify an available record")
	case a.LogbookEntryID != nil:
		return requireLink(tx.QueryRow(ctx, "SELECT 1"+visibleLogbook+" AND l.id=$1 FOR SHARE", a.LogbookEntryID),
			"logbook_entry_id must identify an available record")
	case a.ServiceScheduleID != nil:
		return requireLink(tx.QueryRow(ctx, "SELECT 1"+visibleSchedules+" AND p.id=$1 FOR SHARE", a.ServiceScheduleID),
			"service_schedule_id must identify an available record")
	case a.MeasurementSetID != nil:
		return requireLink(tx.QueryRow(ctx, "SELECT 1"+visibleSets+" AND s.id=$1 FOR SHARE", a.MeasurementSetID),
			"measurement_set_id must identify an available record")
	case a.MeasurementID != nil:
		// Corrections and withdrawals lock the set first. Check the reading
		// in a fresh snapshot in case it was withdrawn while we waited.
		var setID pgtype.UUID
		err := tx.QueryRow(ctx, "SELECT s.id"+visibleSets+`
            AND s.id=(SELECT measurement_set_id FROM public.measurements WHERE id=$1)
            FOR SHARE OF s,v`, a.MeasurementID).Scan(&setID)
		if err != nil {
			return linkError(err, "measurement_id must identify an available reading")
		}
		return requireLink(tx.QueryRow(ctx, `SELECT 1 FROM public.measurements
            WHERE id=$1 AND measurement_set_id=$2 AND deleted IS NULL FOR SHARE`, a.MeasurementID, setID),
			"measurement_id must identify an available reading")
	case a.FuelFillID != nil:
		return requireLink(tx.QueryRow(ctx, `SELECT 1 FROM public.fuel_fills f
            JOIN public.vehicles v ON v.id=f.vehicle_id
            WHERE f.id=$1 AND f.deleted IS NULL AND v.deleted IS NULL FOR SHARE`, a.FuelFillID),
			"fuel_fill_id must identify an available record")
	case a.WorkRecordID != nil:
		return requireLink(tx.QueryRow(ctx, `SELECT 1 FROM public.work_records w
            JOIN public.vehicles v ON v.id=w.vehicle_id
            WHERE w.id=$1 AND w.deleted IS NULL AND v.deleted IS NULL FOR SHARE`, a.WorkRecordID),
			"work_record_id must identify an available record")
	case a.SquawkID != nil:
		return requireLink(tx.QueryRow(ctx, `SELECT 1 FROM public.squawks q
            JOIN public.vehicles v ON v.id=q.vehicle_id
            WHERE q.id=$1 AND q.deleted IS NULL AND v.deleted IS NULL FOR SHARE`, a.SquawkID),
			"squawk_id must identify an available record")
	case a.RegistrationID != nil:
		return requireLink(tx.QueryRow(ctx, `SELECT 1 FROM public.registrations g
            JOIN public.vehicles v ON v.id=g.vehicle_id
            WHERE g.id=$1 AND g.deleted IS NULL AND v.deleted IS NULL FOR SHARE`, a.RegistrationID),
			"registration_id must identify an available record")
	case a.OdometerReadingID != nil:
		return requireLink(tx.QueryRow(ctx, `SELECT 1 FROM public.odometer_readings r
            JOIN public.vehicles v ON v.id=r.vehicle_id
            WHERE r.id=$1 AND r.deleted IS NULL AND v.deleted IS NULL FOR SHARE`, a.OdometerReadingID),
			"odometer_reading_id must identify an available record")
	default:
		return lockVehicle(ctx, tx, *a.VehicleID)
	}
}

// AttachmentEntry identifies one use of an original in vehicle history.
// The same original may appear several times with different captions.
type AttachmentEntry struct {
	ID pgtype.UUID `json:"id"`
	media.HistoryAttachment
	Original Original `json:"original"`
}

const attachmentSources = `
    FROM public.media_attachments a
    JOIN public.media m ON m.id=a.media_id
    LEFT JOIN public.expenses ex ON ex.id=a.expense_id AND ex.deleted IS NULL
    LEFT JOIN public.events e ON e.id=a.event_id AND e.deleted IS NULL
    LEFT JOIN public.logbook_entries l ON l.id=a.logbook_entry_id AND l.deleted IS NULL
    LEFT JOIN public.fuel_fills f ON f.id=a.fuel_fill_id AND f.deleted IS NULL
    LEFT JOIN public.odometer_readings r ON r.id=a.odometer_reading_id AND r.deleted IS NULL
    LEFT JOIN public.registrations g ON g.id=a.registration_id AND g.deleted IS NULL
    LEFT JOIN public.work_records w ON w.id=a.work_record_id AND w.deleted IS NULL
    LEFT JOIN public.squawks q ON q.id=a.squawk_id AND q.deleted IS NULL
    LEFT JOIN public.service_schedules p ON p.id=a.service_schedule_id AND p.deleted IS NULL
    LEFT JOIN public.measurements x ON x.id=a.measurement_id AND x.deleted IS NULL
    LEFT JOIN public.measurement_sets s ON s.id=coalesce(a.measurement_set_id,x.measurement_set_id) AND s.deleted IS NULL
    LEFT JOIN public.tire_mountings tm ON tm.id=a.tire_mounting_id AND tm.deleted IS NULL
    LEFT JOIN public.tires t ON t.id=coalesce(a.tire_id,tm.tire_id) AND t.deleted IS NULL
    LEFT JOIN public.vehicles v ON v.id=coalesce(a.vehicle_id,f.vehicle_id,r.vehicle_id,g.vehicle_id,w.vehicle_id,q.vehicle_id,s.vehicle_id,p.vehicle_id,l.vehicle_id,ex.vehicle_id)`

const attachmentVisibility = `
    WHERE (e.id IS NOT NULL OR t.id IS NOT NULL OR (v.id IS NOT NULL AND v.deleted IS NULL)) AND a.deleted IS NULL AND m.deleted IS NULL`

const visibleAttachments = attachmentSources + attachmentVisibility

// A tire follows every vehicle that used it. A mounting follows only
// installations of that pairing. Share the rule in both directions.
const tireVehicles = `SELECT car.id FROM public.wheel_installations i
    JOIN public.tire_mountings b ON b.id=i.tire_mounting_id
    JOIN public.vehicles car ON car.id=i.vehicle_id
    WHERE car.deleted IS NULL AND i.deleted IS NULL AND b.deleted IS NULL
    AND b.tire_id=t.id AND (a.tire_id IS NOT NULL OR b.id=a.tire_mounting_id)`

// An event file is visible before the first vehicle is known. It appears
// once per link in each participant's history, including preparation.
const eventVehicles = `SELECT car.id FROM public.event_vehicles ev
    JOIN public.vehicles car ON car.id=ev.vehicle_id
    WHERE ev.event_id=e.id AND ev.deleted IS NULL AND car.deleted IS NULL`

// Stop once the file is ambiguous. Repeated links on one car count once.
const singleMediaVehicle = `SELECT any_value(id) FROM (
    SELECT DISTINCT linked.id` + attachmentSources + `
    CROSS JOIN LATERAL (
        SELECT v.id WHERE v.id IS NOT NULL
        UNION ALL ` + tireVehicles + `
        UNION ALL ` + eventVehicles + `
    ) linked` + attachmentVisibility + ` AND a.media_id=$1 LIMIT 2
) vehicles HAVING count(*)=1`

const attachmentList = "SELECT a.id," + attachmentColumns + "," + originalColumns + visibleAttachments
const attachmentOrder = " ORDER BY a.added DESC,a.id DESC LIMIT $2 OFFSET $3"

func scanAttachment(row pgx.CollectableRow) (AttachmentEntry, error) {
	var entry AttachmentEntry
	dest := append([]any{&entry.ID}, attachmentDest(&entry.HistoryAttachment)...)
	err := row.Scan(append(dest, originalDest(&entry.Original)...)...)
	return entry, err
}

// AttachmentHistory lists a vehicle's direct and linked evidence, newest
// first. Tire and mounting evidence appears once per link on each vehicle
// that used it. A nil next offset ends the [HistoryPageSize] pages.
func AttachmentHistory(ctx context.Context, db *pgxpool.Pool, vehicleID pgtype.UUID, offset int) ([]AttachmentEntry, *int, error) {
	const query = attachmentList + ` AND (v.id=$1 OR (t.id IS NOT NULL AND EXISTS(` +
		tireVehicles + ` AND car.id=$1)) OR EXISTS(` + eventVehicles + ` AND car.id=$1))` + attachmentOrder
	return historyPage(ctx, db, vehicleID, offset, query, scanAttachment)
}

// EventAttachments lists evidence attached directly to the event, including
// events with no vehicles. Pagination and order match [AttachmentHistory].
func EventAttachments(ctx context.Context, db *pgxpool.Pool, eventID pgtype.UUID, offset int) ([]AttachmentEntry, *int, error) {
	return historyPageFor(ctx, db, eventID, offset, attachmentList+" AND e.id=$1"+attachmentOrder,
		"SELECT 1"+visibleEvents+" AND e.id=$1", scanAttachment)
}

// FillAttachments lists visible originals linked directly to a purchase.
// Pagination and order match [AttachmentHistory].
func FillAttachments(ctx context.Context, db *pgxpool.Pool, fillID pgtype.UUID, offset int) ([]AttachmentEntry, *int, error) {
	const parent = "SELECT 1 FROM public.fuel_fill_prices WHERE fuel_fill_id=$1"
	return historyPageFor(ctx, db, fillID, offset, attachmentList+" AND a.fuel_fill_id=$1"+attachmentOrder, parent, scanAttachment)
}

// TireAttachments lists evidence for a tire and all its mountings, even
// before use on a vehicle. Pagination and order match [AttachmentHistory].
func TireAttachments(ctx context.Context, db *pgxpool.Pool, tireID pgtype.UUID, offset int) ([]AttachmentEntry, *int, error) {
	return historyPageFor(ctx, db, tireID, offset, attachmentList+" AND t.id=$1"+attachmentOrder,
		"SELECT 1 FROM public.tires WHERE id=$1 AND deleted IS NULL", scanAttachment)
}

// Attachment returns a visible link and its version for [ReplaceAttachment].
func Attachment(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (media.HistoryAttachment, string, error) {
	return attachment(ctx, db, id, false)
}

func attachment(ctx context.Context, db rowReader, id pgtype.UUID, lock bool) (media.HistoryAttachment, string, error) {
	query := "SELECT " + attachmentColumns + visibleAttachments + " AND a.id=$1"
	if lock {
		query += " FOR NO KEY UPDATE OF a"
	}
	var a media.HistoryAttachment
	err := db.QueryRow(ctx, query, id).Scan(attachmentDest(&a)...)
	if err != nil {
		return media.HistoryAttachment{}, "", recordError(err)
	}
	version, err := recordVersion(id, a)
	return a, version, err
}

// ReplaceAttachment corrects a caption at the version from [Attachment].
// The original and target IDs must match. Omit the caption to clear it.
func ReplaceAttachment(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, a media.HistoryAttachment) error {
	if err := a.Validate(); err != nil {
		return err
	}
	return database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		old, current, err := attachment(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if current != version {
			return ErrStaleRecord
		}
		if old.MediaID != a.MediaID || !sameID(old.VehicleID, a.VehicleID) ||
			!sameID(old.OdometerReadingID, a.OdometerReadingID) || !sameID(old.FuelFillID, a.FuelFillID) ||
			!sameID(old.RegistrationID, a.RegistrationID) || !sameID(old.WorkRecordID, a.WorkRecordID) ||
			!sameID(old.SquawkID, a.SquawkID) || !sameID(old.MeasurementSetID, a.MeasurementSetID) ||
			!sameID(old.MeasurementID, a.MeasurementID) || !sameID(old.ServiceScheduleID, a.ServiceScheduleID) ||
			!sameID(old.EventID, a.EventID) || !sameID(old.LogbookEntryID, a.LogbookEntryID) ||
			!sameID(old.TireID, a.TireID) || !sameID(old.TireMountingID, a.TireMountingID) ||
			!sameID(old.ExpenseID, a.ExpenseID) {
			return validation.Error("attachment media and target cannot change")
		}
		if err := lockEndpoints(ctx, tx, a); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, attachmentUpdate, attachmentArgs(id, a)...)
		return recordError(err)
	})
}

func sameID(first, second *pgtype.UUID) bool {
	return first == second || (first != nil && second != nil && *first == *second)
}
