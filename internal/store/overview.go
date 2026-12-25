package store

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Overview summarizes evidence as of the workshop day. An ambiguous or
// missing current odometer is absent. LastWorkSummary is an excerpt of
// the most recently filed visit on LastWorkOn. Retired vehicles have no renewal
// projection. RemindOn belongs to the term supplying RenewBy. Without an
// explicit reminder, RegistrationWarningDays gives the workshop lead time
// when configured. Squawks includes closed reports still imposing a hold.
// DistanceOwned requires an explicit acquisition checkpoint comparable to
// the current meter and uses Unit. OpenWorkID identifies the most recently
// filed incomplete visit when OpenWorkCount is positive.
type Overview struct {
	AsOf                    pgtype.Date     `json:"as_of"`
	Reading                 *pgtype.Numeric `json:"reading,omitempty"`
	Unit                    *string         `json:"unit,omitempty"`
	ObservedOn              *pgtype.Date    `json:"observed_on,omitempty"`
	AcquiredOn              *pgtype.Date    `json:"acquired_on,omitempty"`
	DistanceOwned           *pgtype.Numeric `json:"distance_owned,omitempty"`
	OpenWorkCount           int             `json:"open_work_count"`
	OpenWorkID              *pgtype.UUID    `json:"open_work_id,omitempty"`
	OpenWorkSummary         string          `json:"open_work_summary,omitempty"`
	LastWorkOn              *pgtype.Date    `json:"last_work_on,omitempty"`
	LastWorkSummary         string          `json:"last_work_summary,omitempty"`
	CoverageStatus          *string         `json:"coverage_status,omitempty"`
	CurrentExpiresOn        *pgtype.Date    `json:"current_expires_on,omitempty"`
	RenewBy                 *pgtype.Date    `json:"renew_by,omitempty"`
	RemindOn                *pgtype.Date    `json:"remind_on,omitempty"`
	RegistrationWarningDays *int32          `json:"registration_warning_days,omitempty"`
	Squawks                 []SquawkEntry   `json:"squawks"`
}

// VehicleOverview uses the service reminder's meter rules, confirmed
// registration coverage and the same priority order as [SquawkQueue].
// It returns [ErrRecordNotFound] for a missing or withdrawn vehicle.
func VehicleOverview(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (Overview, error) {
	const query = `
SELECT calendar.evaluated_on,m.reading,m.unit,m.observed_on,
    v.acquired_on,CASE WHEN m.reading>=a.reading AND a.unit=m.unit AND a.observed_on<=m.observed_on
        AND (v.acquired_on IS NULL OR v.acquired_on<=m.observed_on)
        AND (v.retired_on IS NULL OR v.retired_on>calendar.evaluated_on) THEN m.reading-a.reading END,
    coalesce(j.total,0),j.id,coalesce(left(j.summary,100),''),
    w.completed_on,coalesce(left(w.summary,100),''),n.coverage_status,n.current_expires_on,n.renew_by,n.remind_on,
    CASE WHEN n.renew_by IS NOT NULL AND n.remind_on IS NULL
        THEN (SELECT registration_warning_days FROM public.site_settings) END
FROM public.vehicles v CROSS JOIN public.workshop_calendar calendar
LEFT JOIN public.latest_odometer m ON m.vehicle_id=v.id
LEFT JOIN public.odometer_readings a ON a.id=v.odometer_in_id AND a.deleted IS NULL AND a.origin IS DISTINCT FROM 'synthetic'
LEFT JOIN LATERAL (
    SELECT count(*) OVER () AS total,id,summary FROM public.work_records
    WHERE vehicle_id=v.id AND deleted IS NULL AND completed_on IS NULL
    ORDER BY added DESC,id DESC LIMIT 1
) j ON true
LEFT JOIN LATERAL (
    SELECT completed_on,summary FROM public.work_records
    WHERE vehicle_id=v.id AND deleted IS NULL AND completed_on<=calendar.evaluated_on
    ORDER BY completed_on DESC,added DESC,id DESC LIMIT 1
) w ON true
LEFT JOIN public.registration_renewals n ON n.vehicle_id=v.id
WHERE v.id=$1 AND v.deleted IS NULL`
	var result Overview
	err := db.QueryRow(ctx, query, numericText(), id).Scan(&result.AsOf, &result.Reading, &result.Unit,
		&result.ObservedOn, &result.AcquiredOn, &result.DistanceOwned,
		&result.OpenWorkCount, &result.OpenWorkID, &result.OpenWorkSummary,
		&result.LastWorkOn, &result.LastWorkSummary, &result.CoverageStatus, &result.CurrentExpiresOn,
		&result.RenewBy, &result.RemindOn, &result.RegistrationWarningDays)
	if err != nil {
		return Overview{}, recordError(err)
	}
	result.Squawks, err = activeQueue(ctx, db, id)
	return result, err
}
