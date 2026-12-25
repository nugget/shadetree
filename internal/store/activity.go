package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ActivityFilter selects a page of vehicle activity. Kind and Year default
// to all records. Use "undated" for missing local dates. Sort defaults to
// newest local day first. Offset counts matching records to skip.
type ActivityFilter struct {
	Kind   string
	Year   string
	Sort   string
	Offset int
}

// ActivityEntry identifies an archive record by kind and ID. Day and At
// describe the source, while RecordedAt is the server's filing time.
// At and RecordedAt are UTC instants.
// Heading and Detail are excerpts. Fetch the record for its complete text.
// ReadingOrigin describes the displayed reading, if known. A synthetic
// reading can document a past event without establishing current mileage.
// MediaIDs links visible evidence, including files on individual measurements.
type ActivityEntry struct {
	ID            pgtype.UUID     `json:"id"`
	Kind          string          `json:"kind"`
	Day           *pgtype.Date    `json:"day,omitempty"`
	At            *time.Time      `json:"at,omitempty"`
	RecordedAt    time.Time       `json:"recorded_at"`
	Heading       string          `json:"heading,omitempty"`
	Detail        string          `json:"detail,omitempty"`
	ReadingID     *pgtype.UUID    `json:"reading_id,omitempty"`
	Reading       *pgtype.Numeric `json:"reading,omitempty"`
	Unit          *string         `json:"unit,omitempty"`
	ObservedOn    *pgtype.Date    `json:"observed_on,omitempty"`
	ReadingOrigin *string         `json:"reading_origin,omitempty"`
	Cost          *pgtype.Numeric `json:"cost,omitempty"`
	Currency      *string         `json:"currency,omitempty"`
	Volume        *pgtype.Numeric `json:"volume,omitempty"`
	VolumeUnit    *string         `json:"volume_unit,omitempty"`
	MediaIDs      []pgtype.UUID   `json:"media_ids,omitempty"`
}

// ActivityCount counts one kind in one local year or "undated".
type ActivityCount struct {
	Kind  string `json:"kind"`
	Year  string `json:"year"`
	Count int    `json:"count"`
}

// ActivityPage contains up to [HistoryPageSize] matching entries. Counts
// always describe the entire visible history in the same database snapshot.
// PreviousOffset and NextOffset are absent at the beginning and end,
// respectively. A previous offset of zero links back to the first page.
type ActivityPage struct {
	Activity       []ActivityEntry `json:"activity"`
	Counts         []ActivityCount `json:"counts"`
	PreviousOffset *int            `json:"previous_offset,omitempty"`
	NextOffset     *int            `json:"next_offset,omitempty"`
}

// Keep this index narrow. Scan a vehicle's dates and IDs once, then enrich
// only the requested page. A reading shown on its parent's day needs no
// second row. A reading recorded on another day remains independently visible.
const activityIndex = `WITH records(kind,id,day,at,recorded_at,reading_id) AS (
    SELECT 'fuel',id,filled_on,filled_at,added,odometer_reading_id FROM public.fuel_fills
        WHERE vehicle_id=$1 AND deleted IS NULL
    UNION ALL SELECT 'work',id,coalesce(completed_on,started_on),NULL,added,coalesce(odometer_out_id,odometer_in_id)
        FROM public.work_records WHERE vehicle_id=$1 AND deleted IS NULL
    UNION ALL SELECT 'event',e.id,coalesce(e.started_on,e.finished_on,e.planned_start_on,e.planned_finish_on),
        NULL,e.added,(SELECT l.odometer_reading_id FROM public.event_odometer_readings l
            WHERE l.event_id=e.id AND l.vehicle_id=p.vehicle_id AND l.deleted IS NULL AND l.role IS NOT NULL
            ORDER BY l.role='start' DESC LIMIT 1)
        FROM public.events e JOIN public.event_vehicles p ON p.event_id=e.id
        WHERE p.vehicle_id=$1 AND p.deleted IS NULL AND e.deleted IS NULL
    UNION ALL SELECT 'logbook',id,occurred_on,occurred_at,added,odometer_reading_id FROM public.logbook_entries
        WHERE vehicle_id=$1 AND deleted IS NULL
    UNION ALL SELECT 'measurement',id,observed_on,observed_at,added,odometer_reading_id FROM public.measurement_sets
        WHERE vehicle_id=$1 AND deleted IS NULL
    UNION ALL SELECT 'squawk',id,observed_on,observed_at,added,odometer_reading_id FROM public.squawks
        WHERE vehicle_id=$1 AND deleted IS NULL
    UNION ALL SELECT 'expense',id,incurred_on,NULL,added,NULL FROM public.expenses
        WHERE vehicle_id=$1 AND deleted IS NULL
    UNION ALL SELECT 'registration',id,coalesce(starts_on,expires_on,issued_on),NULL,added,NULL FROM public.registrations
        WHERE vehicle_id=$1 AND deleted IS NULL
    UNION ALL SELECT 'wheels',id,performed_on,performed_at,added,odometer_reading_id FROM public.wheel_changes
        WHERE vehicle_id=$1 AND deleted IS NULL
), activity AS (
    SELECT * FROM records
    UNION ALL SELECT 'odometer',r.id,r.observed_on,r.observed_at,r.added,r.id
        FROM public.odometer_readings r WHERE r.vehicle_id=$1 AND r.deleted IS NULL
        AND NOT EXISTS (SELECT FROM records x WHERE x.reading_id=r.id AND x.day=r.observed_on)
), dated AS (
    SELECT *,coalesce(to_char(day,'YYYY'),'undated') AS year FROM activity
), totals AS (
    SELECT kind,year,count(*) AS count FROM dated GROUP BY kind,year ORDER BY year,kind
), selected AS (
    SELECT *,row_number() OVER (ORDER BY
        CASE WHEN $4='added' THEN recorded_at END DESC,
        CASE WHEN $4='oldest' THEN day END ASC NULLS LAST,
        CASE WHEN $4='oldest' THEN at END ASC NULLS LAST,
        day DESC NULLS LAST,at DESC NULLS LAST,id DESC,kind) AS position
    FROM dated WHERE ($2='' OR kind=$2) AND ($3='' OR year=$3)
    ORDER BY position LIMIT $5 OFFSET $6
)`

// Match each attachment once against the selected page. A file can be
// evidence for the record, its odometer or an individual measurement.
const activityEvidence = `, targets AS (
    SELECT position,kind,id FROM selected
    UNION ALL SELECT position,'odometer',reading_id FROM selected
        WHERE reading_id IS NOT NULL AND kind<>'odometer'
    UNION ALL SELECT a.position,'reading',v.id FROM selected a JOIN public.measurements v
        ON a.kind='measurement' AND v.measurement_set_id=a.id AND v.deleted IS NULL
), evidence AS (
    SELECT t.position,array_agg(DISTINCT b.media_id ORDER BY b.media_id) AS media_ids
    FROM public.media_attachments b JOIN targets t
        ON t.id=coalesce(b.fuel_fill_id,b.work_record_id,b.event_id,b.logbook_entry_id,b.squawk_id,
            b.expense_id,b.registration_id,b.odometer_reading_id,b.measurement_set_id,b.measurement_id)
        AND t.kind=CASE
            WHEN b.fuel_fill_id IS NOT NULL THEN 'fuel'
            WHEN b.work_record_id IS NOT NULL THEN 'work'
            WHEN b.event_id IS NOT NULL THEN 'event'
            WHEN b.logbook_entry_id IS NOT NULL THEN 'logbook'
            WHEN b.squawk_id IS NOT NULL THEN 'squawk'
            WHEN b.expense_id IS NOT NULL THEN 'expense'
            WHEN b.registration_id IS NOT NULL THEN 'registration'
            WHEN b.odometer_reading_id IS NOT NULL THEN 'odometer'
            WHEN b.measurement_set_id IS NOT NULL THEN 'measurement'
            WHEN b.measurement_id IS NOT NULL THEN 'reading' END
    JOIN public.media m ON m.id=b.media_id AND m.deleted IS NULL
    WHERE b.deleted IS NULL GROUP BY t.position
)`

const activityDetails = `, enriched AS (
    SELECT a.position,a.id,a.kind,a.day,a.at,a.recorded_at,
        left(coalesce(f.station,f.brand,w.summary,e.name,l.title,nullif(l.body,''),q.summary,x.description,
            g.jurisdiction,c.notes,metrics.heading),160) AS heading,
        left(CASE a.kind
            WHEN 'fuel' THEN f.fuel_grade
            WHEN 'work' THEN concat_ws(' · ',CASE WHEN w.completed_on IS NOT NULL THEN 'Complete'
                WHEN w.started_on IS NOT NULL THEN 'In progress' ELSE 'Pending' END,
                shop.name,w.invoice_number)
            WHEN 'event' THEN concat_ws(' · ',CASE WHEN ev.attended IS FALSE THEN 'Did not attend'
                WHEN ev.attended THEN 'Attended'
                WHEN ev.planned OR (e.started_on IS NULL AND e.finished_on IS NULL) THEN 'Planned' END,e.kind,e.location)
            WHEN 'registration' THEN concat_ws(' · ',g.plate,g.registration_class)
            WHEN 'squawk' THEN q.status
            WHEN 'expense' THEN x.vendor
            WHEN 'measurement' THEN concat_ws(' · ',metrics.names,ms.notes) END,160) AS detail,
        r.id AS reading_id,r.reading,r.unit,r.observed_on,r.origin AS reading_origin,coalesce(f.cost,w.cost,x.cost,g.cost) AS cost,
        coalesce(f.currency,w.currency,x.currency,g.currency) AS currency,f.volume,f.volume_unit,
        evidence.media_ids
    FROM selected a LEFT JOIN evidence ON evidence.position=a.position
    LEFT JOIN public.odometer_readings r ON r.id=a.reading_id AND r.vehicle_id=$1 AND r.deleted IS NULL
    LEFT JOIN public.fuel_fills f ON a.kind='fuel' AND f.id=a.id
    LEFT JOIN public.work_records w ON a.kind='work' AND w.id=a.id
    LEFT JOIN public.workshops shop ON shop.id=w.workshop_id
    LEFT JOIN public.events e ON a.kind='event' AND e.id=a.id
    LEFT JOIN public.event_vehicles ev ON ev.event_id=e.id AND ev.vehicle_id=$1 AND ev.deleted IS NULL
    LEFT JOIN public.logbook_entries l ON a.kind='logbook' AND l.id=a.id
    LEFT JOIN public.squawks q ON a.kind='squawk' AND q.id=a.id
    LEFT JOIN public.expenses x ON a.kind='expense' AND x.id=a.id
    LEFT JOIN public.registrations g ON a.kind='registration' AND g.id=a.id
    LEFT JOIN public.wheel_changes c ON a.kind='wheels' AND c.id=a.id
    LEFT JOIN public.measurement_sets ms ON a.kind='measurement' AND ms.id=a.id
    LEFT JOIN LATERAL (
        SELECT CASE WHEN count(*)=1 THEN concat_ws(' · ',left(min(k.name),80),
            min(CASE v.boolean_value WHEN true THEN 'Yes' WHEN false THEN 'No'
                ELSE concat_ws(' ',v.qualifier,v.value,v.unit) END))
            ELSE count(*)::text || ' readings' END AS heading,
            CASE WHEN count(*)>1 THEN string_agg(DISTINCT k.name,', ' ORDER BY k.name) END AS names
        FROM public.measurements v JOIN public.metrics k ON k.id=v.metric_id
        WHERE v.measurement_set_id=ms.id AND v.deleted IS NULL
    ) metrics ON ms.id IS NOT NULL
)
SELECT coalesce((SELECT json_agg(enriched ORDER BY position) FROM enriched),'[]'),
       coalesce((SELECT json_agg(totals) FROM totals),'[]')
FROM public.vehicles WHERE id=$1 AND deleted IS NULL`

// VehicleActivity lists dated and undated records, including retired
// vehicles. Filters never change the coverage counts. Missing or withdrawn
// vehicles return [ErrRecordNotFound].
func VehicleActivity(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID, filter ActivityFilter) (ActivityPage, error) {
	var result ActivityPage
	err := db.QueryRow(ctx, activityIndex+activityEvidence+activityDetails, id, filter.Kind, filter.Year,
		filter.Sort, HistoryPageSize+1, filter.Offset).Scan(&result.Activity, &result.Counts)
	if err != nil {
		return ActivityPage{}, recordError(err)
	}
	if filter.Offset > 0 {
		previous := max(0, filter.Offset-HistoryPageSize)
		result.PreviousOffset = &previous
	}
	result.Activity, result.NextOffset, err = page(result.Activity, filter.Offset)
	// PostgreSQL's JSON aggregate bypasses the UTC timestamp codec used by
	// record reads. Keep timeline instants identical to those on the record.
	for i := range result.Activity {
		entry := &result.Activity[i]
		entry.RecordedAt = entry.RecordedAt.UTC()
		if entry.At != nil {
			*entry.At = entry.At.UTC()
		}
	}
	return result, err
}
