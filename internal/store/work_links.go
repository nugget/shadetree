package store

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/validation"
	"github.com/nugget/shadetree/internal/work"
)

// The visit owns these lists. Check new targets only so correcting an old
// invoice never depends on a technician or service still being active.
// A removed link keeps its identity and creator when restored.
func saveLinks(ctx context.Context, tx pgx.Tx, id pgtype.UUID, old, r work.Record) error {
	services := make([]pgtype.UUID, len(r.Services))
	notes := make([]string, len(r.Services))
	for i, s := range r.Services {
		services[i], notes[i] = s.ServiceID, s.Notes
	}
	previous := make([]pgtype.UUID, len(old.Services))
	for i, s := range old.Services {
		previous[i] = s.ServiceID
	}
	if err := checkTargets(ctx, tx, `SELECT id FROM public.services WHERE id=ANY($1) AND deleted IS NULL FOR SHARE`,
		previous, services); err != nil {
		return err
	}
	if err := checkTargets(ctx, tx, `SELECT id FROM public.users WHERE id=ANY($1) AND disabled IS NULL`,
		old.Technicians, r.Technicians); err != nil {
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
        AND vehicle_id=$2 AND deleted IS NULL FOR SHARE`, previous, attempts, r.VehicleID); err != nil {
		return err
	}
	if len(services)+len(old.Services) > 0 {
		if _, err := tx.Exec(ctx, `WITH removed AS (
            UPDATE public.work_record_services SET deleted=now()
            WHERE work_record_id=$1 AND deleted IS NULL AND service_id<>ALL($2::uuid[]))
            INSERT INTO public.work_record_services AS link (work_record_id,service_id,notes)
            SELECT $1,k,n FROM unnest($2::uuid[],$3::text[]) AS items(k,n)
            ON CONFLICT(work_record_id,service_id) DO UPDATE SET deleted=NULL,notes=excluded.notes
            WHERE link.deleted IS NOT NULL OR link.notes<>excluded.notes`, id, services, notes); err != nil {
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
            ON CONFLICT(work_record_id,squawk_id) DO UPDATE SET deleted=NULL,outcome=excluded.outcome
            WHERE link.deleted IS NOT NULL OR link.outcome IS DISTINCT FROM excluded.outcome`, id, attempts, r.VehicleID, outcomes); err != nil {
			return recordError(err)
		}
	}
	return nil
}

// Inputs are unique within each list. Validate them in one query per kind.
func checkTargets(ctx context.Context, tx pgx.Tx, query string, old, next []pgtype.UUID, extra ...any) error {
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
		return validation.Error("use active services and accounts and visible squawks on this vehicle")
	}
	return nil
}
