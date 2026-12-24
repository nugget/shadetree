package store

import (
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
)

func TestWorkshopCalendar(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	app := dbtest.OpenPool(t, dbtest.WithSetting(t, a.AppURL, "TimeZone", "UTC"))
	owner := dbtest.OpenPool(t, a.OwnerURL)
	if err := database.Migrate(ctx, app, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	// Pick a workshop where the date differs from UTC and local midnight
	// is at least an hour away.
	var zone string
	var today pgtype.Date
	err := app.QueryRow(ctx, `WITH local_zone AS (
		SELECT CASE WHEN extract(hour FROM CURRENT_TIMESTAMP)<11
			THEN 'Etc/GMT+12' ELSE 'Pacific/Kiritimati' END AS name)
		SELECT name,(CURRENT_TIMESTAMP AT TIME ZONE name)::date FROM local_zone
		WHERE (CURRENT_TIMESTAMP AT TIME ZONE name)::date <> CURRENT_DATE`).Scan(&zone, &today)
	if err != nil {
		t.Fatal(err)
	}
	remote := dbtest.OpenPool(t, dbtest.WithSetting(t, a.AppURL, "TimeZone", zone))
	var fallback bool
	if err := remote.QueryRow(ctx, `SELECT evaluated_on=(CURRENT_TIMESTAMP AT TIME ZONE 'UTC')::date
		FROM workshop_calendar`).Scan(&fallback); err != nil || !fallback {
		t.Fatalf("expected UTC without a workshop zone: %v", err)
	}
	if _, err := owner.Exec(ctx, "UPDATE site_settings SET time_zone=$1", zone); err != nil {
		t.Fatal(err)
	}
	var car pgtype.UUID
	err = owner.QueryRow(ctx, `WITH cars AS (
		INSERT INTO vehicles(display_name,retired_on) VALUES ('Active',$1::date+1),('Retired',$1::date)
		RETURNING id,display_name
	), active AS (SELECT id FROM cars WHERE display_name='Active'),
	task AS (INSERT INTO services(name) VALUES ('Oil') RETURNING id),
	rules AS (INSERT INTO service_schedules(vehicle_id,service_id,source,schedule_kind,interval_months,enabled)
		SELECT cars.id,task.id,'owner','rolling',6,true FROM cars,task),
	terms AS (INSERT INTO registrations(vehicle_id,starts_on,expires_on)
		SELECT id,$1::date-365,$1::date FROM active),
	meters AS (INSERT INTO odometer_readings(vehicle_id,observed_on,reading,unit)
		SELECT id,$1::date+n,100+n,'mi' FROM active,generate_series(0,1) n RETURNING id,vehicle_id,observed_on),
	jobs AS (INSERT INTO work_records(vehicle_id,provider_kind,summary,completed_on,odometer_out_id)
		SELECT vehicle_id,'external','Oil change',observed_on,id FROM meters RETURNING id),
	credits AS (INSERT INTO work_record_services(work_record_id,service_id) SELECT jobs.id,task.id FROM jobs,task)
	SELECT id FROM active`, today).Scan(&car)
	if err != nil {
		t.Fatal(err)
	}
	fleet, err := Fleet(ctx, app, "active")
	if err != nil || len(fleet) != 1 || fleet[0].ID != car {
		t.Fatalf("active fleet on %v: %v, %v", today, fleet, err)
	}
	view, err := VehicleOverview(ctx, app, car)
	if err != nil || view.AsOf != today || view.ObservedOn == nil || *view.ObservedOn != today ||
		view.LastWorkOn == nil || *view.LastWorkOn != today || view.CoverageStatus == nil || *view.CoverageStatus != "current" {
		t.Fatalf("overview on %v: %+v, %v", today, view, err)
	}
	rules, err := ServiceReminders(ctx, app)
	if err != nil || len(rules) != 1 || rules[0].VehicleID != car || rules[0].AsOf != today ||
		rules[0].ObservedOn == nil || *rules[0].ObservedOn != today || rules[0].CompletedOn == nil || *rules[0].CompletedOn != today {
		t.Fatalf("service on %v: %+v, %v", today, rules, err)
	}
	terms, err := RegistrationRenewals(ctx, app)
	if err != nil || len(terms) != 1 || terms[0].VehicleID != car || terms[0].CoverageStatus != "current" ||
		terms[0].DaysUntilRenewal == nil || *terms[0].DaysUntilRenewal != 0 {
		t.Fatalf("renewal on %v: %+v, %v", today, terms, err)
	}
}

func TestActivityUsesRecordInstants(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := dbtest.OpenPool(t, dbtest.WithSetting(t, dbtest.NewDatabase(t), "TimeZone", "America/Chicago"))
	if err := database.Migrate(ctx, db, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	var car, id pgtype.UUID
	err := db.QueryRow(ctx, `WITH car AS (INSERT INTO vehicles(display_name) VALUES ('Example') RETURNING id)
		INSERT INTO odometer_readings(vehicle_id,observed_on,observed_at,reading,unit)
		SELECT id,'2025-12-11','2025-12-11 23:00:00.123456-06',100,'mi' FROM car
		RETURNING vehicle_id,id`).Scan(&car, &id)
	if err != nil {
		t.Fatal(err)
	}
	record, _, err := OdometerReading(ctx, db, id)
	if err != nil {
		t.Fatal(err)
	}
	page, err := VehicleActivity(ctx, db, car, ActivityFilter{})
	if err != nil || len(page.Activity) != 1 {
		t.Fatalf("expected one reading: %v", err)
	}
	row := page.Activity[0]
	if row.At == nil || record.ObservedAt == nil || *row.At != *record.ObservedAt ||
		row.RecordedAt.Location() != time.UTC || row.Day == nil || *row.Day != record.ObservedOn {
		t.Fatalf("timeline and record disagree: %+v, %+v", row, record)
	}
}

func TestRenewalDeadlines(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := dbtest.NewPool(t)
	for _, tc := range []struct {
		name               string
		oldStart, newStart *int
		days               int32
		coverage           string
	}{
		{"both starts", new(-335), new(31), 395, "current"},
		{"only old start", new(-335), nil, 395, "current"},
		{"only new start", nil, new(31), 395, "unknown"},
		{"stickers only", nil, nil, 395, "unknown"},
		{"known gap", new(-335), new(32), 30, "current"},
		{"gap after sticker", nil, new(32), 30, "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var oldID, nextID pgtype.UUID
			err := db.QueryRow(ctx, `WITH car AS (
				INSERT INTO vehicles(display_name) VALUES ($1) RETURNING id
			), terms AS (
				INSERT INTO registrations(vehicle_id,starts_on,expires_on,remind_on)
				SELECT id,evaluated_on+start_day,evaluated_on+end_day,evaluated_on+end_day-7
				FROM car,workshop_calendar,(VALUES ($2::int,30),($3::int,395)) t(start_day,end_day)
				RETURNING id,expires_on
			)
			SELECT (SELECT id FROM terms ORDER BY expires_on LIMIT 1),
			       (SELECT id FROM terms ORDER BY expires_on DESC LIMIT 1)`, tc.name, tc.oldStart, tc.newStart).Scan(&oldID, &nextID)
			if err != nil {
				t.Fatal(err)
			}
			// A later sticker cannot erase a gap already on file.
			if tc.days == 30 {
				if _, err := db.Exec(ctx, `INSERT INTO registrations(vehicle_id,expires_on)
					SELECT vehicle_id,expires_on+365 FROM registrations WHERE id=$1`, nextID); err != nil {
					t.Fatal(err)
				}
			}
			var due pgtype.UUID
			var current *pgtype.UUID
			var coverage string
			var days, reminder int32
			err = db.QueryRow(ctx, `SELECT coverage_status,current_registration_id,renewal_registration_id,
				days_until_renewal,remind_on-evaluated_on
				FROM registration_renewals,workshop_calendar WHERE display_name=$1`, tc.name).
				Scan(&coverage, &current, &due, &days, &reminder)
			if err != nil {
				t.Fatal(err)
			}
			want := nextID
			if tc.days == 30 {
				want = oldID
			}
			if due != want || days != tc.days || reminder != tc.days-7 {
				t.Errorf("deadline from %v in %d days, reminder in %d, want %v in %d days", due, days, reminder, want, tc.days)
			}
			if coverage != tc.coverage || (current != nil) != (tc.oldStart != nil) || (current != nil && *current != oldID) {
				t.Errorf("coverage %s from %v, want %s", coverage, current, tc.coverage)
			}
		})
	}
}
