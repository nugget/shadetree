package store

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Overview summarizes evidence as of the workshop day. An ambiguous or
// missing current odometer is absent. LastWorkSummary is an excerpt of
// the most recently filed visit on LastWorkOn. Retired vehicles have no renewal
// projection. Squawks includes closed reports still imposing a hold.
type Overview struct {
	AsOf             pgtype.Date     `json:"as_of"`
	Reading          *pgtype.Numeric `json:"reading,omitempty"`
	Unit             *string         `json:"unit,omitempty"`
	ObservedOn       *pgtype.Date    `json:"observed_on,omitempty"`
	LastWorkOn       *pgtype.Date    `json:"last_work_on,omitempty"`
	LastWorkSummary  string          `json:"last_work_summary,omitempty"`
	CoverageStatus   *string         `json:"coverage_status,omitempty"`
	CurrentExpiresOn *pgtype.Date    `json:"current_expires_on,omitempty"`
	RenewBy          *pgtype.Date    `json:"renew_by,omitempty"`
	Squawks          []SquawkEntry   `json:"squawks"`
}

// VehicleOverview uses the service reminder's meter rules, confirmed
// registration coverage and the same priority order as [SquawkQueue].
// It returns [ErrRecordNotFound] for a missing or withdrawn vehicle.
func VehicleOverview(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (Overview, error) {
	const query = `
SELECT calendar.evaluated_on,m.reading,m.unit,m.observed_on,
    w.completed_on,coalesce(left(w.summary,100),''),n.coverage_status,n.current_expires_on,n.renew_by
FROM public.vehicles v CROSS JOIN public.workshop_calendar calendar
LEFT JOIN public.latest_odometer m ON m.vehicle_id=v.id
LEFT JOIN LATERAL (
    SELECT completed_on,summary FROM public.work_records
    WHERE vehicle_id=v.id AND deleted IS NULL AND completed_on<=calendar.evaluated_on
    ORDER BY completed_on DESC,added DESC,id DESC LIMIT 1
) w ON true
LEFT JOIN public.registration_renewals n ON n.vehicle_id=v.id
WHERE v.id=$1 AND v.deleted IS NULL`
	var result Overview
	err := db.QueryRow(ctx, query, numericText(), id).Scan(&result.AsOf, &result.Reading, &result.Unit,
		&result.ObservedOn, &result.LastWorkOn, &result.LastWorkSummary, &result.CoverageStatus, &result.CurrentExpiresOn, &result.RenewBy)
	if err != nil {
		return Overview{}, recordError(err)
	}
	result.Squawks, err = activeQueue(ctx, db, id)
	return result, err
}
