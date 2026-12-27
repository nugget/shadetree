package store

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/work"
)

// ServiceReminder identifies an enabled rule, the visit used for credit
// and the most recent unambiguous meter reading, when known. The latter
// keeps its original unit. DueOdometer uses DistanceUnit.
type ServiceReminder struct {
	ServiceScheduleID pgtype.UUID     `json:"service_schedule_id"`
	VehicleID         pgtype.UUID     `json:"vehicle_id"`
	DisplayName       string          `json:"display_name"`
	ServiceID         pgtype.UUID     `json:"service_id"`
	ServiceName       string          `json:"service_name"`
	Indicator         *string         `json:"indicator,omitempty"`
	IndicatorPNG      *[]byte         `json:"indicator_png,omitempty"`
	Source            string          `json:"source"`
	ScheduleKind      string          `json:"schedule_kind"`
	AsOf              pgtype.Date     `json:"as_of"`
	WorkRecordID      *pgtype.UUID    `json:"work_record_id,omitempty"`
	CompletedOn       *pgtype.Date    `json:"completed_on,omitempty"`
	Reading           *pgtype.Numeric `json:"reading,omitempty"`
	Unit              *string         `json:"unit,omitempty"`
	ObservedOn        *pgtype.Date    `json:"observed_on,omitempty"`
	DistanceUnit      *string         `json:"distance_unit,omitempty"`
	IntervalMonths    *int32          `json:"interval_months,omitempty"`
	IntervalDistance  *pgtype.Numeric `json:"interval_distance,omitempty"`
	work.Deadline
}

// Group same-day rolling credits so conflicting meter values leave only
// the calendar baseline. Fixed credit follows the highest milestone.
const reminderQuery = `
SELECT p.id,` + scheduleColumns + `,v.display_name,k.name,k.indicator,k.indicator_png,calendar.evaluated_on,v.first_in_service_on,
    credit.id,credit.completed_on,credit.occurrence,credit.reading,credit.unit,m.reading,m.unit,m.observed_on
FROM public.service_schedules p
CROSS JOIN public.workshop_calendar calendar
JOIN public.vehicles v ON v.id=p.vehicle_id
JOIN public.services k ON k.id=p.service_id
LEFT JOIN public.latest_odometer m ON m.vehicle_id=p.vehicle_id
LEFT JOIN LATERAL (
    SELECT CASE WHEN count(*)=1 THEN (array_agg(w.id))[1] END AS id,w.completed_on,
        CASE WHEN p.schedule_kind<>'rolling' THEN l.occurrence END AS occurrence,
        CASE WHEN count(DISTINCT (base.reading,base.unit))=1 THEN max(base.reading) END AS reading,
        CASE WHEN count(DISTINCT (base.reading,base.unit))=1 THEN max(base.unit) END AS unit
    FROM public.work_records w JOIN public.work_record_services l ON l.work_record_id=w.id
    LEFT JOIN public.odometer_readings base ON base.id=coalesce(w.odometer_out_id,w.odometer_in_id)
        AND base.deleted IS NULL AND base.origin IS DISTINCT FROM 'synthetic' AND base.observed_on<=calendar.evaluated_on
    WHERE w.vehicle_id=p.vehicle_id AND l.service_id=p.service_id
        AND w.deleted IS NULL AND l.deleted IS NULL AND w.completed_on<=calendar.evaluated_on
        AND (p.schedule_kind='rolling' OR l.service_schedule_id=p.id)
    GROUP BY w.completed_on,CASE WHEN p.schedule_kind<>'rolling' THEN l.occurrence END
    ORDER BY occurrence DESC NULLS LAST,w.completed_on DESC LIMIT 1
) credit ON true
WHERE p.enabled AND p.deleted IS NULL AND k.deleted IS NULL AND v.deleted IS NULL
    AND ($1::uuid IS NULL OR p.vehicle_id=$1)
    AND (v.retired_on IS NULL OR v.retired_on>calendar.evaluated_on)
ORDER BY v.display_name COLLATE "C",v.id,k.name COLLATE "C",p.id`

// ServiceReminders lists outstanding enabled rules for active vehicles
// and services as of the workshop day. Order by vehicle name and ID, then
// service name and rule ID. An empty result is a non-nil slice.
func ServiceReminders(ctx context.Context, db *pgxpool.Pool) ([]ServiceReminder, error) {
	return reminders(ctx, db, pgtype.UUID{}, work.Horizon{})
}

// ReminderPage keeps the comparison dates available even when no service
// is scheduled. ProjectedOn is absent for a zero horizon.
type ReminderPage struct {
	Reminders   []ServiceReminder `json:"reminders"`
	AsOf        pgtype.Date       `json:"as_of"`
	ProjectedOn *pgtype.Date      `json:"projected_on,omitempty"`
}

// ProjectReminders compares the same active rules and recorded evidence as
// [ServiceReminders] at a second point in time and distance. A valid vehicle
// ID limits the result to that vehicle. Reminders is always a non-nil slice
// on success.
func ProjectReminders(ctx context.Context, db *pgxpool.Pool, vehicle pgtype.UUID, ahead work.Horizon) (ReminderPage, error) {
	list, err := reminders(ctx, db, vehicle, ahead)
	if err != nil {
		return ReminderPage{}, err
	}
	page := ReminderPage{Reminders: list}
	if len(list) > 0 {
		page.AsOf = list[0].AsOf
	} else if err := db.QueryRow(ctx, "SELECT evaluated_on FROM public.workshop_calendar").Scan(&page.AsOf); err != nil {
		return ReminderPage{}, recordError(err)
	}
	page.ProjectedOn, err = ahead.ProjectedOn(page.AsOf)
	return page, err
}

func reminders(ctx context.Context, db *pgxpool.Pool, vehicle pgtype.UUID, ahead work.Horizon) ([]ServiceReminder, error) {
	rows, err := db.Query(ctx, reminderQuery, numericText(), vehicle)
	if err != nil {
		return nil, recordError(err)
	}
	defer rows.Close()
	list := []ServiceReminder{}
	for rows.Next() {
		r, err := readReminder(rows, ahead)
		if err != nil {
			return nil, err
		}
		if r != nil {
			list = append(list, *r)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, recordError(err)
	}
	return list, nil
}

func readReminder(row pgx.Row, ahead work.Horizon) (*ServiceReminder, error) {
	var s work.Schedule
	var r ServiceReminder
	var b work.Baseline
	dest := append([]any{&r.ServiceScheduleID}, scheduleDest(&s)...)
	err := row.Scan(append(dest, &r.DisplayName, &r.ServiceName, &r.Indicator, &r.IndicatorPNG, &b.Today, &b.FirstInServiceOn,
		&r.WorkRecordID, &b.CompletedOn, &b.Occurrence, &b.CompletedReading, &b.CompletedUnit, &b.LatestReading, &b.LatestUnit, &r.ObservedOn)...)
	if err != nil {
		return nil, recordError(err)
	}
	d, err := s.Project(b, ahead)
	if err != nil || d == nil {
		return nil, err
	}
	r.VehicleID, r.ServiceID, r.Source, r.ScheduleKind = s.VehicleID, s.ServiceID, s.Source, s.ScheduleKind
	r.IntervalMonths, r.IntervalDistance = s.IntervalMonths, s.IntervalDistance
	r.AsOf, r.CompletedOn, r.DistanceUnit = b.Today, b.CompletedOn, s.DistanceUnit
	r.Reading, r.Unit, r.Deadline = b.LatestReading, b.LatestUnit, *d
	return &r, nil
}
