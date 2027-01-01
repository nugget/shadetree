package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// DEFReport describes a retained diesel exhaust fluid observation,
// including a confirmed refill or clearance. Value and ReportedUnit are the
// dashboard reading. Reading and Unit belong to the odometer observed with
// it, never a later reading or a reconstruction. MediaIDs lists visible
// originals attached to this set or its DEF result.
type DEFReport struct {
	MeasurementSetID pgtype.UUID     `json:"measurement_set_id"`
	Kind             string          `json:"kind"`
	ObservedOn       pgtype.Date     `json:"observed_on"`
	ObservedAt       *time.Time      `json:"observed_at,omitempty"`
	TimeZone         *string         `json:"time_zone,omitempty"`
	Value            *pgtype.Numeric `json:"value,omitempty"`
	ReportedUnit     *string         `json:"reported_unit,omitempty"`
	Reading          *pgtype.Numeric `json:"reading,omitempty"`
	Unit             *string         `json:"unit,omitempty"`
	Notes            string          `json:"notes,omitempty"`
	MediaIDs         []pgtype.UUID   `json:"media_ids,omitempty"`
}

// Date-only dashboard reports can revise or clear a warning on the same
// day. Use filing order for that day unless every report has an instant.
// The overview reads the same first report alongside the current meter.
const defReports = `SELECT row_to_json(report) FROM (
    SELECT t.measurement_set_id,t.def_report AS kind,s.observed_on,s.observed_at,s.time_zone,
        t.value,t.unit AS reported_unit,r.reading,r.unit,
        concat_ws(' · ',nullif(s.notes,''),nullif(t.notes,'')) AS notes,
        ARRAY(SELECT DISTINCT a.media_id FROM public.media_attachments a
            JOIN public.media f ON f.id=a.media_id AND f.deleted IS NULL
            WHERE a.deleted IS NULL AND (a.measurement_set_id=s.id OR a.measurement_id=t.id)
            ORDER BY a.media_id) AS media_ids
    FROM public.measurement_sets s JOIN public.measurements t ON t.measurement_set_id=s.id
    JOIN public.vehicles v ON v.id=s.vehicle_id AND v.deleted IS NULL
    LEFT JOIN public.odometer_readings r ON r.id=s.odometer_reading_id
        AND r.deleted IS NULL AND r.origin IS DISTINCT FROM 'synthetic' AND r.observed_on=s.observed_on
        AND (r.observed_at IS NULL OR s.observed_at IS NULL OR r.observed_at=s.observed_at)
    WHERE s.vehicle_id=$1 AND s.observed_on<=(SELECT evaluated_on FROM public.workshop_calendar)
        AND s.deleted IS NULL AND t.deleted IS NULL AND t.def_report IS NOT NULL
    ORDER BY s.observed_on DESC,
        CASE WHEN bool_and(s.observed_at IS NOT NULL) OVER (PARTITION BY s.observed_on)
             THEN s.observed_at END DESC,s.added DESC,s.id DESC
    `

const latestDEF = "(" + defReports + " LIMIT 1) report)"

// DEFHistory lists retained observations through the workshop day, newest
// local day first. When a day has an untimed report, filing order breaks
// ties for that day. Follow the returned offset until it is nil.
func DEFHistory(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID, offset int) ([]DEFReport, *int, error) {
	const query = defReports + " LIMIT $2 OFFSET $3) report"
	return historyPage(ctx, db, id, offset, query, func(row pgx.CollectableRow) (DEFReport, error) {
		var report DEFReport
		err := row.Scan(&report)
		report.utc()
		return report, err
	})
}

func (r *DEFReport) utc() {
	if r != nil && r.ObservedAt != nil {
		*r.ObservedAt = r.ObservedAt.UTC()
	}
}
