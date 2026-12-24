package store

import (
	"bytes"
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/validation"
	"github.com/nugget/shadetree/internal/work"
)

// The visit owns these lists. Check new targets only so correcting an old
// invoice never depends on a technician or service still being active.
// Restoring an attempt on the same vehicle keeps its identity and creator.
func saveLinks(ctx context.Context, tx pgx.Tx, id pgtype.UUID, old, r work.Record) error {
	services := make([]pgtype.UUID, len(r.Services))
	notes := make([]string, len(r.Services))
	rules := make([]*pgtype.UUID, len(r.Services))
	occurrences := make([]*int32, len(r.Services))
	// Visits can credit several rules. Lock them in service order even
	// when two clients supply their lists in a different order.
	performed := slices.Clone(r.Services)
	slices.SortFunc(performed, func(a, b work.Performed) int { return bytes.Compare(a.ServiceID.Bytes[:], b.ServiceID.Bytes[:]) })
	for i, s := range performed {
		if s.ServiceScheduleID != nil {
			if err := checkMilestone(ctx, tx, id, r.VehicleID, s); err != nil {
				return err
			}
			rules[i], occurrences[i] = s.ServiceScheduleID, s.Occurrence
		}
		services[i], notes[i] = s.ServiceID, s.Notes
	}
	previous := make([]pgtype.UUID, len(old.Services))
	for i, s := range old.Services {
		previous[i] = s.ServiceID
	}
	if err := checkTargets(ctx, tx, `SELECT id FROM public.services WHERE id=ANY($1) AND deleted IS NULL FOR SHARE`,
		"service_id must identify an active service", previous, services); err != nil {
		return err
	}
	if err := checkTargets(ctx, tx, `SELECT id FROM public.users WHERE id=ANY($1) AND disabled IS NULL`,
		"technicians must identify enabled accounts", old.Technicians, r.Technicians); err != nil {
		return err
	}
	attempts := make([]pgtype.UUID, len(r.Squawks))
	outcomes := make([]*string, len(r.Squawks))
	for i, a := range r.Squawks {
		attempts[i], outcomes[i] = a.SquawkID, a.Outcome
	}
	previous = make([]pgtype.UUID, len(old.Squawks))
	for i, a := range old.Squawks {
		previous[i] = a.SquawkID
	}
	if err := checkTargets(ctx, tx, `SELECT id FROM public.squawks WHERE id=ANY($1)
        AND vehicle_id=$2 AND deleted IS NULL FOR SHARE`, "squawk_id must identify a retained squawk on this vehicle", previous, attempts, r.VehicleID); err != nil {
		return err
	}
	if len(old.Services) > 0 {
		var used bool
		err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM public.work_record_services s
            WHERE s.work_record_id=$1 AND s.deleted IS NULL AND s.service_id<>ALL($2::uuid[])
            AND (EXISTS(SELECT FROM public.wheel_changes c WHERE c.work_record_id=$1 AND c.service_id=s.service_id AND c.deleted IS NULL)
            OR EXISTS(SELECT FROM public.tire_mountings m WHERE m.work_record_service_id=s.id AND m.deleted IS NULL)))`, id, services).Scan(&used)
		if err != nil {
			return recordError(err)
		}
		if used {
			return validation.Error("unlink wheel changes and tire mountings before removing their service")
		}
	}
	if len(services)+len(old.Services) > 0 {
		if _, err := tx.Exec(ctx, `WITH removed AS (
            UPDATE public.work_record_services SET deleted=now()
            WHERE work_record_id=$1 AND deleted IS NULL AND service_id<>ALL($2::uuid[]))
            INSERT INTO public.work_record_services AS link (work_record_id,service_id,notes,service_schedule_id,occurrence,schedule_vehicle_id)
            SELECT $1,k,n,p,o,CASE WHEN p IS NOT NULL THEN $6::uuid END
            FROM unnest($2::uuid[],$3::text[],$4::uuid[],$5::integer[]) AS items(k,n,p,o)
            ON CONFLICT(work_record_id,service_id) DO UPDATE SET deleted=NULL,notes=excluded.notes,
                service_schedule_id=excluded.service_schedule_id,occurrence=excluded.occurrence,
                schedule_vehicle_id=excluded.schedule_vehicle_id
            WHERE link.deleted IS NOT NULL OR (link.notes,link.service_schedule_id,link.occurrence)
                IS DISTINCT FROM (excluded.notes,excluded.service_schedule_id,excluded.occurrence)`, id, services, notes, rules, occurrences, r.VehicleID); err != nil {
			return recordError(err)
		}
	}
	if len(r.Technicians)+len(old.Technicians) > 0 {
		if _, err := tx.Exec(ctx, `WITH removed AS (
            UPDATE public.work_record_technicians SET deleted=now()
            WHERE work_record_id=$1 AND deleted IS NULL AND user_id<>ALL($2::uuid[]))
            INSERT INTO public.work_record_technicians AS link (work_record_id,user_id)
            SELECT $1,k FROM unnest($2::uuid[]) AS items(k)
            ON CONFLICT(work_record_id,user_id) DO UPDATE SET deleted=NULL
            WHERE link.deleted IS NOT NULL`, id, r.Technicians); err != nil {
			return recordError(err)
		}
	}
	if len(attempts)+len(old.Squawks) > 0 {
		if _, err := tx.Exec(ctx, `WITH removed AS (
            UPDATE public.work_record_squawks SET deleted=now()
            WHERE work_record_id=$1 AND deleted IS NULL AND squawk_id<>ALL($2::uuid[]))
            INSERT INTO public.work_record_squawks AS link (work_record_id,vehicle_id,squawk_id,outcome)
            SELECT $1,$3,k,o FROM unnest($2::uuid[],$4::text[]) AS items(k,o)
            ON CONFLICT(work_record_id,squawk_id,vehicle_id) DO UPDATE SET deleted=NULL,outcome=excluded.outcome
            WHERE link.deleted IS NOT NULL OR link.outcome IS DISTINCT FROM excluded.outcome`, id, attempts, r.VehicleID, outcomes); err != nil {
			return recordError(err)
		}
	}
	return nil
}

// Inputs are unique within each list. Validate them in one query per kind.
func checkTargets(ctx context.Context, tx pgx.Tx, query string, detail validation.Error, old, next []pgtype.UUID, extra ...any) error {
	var added []pgtype.UUID
	for _, id := range next {
		if !slices.Contains(old, id) {
			added = append(added, id)
		}
	}
	if len(added) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, query, append([]any{added}, extra...)...)
	if err != nil {
		return recordError(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[pgtype.UUID])
	if err != nil {
		return recordError(err)
	}
	if len(ids) != len(added) {
		return detail
	}
	return nil
}

// Check against the locked rule before assigning credit. A withdrawn visit
// frees its milestone without losing the original attribution.
func checkMilestone(ctx context.Context, tx pgx.Tx, visit, vehicle pgtype.UUID, s work.Performed) error {
	var kind string
	err := tx.QueryRow(ctx, `SELECT schedule_kind FROM public.service_schedules
        WHERE id=$1 AND vehicle_id=$2 AND service_id=$3 AND deleted IS NULL FOR NO KEY UPDATE`,
		s.ServiceScheduleID, vehicle, s.ServiceID).Scan(&kind)
	if err != nil {
		return linkError(err, "service_schedule_id must identify a retained schedule for this vehicle and service")
	}
	if kind != "fixed" && (kind != "one_time" || *s.Occurrence != 1) {
		return validation.Error("credit a fixed milestone or occurrence 1 of a one-time schedule")
	}
	var duplicate bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS("+activeMilestones+" AND l.occurrence=$2 AND w.id<>$3)", s.ServiceScheduleID, s.Occurrence, visit).Scan(&duplicate); err != nil {
		return recordError(err)
	}
	if duplicate {
		return validation.Error("another visit already credits this milestone")
	}
	return nil
}
