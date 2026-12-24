package store

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/validation"
	"github.com/nugget/shadetree/internal/work"
)

// SquawkEntry identifies a report and the strongest outstanding restriction
// on its vehicle, if any. VehicleImpact can come from a different report.
type SquawkEntry struct {
	ID            pgtype.UUID `json:"id"`
	Added         time.Time   `json:"added"`
	VehicleImpact *string     `json:"vehicle_impact,omitempty"`
	work.Squawk
}

// UpdateEntry records one dated observation or decision by a site user.
type UpdateEntry struct {
	ID     pgtype.UUID `json:"id"`
	Added  time.Time   `json:"added"`
	UserID pgtype.UUID `json:"user_id"`
	Kind   string      `json:"kind"`
	Notes  string      `json:"notes"`
}

// SquawkDetail includes the timeline in filing order, oldest first.
// WorkRecordIDs identifies the visible visits addressing this report.
type SquawkDetail struct {
	work.Squawk
	Added         time.Time     `json:"added"`
	Updates       []UpdateEntry `json:"updates,omitempty"`
	WorkRecordIDs []pgtype.UUID `json:"work_record_ids,omitempty"`
}

const visibleSquawks = ` FROM public.squawks q JOIN public.vehicles v ON v.id=q.vehicle_id
    LEFT JOIN public.vehicle_restrictions h ON h.vehicle_id=q.vehicle_id
    WHERE q.deleted IS NULL AND v.deleted IS NULL`

const listSquawks = "SELECT q.id,q.added,h.impact," + squawkColumns + visibleSquawks

func scanSquawk(row pgx.CollectableRow) (SquawkEntry, error) {
	var e SquawkEntry
	err := row.Scan(append([]any{&e.ID, &e.Added, &e.VehicleImpact}, squawkDest(&e.Squawk)...)...)
	return e, err
}

// SquawkQueue lists open requests and closed requests still holding
// a vehicle. Groundings sort first, then restrictions, then advisories.
// Within each group the earliest deadline and oldest filing come first.
func SquawkQueue(ctx context.Context, db *pgxpool.Pool) ([]SquawkEntry, error) {
	return activeQueue(ctx, db, pgtype.UUID{})
}

func activeQueue(ctx context.Context, db *pgxpool.Pool, vehicleID pgtype.UUID) ([]SquawkEntry, error) {
	const query = listSquawks + ` AND ($1::uuid IS NULL OR q.vehicle_id=$1)
        AND (q.closed IS NULL OR (q.impact IN ('grounded','restricted')
        AND (q.released IS NULL OR q.released_by IS NULL)))
        ORDER BY CASE WHEN q.released IS NOT NULL AND q.released_by IS NOT NULL THEN 2
            WHEN q.impact='grounded' THEN 0 WHEN q.impact='restricted' THEN 1 ELSE 2 END,
            q.due_on NULLS LAST,q.added,q.id`
	rows, err := db.Query(ctx, query, numericText(), vehicleID)
	if err != nil {
		return nil, recordError(err)
	}
	list, err := pgx.CollectRows(rows, scanSquawk)
	return list, recordError(err)
}

// SquawkHistory lists up to [HistoryPageSize] reports, including closed
// requests, newest filing first. A nil next offset marks the last page.
func SquawkHistory(ctx context.Context, db *pgxpool.Pool, vehicleID pgtype.UUID, offset int) ([]SquawkEntry, *int, error) {
	return historyPage(ctx, db, vehicleID, offset, listSquawks+` AND q.vehicle_id=$1
        ORDER BY q.added DESC,q.id DESC LIMIT $2 OFFSET $3`, scanSquawk)
}

// Squawk returns the current report and the version for any correction,
// decision or withdrawal. The timeline contributes to the version.
func Squawk(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (SquawkDetail, string, error) {
	return squawk(ctx, db, id, false)
}

func squawk(ctx context.Context, db rowReader, id pgtype.UUID, lock bool) (SquawkDetail, string, error) {
	const visible = visibleSquawks + " AND q.id=$1"
	query := "SELECT " + squawkColumns + `,q.added,
        (SELECT jsonb_agg(jsonb_build_object('id',u.id,'added',u.added,'user_id',u.user_id,'kind',u.kind,'notes',u.notes)
            ORDER BY u.added,u.id) FROM public.squawk_updates u WHERE u.squawk_id=q.id AND u.deleted IS NULL),
        (SELECT jsonb_agg(w.id ORDER BY w.id) FROM public.work_record_squawks a JOIN public.work_records w ON w.id=a.work_record_id
            WHERE a.squawk_id=q.id AND a.deleted IS NULL AND w.deleted IS NULL)` + visible
	if lock {
		// Lock first. The next statement must see any child changes that
		// committed while we waited, even if the parent fields stayed equal.
		var found int
		if err := db.QueryRow(ctx, "SELECT 1 FROM public.squawks WHERE id=$1 AND deleted IS NULL FOR NO KEY UPDATE", id).Scan(&found); err != nil {
			return SquawkDetail{}, "", recordError(err)
		}
		query += " FOR SHARE OF v"
	}
	var d SquawkDetail
	err := db.QueryRow(ctx, query, numericText(), id).Scan(append(squawkDest(&d.Squawk), &d.Added, &d.Updates, &d.WorkRecordIDs)...)
	if err != nil {
		return d, "", recordError(err)
	}
	version, err := recordVersion(id, d)
	return d, version, err
}

// CreateSquawk records a concern as reported by the authenticated actor.
// A retry returns its original ID without overwriting subsequent decisions.
func CreateSquawk(ctx context.Context, db *pgxpool.Pool, actor, key pgtype.UUID, r work.Request) (pgtype.UUID, error) {
	if err := r.Validate(); err != nil {
		return pgtype.UUID{}, err
	}
	return database.CreateRecord(ctx, db, actor, key, "POST /api/v1/squawks", r, func(tx pgx.Tx, id pgtype.UUID) error {
		if err := lockVehicle(ctx, tx, r.VehicleID); err != nil {
			return err
		}
		if err := prepareReport(ctx, tx, work.Report{}, &r.Report); err != nil {
			return err
		}
		if r.Impact == "" {
			r.Impact = "advisory"
		}
		q := work.Squawk{Request: r, ReportedBy: actor, Status: "reported"}
		_, err := tx.Exec(ctx, squawkInsert, squawkInsertArgs(id, q)...)
		return recordError(err)
	})
}

func prepareReport(ctx context.Context, tx pgx.Tx, old work.Report, r *work.Report) error {
	if err := checkActualDays(ctx, tx, actualDay{"observed_on", r.ObservedOn}); err != nil {
		return err
	}
	if r.Origin == "" {
		r.Origin = "operator"
	}
	r.TimeZone = sourceZone(r.ObservedAt, r.TimeZone)
	if err := checkReadingLink(ctx, tx, r.VehicleID, old.OdometerReadingID, r.OdometerReadingID, "odometer_reading_id"); err != nil {
		return err
	}
	if err := checkEventLink(ctx, tx, r.VehicleID, old.EventID, r.EventID); err != nil {
		return err
	}
	if err := checkWorkshop(ctx, tx, old.WorkshopID, r.WorkshopID); err != nil {
		return err
	}
	if r.AssignedTo != nil && !sameID(old.AssignedTo, r.AssignedTo) {
		return requireLink(tx.QueryRow(ctx, "SELECT 1 FROM public.users WHERE id=$1 AND disabled IS NULL", r.AssignedTo),
			"assigned_to must identify an enabled account")
	}
	return nil
}

// ReplaceSquawk replaces the report and plan at the version from [Squawk].
// The reason accompanies the correction in the timeline. The original
// reporter, current progress and restriction stay intact.
func ReplaceSquawk(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, edit work.Correction) error {
	if err := edit.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(edit.Reason) == "" {
		return validation.Error("explain the report or plan change in reason")
	}
	return changeSquawk(ctx, db, actor, id, version, func(tx pgx.Tx, d SquawkDetail) error {
		if d.VehicleID != edit.VehicleID {
			return validation.Error("use PATCH to change vehicle_id")
		}
		if err := prepareReport(ctx, tx, d.Report, &edit.Report); err != nil {
			return err
		}
		d.Report = edit.Report
		return saveDecision(ctx, tx, id, actor, d.Squawk, "correction", edit.Reason)
	})
}

// UpdateSquawk appends a finding or decision at the version from [Squawk].
// The decision and any new state commit together. Closure and release are
// independent. Reassignment preserves the original reporter and evidence.
func UpdateSquawk(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, update work.Decision) error {
	return changeSquawk(ctx, db, actor, id, version, func(tx pgx.Tx, d SquawkDetail) error {
		var at time.Time
		if err := tx.QueryRow(ctx, "SELECT transaction_timestamp()").Scan(&at); err != nil {
			return recordError(err)
		}
		next, err := d.Apply(update, actor, at)
		if err != nil {
			return err
		}
		kind, notes := update.Kind, update.Notes
		switch update.Kind {
		case "reassignment":
			// A withdrawn visit no longer appears in the report. Retain its
			// attempt on the original vehicle when moving the report.
			if _, err := tx.Exec(ctx, `UPDATE public.work_record_squawks a SET deleted=now()
				FROM public.work_records w WHERE a.squawk_id=$1 AND a.deleted IS NULL
				AND w.id=a.work_record_id AND w.deleted IS NOT NULL`, id); err != nil {
				return recordError(err)
			}
			if err := moveLinkedRecord(ctx, tx, id, d.VehicleID, next.VehicleID, "UPDATE public.squawks SET vehicle_id=$1 WHERE id=$2"); err != nil {
				return err
			}
		case "progress":
			kind = next.Status
		case "closure":
			notes = update.Disposition + "\n" + notes
		case "restriction":
			kind = update.Impact
			notes = next.Restriction + "\n" + notes
		}
		return saveDecision(ctx, tx, id, actor, next, kind, notes)
	})
}

func saveDecision(ctx context.Context, tx pgx.Tx, id, actor pgtype.UUID, next work.Squawk, kind, notes string) error {
	if _, err := tx.Exec(ctx, squawkUpdate, squawkArgs(id, next)...); err != nil {
		return recordError(err)
	}
	_, err := tx.Exec(ctx, `INSERT INTO public.squawk_updates(squawk_id,user_id,kind,notes) VALUES($1,$2,$3,$4)`, id, actor, kind, notes)
	return recordError(err)
}

// WithdrawSquawk hides a mistaken report at the version from [Squawk].
// Release outstanding restrictions and correct active visit links first.
func WithdrawSquawk(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string) error {
	return changeSquawk(ctx, db, actor, id, version, func(tx pgx.Tx, d SquawkDetail) error {
		if d.Held() {
			return validation.Error("release the restriction before withdrawing the squawk")
		}
		if len(d.WorkRecordIDs) != 0 {
			return validation.Error("correct linked visits before withdrawing the squawk")
		}
		tag, err := tx.Exec(ctx, `UPDATE public.squawks SET deleted=now() WHERE id=$1
            AND NOT EXISTS (SELECT FROM public.measurement_sets WHERE squawk_id=$1 AND deleted IS NULL)`, id)
		if err != nil {
			return recordError(err)
		}
		if tag.RowsAffected() == 0 {
			return validation.Error("correct linked measurements before withdrawing the squawk")
		}
		return nil
	})
}

func changeSquawk(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, change func(pgx.Tx, SquawkDetail) error) error {
	return database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		detail, current, err := squawk(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if current != version {
			return ErrStaleRecord
		}
		return change(tx, detail)
	})
}
