package store

import (
	"context"

	"github.com/jackc/pgx/v5"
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
// the current meter and uses Unit. OpenWorkCount includes all visits without
// a completion date. InProgressWorkCount counts those with a start date.
// OpenWorkID identifies the most recently filed open visit. RecordedCosts
// includes all retained purchases and completed visits across the vehicle's
// history, regardless of acquisition day. It is omitted for an empty history.
type Overview struct {
	RecordedCosts           []RecordedCost  `json:"recorded_costs,omitempty"`
	AsOf                    pgtype.Date     `json:"as_of"`
	Reading                 *pgtype.Numeric `json:"reading,omitempty"`
	Unit                    *string         `json:"unit,omitempty"`
	ObservedOn              *pgtype.Date    `json:"observed_on,omitempty"`
	AcquiredOn              *pgtype.Date    `json:"acquired_on,omitempty"`
	DistanceOwned           *pgtype.Numeric `json:"distance_owned,omitempty"`
	OpenWorkCount           int             `json:"open_work_count"`
	InProgressWorkCount     int             `json:"in_progress_work_count"`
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
	DEFReport               *DEFReport      `json:"def_report,omitempty"`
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
    coalesce(j.total,0),coalesce(j.in_progress,0),j.id,coalesce(left(j.summary,100),''),
    w.completed_on,coalesce(left(w.summary,100),''),n.coverage_status,n.current_expires_on,n.renew_by,n.remind_on,
    CASE WHEN n.renew_by IS NOT NULL AND n.remind_on IS NULL
        THEN (SELECT registration_warning_days FROM public.site_settings) END, ` + latestDEF + `
FROM public.vehicles v CROSS JOIN public.workshop_calendar calendar
LEFT JOIN public.latest_odometer m ON m.vehicle_id=v.id
LEFT JOIN public.odometer_readings a ON a.id=v.odometer_in_id AND a.deleted IS NULL AND a.origin IS DISTINCT FROM 'synthetic'
LEFT JOIN LATERAL (
    SELECT count(*) OVER () AS total,count(started_on) OVER () AS in_progress,id,summary
    FROM public.work_records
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
		&result.OpenWorkCount, &result.InProgressWorkCount, &result.OpenWorkID, &result.OpenWorkSummary,
		&result.LastWorkOn, &result.LastWorkSummary, &result.CoverageStatus, &result.CurrentExpiresOn,
		&result.RenewBy, &result.RemindOn, &result.RegistrationWarningDays, &result.DEFReport)
	if err != nil {
		return Overview{}, recordError(err)
	}
	result.DEFReport.utc()
	result.Squawks, err = activeQueue(ctx, db, id)
	if err != nil {
		return Overview{}, err
	}
	result.RecordedCosts, err = recordedCosts(ctx, db, id)
	return result, err
}

// RecordedCost summarizes all recorded purchases and completed visits in
// one currency. A final row without a currency counts records missing an
// amount or currency and has no totals. FuelRecords counts the fills in
// each row, including that final row. Nil category amounts mean no priced
// records. Each visit counts once regardless of its cost splits.
type RecordedCost struct {
	Currency          *string         `json:"currency,omitempty"`
	Records           int             `json:"records"`
	FuelRecords       int             `json:"fuel_records"`
	RecordedTotal     *pgtype.Numeric `json:"recorded_total,omitempty"`
	FuelTotal         *pgtype.Numeric `json:"fuel_total,omitempty"`
	WorkTotal         *pgtype.Numeric `json:"work_total,omitempty"`
	RegistrationTotal *pgtype.Numeric `json:"registration_total,omitempty"`
	ExpenseTotal      *pgtype.Numeric `json:"expense_total,omitempty"`
}

func recordedCosts(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) ([]RecordedCost, error) {
	const query = `
WITH purchases AS (
    SELECT 'work' AS kind,currency,sum(cost) AS cost FROM public.work_costs
        WHERE vehicle_id=$1 AND completed_on IS NOT NULL GROUP BY work_record_id,currency
    UNION ALL SELECT 'fuel',currency,cost FROM public.fuel_fills WHERE vehicle_id=$1 AND deleted IS NULL
    UNION ALL SELECT 'registration',currency,cost FROM public.registrations WHERE vehicle_id=$1 AND deleted IS NULL
    UNION ALL SELECT 'expense',currency,cost FROM public.expenses WHERE vehicle_id=$1 AND deleted IS NULL
), priced AS (
    SELECT kind,CASE WHEN cost IS NOT NULL THEN currency END AS currency,
        CASE WHEN currency IS NOT NULL THEN cost END AS amount FROM purchases
)
SELECT currency,count(*),count(*) FILTER (WHERE kind='fuel'),sum(amount),
    sum(amount) FILTER (WHERE kind='fuel'),sum(amount) FILTER (WHERE kind='work'),
    sum(amount) FILTER (WHERE kind='registration'),sum(amount) FILTER (WHERE kind='expense')
FROM priced GROUP BY currency ORDER BY currency`
	rows, err := db.Query(ctx, query, numericText(), id)
	if err != nil {
		return nil, recordError(err)
	}
	totals, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (RecordedCost, error) {
		var c RecordedCost
		err := row.Scan(&c.Currency, &c.Records, &c.FuelRecords, &c.RecordedTotal,
			&c.FuelTotal, &c.WorkTotal, &c.RegistrationTotal, &c.ExpenseTotal)
		return c, err
	})
	return totals, recordError(err)
}
