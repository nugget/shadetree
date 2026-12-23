package store

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/work"
)

// A visit owns the entire allocation. Changes to the invoice or its
// service links alone must preserve the shares and their attribution.
func saveSplits(ctx context.Context, tx pgx.Tx, id pgtype.UUID, old, next []work.Split) error {
	if slices.EqualFunc(old, next, work.Split.Equal) {
		return nil
	}
	if len(old) > 0 {
		if _, err := tx.Exec(ctx, `UPDATE public.work_record_splits SET deleted=now()
            WHERE work_record_id=$1 AND deleted IS NULL`, id); err != nil {
			return recordError(err)
		}
	}
	if len(next) == 0 {
		return nil
	}
	amounts := make([]pgtype.Numeric, len(next))
	kinds := make([]*string, len(next))
	expected := make([]*bool, len(next))
	for i, s := range next {
		amounts[i], kinds[i], expected[i] = s.Amount, s.WorkKind, s.Expected
	}
	_, err := tx.Exec(ctx, `INSERT INTO public.work_record_splits(work_record_id,amount,work_kind,expected)
        SELECT $1,amount,kind,anticipated FROM unnest($2::numeric[],$3::text[],$4::boolean[])
        AS shares(amount,kind,anticipated)`, id, amounts, kinds, expected)
	return recordError(err)
}

// WorkCosts lists up to [HistoryPageSize] reporting rows for a vehicle,
// newest completion first and open jobs last. A visit can span pages.
// A nil next offset marks the final page. See [work.Cost] for aggregation.
func WorkCosts(ctx context.Context, db *pgxpool.Pool, vehicleID pgtype.UUID, offset int) ([]work.Cost, *int, error) {
	const query = "SELECT " + workCostColumns + ` FROM public.work_costs c WHERE c.vehicle_id=$1
        ORDER BY c.completed_on DESC NULLS LAST,c.work_record_id DESC,c.work_kind COLLATE "C",c.expected,c.cost
        LIMIT $2 OFFSET $3`
	return historyPage(ctx, db, vehicleID, offset, query, func(row pgx.CollectableRow) (work.Cost, error) {
		var c work.Cost
		err := row.Scan(workCostDest(&c)...)
		return c, err
	})
}
