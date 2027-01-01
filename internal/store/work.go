package store

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/validation"
	"github.com/nugget/shadetree/internal/vehicle"
	"github.com/nugget/shadetree/internal/work"
)

// WorkEntry identifies one visit in vehicle history, including open jobs.
type WorkEntry struct {
	ID pgtype.UUID `json:"id"`
	work.Record
}

// Read all visit lists in the same statement as the visit. Order links by
// target and cost splits by assigned ID to keep the version stable on reads.
const visitLinks = `,
    (SELECT jsonb_agg(jsonb_build_object('service_id',service_id,'notes',notes,
            'service_schedule_id',service_schedule_id,'occurrence',occurrence) ORDER BY service_id)
        FROM public.work_record_services WHERE work_record_id=w.id AND deleted IS NULL),
    (SELECT jsonb_agg(user_id ORDER BY user_id)
        FROM public.work_record_technicians WHERE work_record_id=w.id AND deleted IS NULL),
    (SELECT jsonb_agg(jsonb_build_object('squawk_id',squawk_id,'outcome',outcome) ORDER BY squawk_id)
        FROM public.work_record_squawks WHERE work_record_id=w.id AND deleted IS NULL),
    (SELECT json_agg(json_build_object('amount',amount,'work_kind',work_kind,'expected',expected) ORDER BY id)
        FROM public.work_record_splits WHERE work_record_id=w.id AND deleted IS NULL)`

const visibleWork = ` FROM public.work_records w JOIN public.vehicles v ON v.id=w.vehicle_id
    WHERE w.deleted IS NULL AND v.deleted IS NULL`

const visitByID = "SELECT " + visitColumns + visitLinks + visibleWork + " AND w.id=$1"

func recordDest(r *work.Record) []any {
	return append(visitDest(&r.Visit), &r.Services, &r.Technicians, &r.Squawks, &r.Splits)
}

// WorkHistory lists up to [HistoryPageSize] visits, newest completion or
// start first and undated last. A nil next offset marks the last page.
func WorkHistory(ctx context.Context, db *pgxpool.Pool, vehicleID pgtype.UUID, offset int) ([]WorkEntry, *int, error) {
	const query = "SELECT w.id," + visitColumns + visitLinks + visibleWork + ` AND w.vehicle_id=$1
        ORDER BY coalesce(w.completed_on,w.started_on) DESC NULLS LAST,w.id DESC LIMIT $2 OFFSET $3`
	return historyPage(ctx, db, vehicleID, offset, query, scanVisit)
}

func scanVisit(row pgx.CollectableRow) (WorkEntry, error) {
	var entry WorkEntry
	err := row.Scan(append([]any{&entry.ID}, recordDest(&entry.Record)...)...)
	return entry, err
}

// ServiceCredit identifies one performance on a completed visit. The meter
// ID refers to the outgoing reading when present, otherwise the intake.
// A synthetic checkpoint retains its ID and origin but supplies no distance.
// An explicit schedule and occurrence identify a fixed or one-time milestone.
// WorkRecordServiceID identifies the performed service for tire mountings.
type ServiceCredit struct {
	ServiceName         string          `json:"service_name"`
	Reading             *pgtype.Numeric `json:"reading,omitempty"`
	Unit                *string         `json:"unit,omitempty"`
	ObservedOn          *pgtype.Date    `json:"observed_on,omitempty"`
	ReadingOrigin       *string         `json:"reading_origin,omitempty"`
	WorkRecordID        pgtype.UUID     `json:"work_record_id"`
	ServiceID           pgtype.UUID     `json:"service_id"`
	CompletedOn         pgtype.Date     `json:"completed_on"`
	OdometerReadingID   *pgtype.UUID    `json:"odometer_reading_id,omitempty"`
	Notes               string          `json:"notes,omitempty"`
	ServiceScheduleID   *pgtype.UUID    `json:"service_schedule_id,omitempty"`
	Occurrence          *int32          `json:"occurrence,omitempty"`
	WorkRecordServiceID pgtype.UUID     `json:"work_record_service_id"`
}

// ServiceCredits lists up to [HistoryPageSize] performances by completion
// date, newest first. An empty lamp includes all services. Otherwise the
// current catalog symbol selects a built-in group, "service" for the wrench,
// or one custom symbol by service UUID. Retired services retain their credit.
// A nil next offset marks the last page.
func ServiceCredits(ctx context.Context, db *pgxpool.Pool, vehicleID pgtype.UUID, offset int, lamp string) ([]ServiceCredit, *int, error) {
	const query = `SELECT w.id,s.service_id,w.completed_on,coalesce(w.odometer_out_id,w.odometer_in_id),s.notes,s.service_schedule_id,s.occurrence,s.id,
            k.name,CASE WHEN m.origin IS DISTINCT FROM 'synthetic' THEN m.reading END,m.unit,m.observed_on,m.origin
        FROM public.work_records w JOIN public.vehicles v ON v.id=w.vehicle_id
        JOIN public.work_record_services s ON s.work_record_id=w.id
        JOIN public.services k ON k.id=s.service_id
        LEFT JOIN public.odometer_readings m ON m.id=coalesce(w.odometer_out_id,w.odometer_in_id) AND m.vehicle_id=w.vehicle_id AND m.deleted IS NULL
        WHERE w.vehicle_id=$1 AND w.completed_on IS NOT NULL AND w.deleted IS NULL AND v.deleted IS NULL AND s.deleted IS NULL
          AND ($4::text='' OR $4=CASE WHEN k.indicator_png IS NOT NULL THEN k.id::text ELSE coalesce(k.indicator,'service') END)
        ORDER BY w.completed_on DESC,w.id DESC,s.service_id LIMIT $2 OFFSET $3`
	return historyPage(ctx, db, vehicleID, offset, query, func(row pgx.CollectableRow) (ServiceCredit, error) {
		var c ServiceCredit
		err := row.Scan(&c.WorkRecordID, &c.ServiceID, &c.CompletedOn, &c.OdometerReadingID, &c.Notes, &c.ServiceScheduleID, &c.Occurrence,
			&c.WorkRecordServiceID, &c.ServiceName, &c.Reading, &c.Unit, &c.ObservedOn, &c.ReadingOrigin)
		return c, err
	}, lamp)
}

// WorkRecord returns the writable visit and a version covering all its links.
func WorkRecord(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (work.Record, string, error) {
	return visit(ctx, db, id, false)
}

func visit(ctx context.Context, db rowReader, id pgtype.UUID, lock bool) (work.Record, string, error) {
	query := visitByID
	if lock {
		// Lock first. The next statement must see any child changes that
		// committed while we waited, even if the parent fields stayed equal.
		var found int
		if err := db.QueryRow(ctx, "SELECT 1 FROM public.work_records WHERE id=$1 AND deleted IS NULL FOR NO KEY UPDATE", id).Scan(&found); err != nil {
			return work.Record{}, "", recordError(err)
		}
		query += " FOR SHARE OF v"
	}
	var r work.Record
	if err := db.QueryRow(ctx, query, numericText(), id).Scan(recordDest(&r)...); err != nil {
		return work.Record{}, "", recordError(err)
	}
	version, err := recordVersion(id, r)
	return r, version, err
}

// CreateWorkRecord saves the visit, participants, service tags, attempts
// and cost splits together. A job stays open until it has a completion day.
// The saved visit must fit in [MaxRecordBytes] for later replacement.
func CreateWorkRecord(ctx context.Context, db *pgxpool.Pool, actor, key pgtype.UUID, r work.Record) (pgtype.UUID, error) {
	if err := r.Validate(); err != nil {
		return pgtype.UUID{}, err
	}
	return database.CreateRecord(ctx, db, actor, key, "POST /api/v1/work-records", r, func(tx pgx.Tx, id pgtype.UUID) error {
		if err := lockVehicle(ctx, tx, r.VehicleID); err != nil {
			return err
		}
		return saveVisit(ctx, tx, id, nil, r)
	})
}

// CreateWorkReading saves a reading and fills an empty checkpoint in one
// transaction. Use the visit version from [WorkRecord]. An exact retry
// returns the reading ID even after the visit changes.
func CreateWorkReading(ctx context.Context, db *pgxpool.Pool, actor, key, id pgtype.UUID, version string, r work.Checkpoint) (pgtype.UUID, error) {
	if err := r.ValidateFields(); err != nil {
		return pgtype.UUID{}, err
	}
	if r.Checkpoint != "in" && r.Checkpoint != "out" {
		return pgtype.UUID{}, validation.Error("choose an in or out checkpoint")
	}
	input := struct {
		Visit   pgtype.UUID
		Version string
		Reading work.Checkpoint
	}{id, version, r}
	return database.CreateRecord(ctx, db, actor, key, "POST /api/v1/work-records/{id}/odometer-readings", input, func(tx pgx.Tx, reading pgtype.UUID) error {
		old, current, err := visit(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if version != current {
			return ErrStaleRecord
		}
		if r.VehicleID != old.VehicleID {
			return validation.Error("vehicle_id must match the work record")
		}
		next := old
		slot := &next.OdometerInID
		if r.Checkpoint == "out" {
			slot = &next.OdometerOutID
		}
		if *slot != nil {
			return validation.Error("this checkpoint already has an odometer reading")
		}
		if err := saveReading(ctx, tx, reading, r.OdometerReading); err != nil {
			return err
		}
		*slot = &reading
		return saveVisit(ctx, tx, id, &old, next)
	})
}

// ReplaceWorkRecord replaces the visit, links and cost splits at the version
// from [WorkRecord]. Include each nonempty list or send [] to clear it.
// Closing an open visit requires a nonsynthetic outgoing odometer reading.
// Previously completed visits can retain gaps in their recorded mileage.
func ReplaceWorkRecord(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, r work.Record) error {
	if err := r.Validate(); err != nil {
		return err
	}
	return database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		old, current, err := visit(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if current != version {
			return ErrStaleRecord
		}
		if old.VehicleID != r.VehicleID {
			return validation.Error("use PATCH to change vehicle_id")
		}
		if len(old.Splits) > 0 && r.Splits == nil {
			return validation.Error("include existing splits or send an empty array to clear them")
		}
		if len(old.Services) > 0 && r.Services == nil || len(old.Technicians) > 0 && r.Technicians == nil || len(old.Squawks) > 0 && r.Squawks == nil {
			return validation.Error("include existing link lists or send an empty array to clear one")
		}
		return saveVisit(ctx, tx, id, &old, r)
	})
}

func saveVisit(ctx context.Context, tx pgx.Tx, id pgtype.UUID, previous *work.Record, r work.Record) error {
	if err := checkActualDays(ctx, tx, actualDay{"started_on", r.StartedOn}, actualDay{"completed_on", r.CompletedOn}); err != nil {
		return err
	}
	var old work.Record
	query := visitInsert
	if previous != nil {
		old = *previous
		query = visitUpdate
	}
	if err := checkWorkshop(ctx, tx, old.WorkshopID, r.WorkshopID); err != nil {
		return err
	}
	if err := checkReadingLink(ctx, tx, r.VehicleID, old.OdometerInID, r.OdometerInID, "odometer_in_id"); err != nil {
		return err
	}
	if previous != nil && old.CompletedOn == nil && r.CompletedOn != nil {
		// Even an existing link may point to a reconstructed reading.
		if err := requireLink(tx.QueryRow(ctx, `SELECT 1 FROM public.odometer_readings
			WHERE vehicle_id=$1 AND id=$2 AND deleted IS NULL AND origin IS DISTINCT FROM 'synthetic' FOR SHARE`,
			r.VehicleID, r.OdometerOutID), "record an outgoing odometer reading before completing work"); err != nil {
			return err
		}
	} else if err := checkReadingLink(ctx, tx, r.VehicleID, old.OdometerOutID, r.OdometerOutID, "odometer_out_id"); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, query, visitArgs(id, r.Visit)...); err != nil {
		return recordError(err)
	}
	if err := saveLinks(ctx, tx, id, old, r); err != nil {
		return err
	}
	if err := saveSplits(ctx, tx, id, old.Splits, r.Splits); err != nil {
		return err
	}
	// Check the full GET before committing. Each stored share can grow
	// from a whole number to an amount with four decimal places.
	var saved work.Record
	if err := tx.QueryRow(ctx, visitByID, numericText(), id).Scan(recordDest(&saved)...); err != nil {
		return recordError(err)
	}
	return checkReplacementSize(saved, MaxRecordBytes,
		"the complete visit including cost splits must fit in 64 KiB")
}

// ReassignWorkRecord moves a visit without meter, milestone or squawk links
// at the version from [WorkRecord]. Its files and service tags follow.
func ReassignWorkRecord(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, move vehicle.Reassignment) error {
	return database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		old, current, err := visit(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if current != version {
			return ErrStaleRecord
		}
		if old.OdometerInID != nil || old.OdometerOutID != nil || len(old.Squawks) > 0 {
			return validation.Error("a visit with meter or squawk links cannot move alone")
		}
		return moveLinkedRecord(ctx, tx, id, old.VehicleID, move.VehicleID, "UPDATE public.work_records SET vehicle_id=$1 WHERE id=$2")
	})
}

// WithdrawWorkRecord hides a visit and its service credits at the version
// from [WorkRecord]. Unlink active wheel changes, mountings and observations first.
func WithdrawWorkRecord(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string) error {
	return withdraw(ctx, db, actor, id, version, visit, `UPDATE public.work_records SET deleted=now() WHERE id=$1
        AND NOT EXISTS (SELECT FROM public.measurement_sets WHERE work_record_id=$1 AND deleted IS NULL)
        AND NOT EXISTS (SELECT FROM public.wheel_changes WHERE work_record_id=$1 AND deleted IS NULL)
        AND NOT EXISTS (SELECT FROM public.tire_mountings m JOIN public.work_record_services s ON s.id=m.work_record_service_id
            WHERE s.work_record_id=$1 AND m.deleted IS NULL)`)
}
