package store

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/validation"
	"github.com/nugget/shadetree/internal/work"
)

// ScheduleEntry identifies a rule in a vehicle's list, including disabled rules.
type ScheduleEntry struct {
	ID pgtype.UUID `json:"id"`
	work.Schedule
}

const visibleSchedules = ` FROM public.service_schedules p JOIN public.vehicles v ON v.id=p.vehicle_id
    WHERE p.deleted IS NULL AND v.deleted IS NULL`

// ScheduleHistory returns up to [HistoryPageSize] rules from a nonnegative
// offset, enabled first and then by service and rule ID. A nil offset in
// the result marks the last page. Retiring the vehicle preserves its rules.
func ScheduleHistory(ctx context.Context, db *pgxpool.Pool, vehicleID pgtype.UUID, offset int) ([]ScheduleEntry, *int, error) {
	const query = "SELECT p.id," + scheduleColumns + visibleSchedules + ` AND p.vehicle_id=$1
        ORDER BY p.enabled DESC,p.service_id,p.id LIMIT $2 OFFSET $3`
	return historyPage(ctx, db, vehicleID, offset, query, func(row pgx.CollectableRow) (ScheduleEntry, error) {
		var e ScheduleEntry
		err := row.Scan(append([]any{&e.ID}, scheduleDest(&e.Schedule)...)...)
		return e, err
	})
}

// CreateSchedule records a rule for an active service. A retry returns the
// original rule ID even after withdrawal.
func CreateSchedule(ctx context.Context, db *pgxpool.Pool, actor, key pgtype.UUID, s work.Schedule) (pgtype.UUID, error) {
	if err := s.Validate(); err != nil {
		return pgtype.UUID{}, err
	}
	return database.CreateRecord(ctx, db, actor, key, "POST /api/v1/service-schedules", s, func(tx pgx.Tx, id pgtype.UUID) error {
		if err := lockVehicle(ctx, tx, s.VehicleID); err != nil {
			return err
		}
		if err := requireLink(tx.QueryRow(ctx, "SELECT 1 FROM public.services WHERE id=$1 AND deleted IS NULL FOR SHARE", s.ServiceID),
			"service_id must identify an active service"); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, scheduleInsert, scheduleArgs(id, s)...)
		return recordError(err)
	})
}

// Schedule returns a retained rule and its version for replacement or withdrawal.
func Schedule(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (work.Schedule, string, error) {
	return schedule(ctx, db, id, false)
}

func schedule(ctx context.Context, db rowReader, id pgtype.UUID, lock bool) (work.Schedule, string, error) {
	query := "SELECT " + scheduleColumns + visibleSchedules + " AND p.id=$1"
	if lock {
		query += " FOR NO KEY UPDATE OF p FOR SHARE OF v"
	}
	var s work.Schedule
	if err := db.QueryRow(ctx, query, numericText(), id).Scan(scheduleDest(&s)...); err != nil {
		return work.Schedule{}, "", recordError(err)
	}
	version, err := recordVersion(id, s)
	return s, version, err
}

const activeMilestones = `SELECT FROM public.work_record_services l JOIN public.work_records w ON w.id=l.work_record_id
    WHERE l.service_schedule_id=$1 AND l.deleted IS NULL AND w.deleted IS NULL AND w.completed_on IS NOT NULL`

// ReplaceSchedule corrects a rule on the original vehicle and service at the
// version from [Schedule]. Disable a credited rule and create another to
// change its targets without reinterpreting completed milestones.
func ReplaceSchedule(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, s work.Schedule) error {
	if err := s.Validate(); err != nil {
		return err
	}
	return database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		old, current, err := schedule(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if current != version {
			return ErrStaleRecord
		}
		if old.VehicleID != s.VehicleID || old.ServiceID != s.ServiceID {
			return validation.Error("a schedule must keep its vehicle and service")
		}
		if !old.SameTargets(s) {
			var credited bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS("+activeMilestones+")", id).Scan(&credited); err != nil {
				return recordError(err)
			}
			if credited {
				return validation.Error("disable the credited schedule and create a new rule to change targets")
			}
		}
		_, err = tx.Exec(ctx, scheduleUpdate, scheduleArgs(id, s)...)
		return recordError(err)
	})
}

// WithdrawSchedule hides a rule and its attachment links at the version
// from [Schedule]. Disable rules with milestone credits to retain history.
func WithdrawSchedule(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string) error {
	return withdraw(ctx, db, actor, id, version, schedule, "UPDATE public.service_schedules SET deleted=now() WHERE id=$1 AND NOT EXISTS ("+activeMilestones+")")
}
