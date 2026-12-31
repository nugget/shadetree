package database_test

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/work"
)

func TestUpgradeAsLocalOwner(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	app := dbtest.OpenPool(t, dbtest.WithSetting(t, a.AppURL, "pool_max_conns", "1"))
	owner := dbtest.OpenPool(t, a.OwnerURL)
	versions, err := database.LoadMigrations(database.EmbeddedMigrations)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.RunMigrations(ctx, app, versions[:1], discardLogger()); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, "INSERT INTO public.vehicles(display_name) VALUES ('Existing')"); err != nil {
		t.Fatal(err)
	}
	checkLogin := func() {
		t.Helper()
		var ok bool
		if err := app.QueryRow(ctx, `SELECT current_user = session_user
			AND NOT pg_has_role($1::name,'USAGE') AND pg_has_role($1::name,'SET')`, a.Owner).Scan(&ok); err != nil || !ok {
			t.Fatalf("owner privileges escaped the migration transaction: %v", err)
		}
	}
	checkLogin()
	// Fail after changing grants. Both the grant and the role switch must roll back.
	broken := []database.Migration{versions[0], database.NewMigration(2, "0002_broken.sql",
		"GRANT DELETE ON public.vehicles TO SESSION_USER; SELECT 1/0")}
	if err := database.RunMigrations(ctx, app, broken, discardLogger()); err == nil {
		t.Fatal("expected migration failure")
	}
	checkLogin()
	if err := database.Migrate(ctx, app, discardLogger()); err != nil {
		t.Fatal(err)
	}
	checkLogin()
	var ok bool
	if err := app.QueryRow(ctx, `SELECT
		(SELECT bool_and(relowner = $1::regrole) FROM pg_class
		 WHERE oid IN ('public.schema_migrations'::regclass, 'public.vehicles'::regclass))
		AND (SELECT count(*)=1 FROM public.vehicles WHERE display_name='Existing')
		AND has_column_privilege('public.vehicles','display_name','INSERT')
		AND NOT has_table_privilege('public.vehicles','DELETE')
		AND NOT has_column_privilege('public.vehicles','added_by','UPDATE')
		AND NOT has_any_column_privilege('public.api_tokens','INSERT')
		AND NOT has_any_column_privilege('public.schema_migrations','UPDATE')`, a.Owner).Scan(&ok); err != nil || !ok {
		t.Fatalf("upgrade changed ownership, privileges or archive contents: %v", err)
	}
	_, err = app.Exec(ctx, "INSERT INTO public.vehicles(display_name) VALUES ('Missing actor')")
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" || pgErr.Message != "An authenticated Shadetree user is required for this write" {
		t.Fatalf("expected attribution trigger rejection, got %v", err)
	}
}

func TestHistoryUpgrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	app := dbtest.OpenPool(t, a.AppURL)
	owner := dbtest.OpenPool(t, a.OwnerURL)
	versions, err := database.LoadMigrations(database.EmbeddedMigrations)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.RunMigrations(ctx, app, versions[:2], discardLogger()); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `WITH car AS (
		INSERT INTO vehicles(display_name) VALUES ('Existing') RETURNING id
	), meter AS (
		INSERT INTO odometer_readings(vehicle_id,observed_on,reading,unit)
		SELECT id,'2026-01-01',0,'mi' FROM car RETURNING vehicle_id,id
	)
	INSERT INTO fuel_fills(vehicle_id,odometer_reading_id,filled_on,volume,volume_unit)
	SELECT vehicle_id,id,'2026-01-01',12.25,'L' FROM meter`); err != nil {
		t.Fatal(err)
	}
	if err := database.RunMigrations(ctx, app, versions[:5], discardLogger()); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"public.odometer_readings", "public.fuel_fills"} {
		var allowed bool
		if err := app.QueryRow(ctx, `SELECT has_column_privilege($1,'vehicle_id','UPDATE')`, table).Scan(&allowed); err != nil || allowed {
			t.Fatalf("unexpected reassignment access before migration for %s: %v", table, err)
		}
	}
	if err := database.Migrate(ctx, app, discardLogger()); err != nil {
		t.Fatal(err)
	}
	var ok bool
	err = app.QueryRow(ctx, `SELECT count(*)=1 FROM fuel_fills f
		JOIN odometer_readings r ON r.id=f.odometer_reading_id AND r.vehicle_id=f.vehicle_id
		WHERE r.reading=0 AND f.volume=12.25 AND f.volume_unit='L'`).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("lost existing purchase: %v", err)
	}
	for _, table := range []string{"public.odometer_readings", "public.fuel_fills"} {
		err := app.QueryRow(ctx, `SELECT NOT has_table_privilege($1,'DELETE')
			AND has_column_privilege($1,'vehicle_id','UPDATE')
			AND NOT has_column_privilege($1,'id','UPDATE')
			AND has_column_privilege($1,'deleted','UPDATE')
			AND NOT has_column_privilege($1,'deleted','INSERT')
			AND (SELECT bool_and(NOT has_column_privilege($1,col,'UPDATE')
				AND NOT has_column_privilege($1,col,'INSERT'))
				FROM unnest(ARRAY['added','changed','added_by','changed_by']) AS col)`, table).Scan(&ok)
		if err != nil || !ok {
			t.Fatalf("unexpected grants for %s: %v", table, err)
		}
	}
}

func TestMediaUpgrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	app := dbtest.OpenPool(t, a.AppURL)
	owner := dbtest.OpenPool(t, a.OwnerURL)
	versions, err := database.LoadMigrations(database.EmbeddedMigrations)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.RunMigrations(ctx, app, versions[:3], discardLogger()); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `WITH car AS (INSERT INTO vehicles(display_name) VALUES ('Existing') RETURNING id),
        receipt AS (INSERT INTO media(content,content_type) VALUES ('synthetic','text/plain') RETURNING id)
        INSERT INTO media_attachments(vehicle_id,media_id,caption) SELECT car.id,receipt.id,'Example' FROM car,receipt`); err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(ctx, app, discardLogger()); err != nil {
		t.Fatal(err)
	}
	var ok bool
	if err := app.QueryRow(ctx, `SELECT count(*)=1 FROM media_attachments a JOIN media m ON m.id=a.media_id
        WHERE a.caption='Example' AND m.content='synthetic' AND m.byte_size=9`).Scan(&ok); err != nil || !ok {
		t.Fatalf("lost pre-upgrade original or link: %v", err)
	}
	for _, query := range []string{
		"UPDATE media SET content='changed' WHERE false",
		"INSERT INTO media(deleted) SELECT now() WHERE false",
		"UPDATE media_attachments SET media_id=NULL WHERE false",
		"UPDATE media_attachments SET fuel_fill_id=NULL WHERE false",
		"UPDATE media_attachments SET vehicle_id=NULL WHERE false",
		"UPDATE media_attachments SET odometer_reading_id=NULL WHERE false",
		"INSERT INTO media_attachments(deleted) SELECT now() WHERE false",
		"INSERT INTO media_attachments(service_guide_id) SELECT NULL::uuid WHERE false",
		"DELETE FROM media_attachments WHERE false",
		"DELETE FROM media WHERE false",
	} {
		_, err := app.Exec(ctx, query)
		var pe *pgconn.PgError
		if !errors.As(err, &pe) || pe.Code != "42501" {
			t.Errorf("expected insufficient privileges for %s, got %v", query, err)
		}
	}
}

func TestAccountUpgrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	db := dbtest.OpenPool(t, a.AppURL)
	owner := dbtest.OpenPool(t, a.OwnerURL)
	log := discardLogger()
	migrations, err := database.LoadMigrations(database.EmbeddedMigrations)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.RunMigrations(ctx, db, migrations[:4], log); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `INSERT INTO users(username,is_admin,disabled) VALUES
        ('member',false,NULL),('admin',true,NULL),('inactive',true,now())`); err != nil {
		t.Fatal(err)
	}
	tokens := map[string]string{}
	for _, name := range []string{"admin", "member"} {
		_, token, err := store.IssueToken(ctx, db, name, "before", nil)
		if err != nil {
			t.Fatal(err)
		}
		tokens[name] = token
	}
	if err := database.Migrate(ctx, db, log); err != nil {
		t.Fatal(err)
	}
	for name, token := range tokens {
		user, err := store.Authenticate(ctx, db, token)
		if err != nil || !user.ID.Valid || user.Role != store.Role(name) {
			t.Fatalf("lost %s access during upgrade: %v", name, err)
		}
	}
	var ok bool
	if err := owner.QueryRow(ctx, `SELECT role='admin' AND disabled IS NOT NULL AND added=changed
        FROM users WHERE username='inactive'`).Scan(&ok); err != nil || !ok {
		t.Fatalf("inactive account changed: %v", err)
	}
	if _, err := db.Exec(ctx, "UPDATE users SET role='admin'"); err == nil {
		t.Fatal("runtime login can promote users without an actor")
	}
	if _, err := owner.Exec(ctx, "UPDATE users SET role='unknown'"); err == nil {
		t.Fatal("unrecognized role accepted")
	}
}

func TestRegistrationUpgrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	app := dbtest.OpenPool(t, a.AppURL)
	owner := dbtest.OpenPool(t, a.OwnerURL)
	versions, err := database.LoadMigrations(database.EmbeddedMigrations)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.RunMigrations(ctx, app, versions[:7], discardLogger()); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `WITH car AS (INSERT INTO vehicles(display_name) VALUES ('Existing') RETURNING id),
        term AS (INSERT INTO registrations(vehicle_id,starts_on,expires_on)
                 SELECT id,today-10,today+15 FROM car,
                     (SELECT (CURRENT_TIMESTAMP AT TIME ZONE 'UTC')::date AS today) d RETURNING id),
        receipt AS (INSERT INTO media(content,content_type) VALUES ('synthetic','text/plain') RETURNING id)
        INSERT INTO media_attachments(registration_id,media_id) SELECT term.id,receipt.id FROM term,receipt`); err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(ctx, app, discardLogger()); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckAccess(ctx, app); err != nil {
		t.Fatal(err)
	}
	var ok bool
	if err := app.QueryRow(ctx, `SELECT count(*)=1 FROM registration_renewals n
        JOIN registrations g ON g.id=n.current_registration_id
        JOIN media_attachments a ON a.registration_id=g.id JOIN media m ON m.id=a.media_id
        WHERE n.days_until_renewal=15 AND m.content='synthetic'`).Scan(&ok); err != nil || !ok {
		t.Fatalf("lost registration or evidence: %v", err)
	}
	for _, query := range []string{
		"UPDATE media_attachments SET registration_id=NULL WHERE false",
		"UPDATE registrations SET added_by=NULL WHERE false",
		"DELETE FROM registrations WHERE false",
	} {
		_, err := app.Exec(ctx, query)
		var pe *pgconn.PgError
		if !errors.As(err, &pe) || pe.Code != "42501" {
			t.Errorf("expected insufficient privileges for %s, got %v", query, err)
		}
	}
}

func TestWorkshopUpgrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	db := dbtest.OpenPool(t, a.AppURL)
	owner := dbtest.OpenPool(t, a.OwnerURL)
	versions, err := database.LoadMigrations(database.EmbeddedMigrations)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.RunMigrations(ctx, db, versions[:8], discardLogger()); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `WITH tech AS (INSERT INTO users(username,display_name,disabled)
            VALUES ('old','Historical name',now()) RETURNING id),
        car AS (INSERT INTO vehicles(display_name) VALUES ('Car') RETURNING id),
        job AS (INSERT INTO work_records(vehicle_id,summary,provider_kind,completed_on)
            SELECT id,'Earlier service','in_house',CURRENT_DATE FROM car RETURNING id)
        INSERT INTO work_record_technicians(work_record_id,user_id) SELECT job.id,tech.id FROM job,tech`); err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(ctx, db, discardLogger()); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckAccess(ctx, db); err != nil {
		t.Fatal(err)
	}
	var ok bool
	if err := db.QueryRow(ctx, `SELECT count(*)=1 FROM work_records w JOIN work_record_technicians l ON l.work_record_id=w.id
        JOIN technicians t ON t.id=l.user_id WHERE t.name='Historical name' AND t.inactive AND w.summary='Earlier service'`).Scan(&ok); err != nil || !ok {
		t.Fatalf("missing existing job or attribution: %v", err)
	}
	for _, query := range []string{
		"SELECT added_by FROM users", "SELECT changed_by FROM users",
		"UPDATE squawks SET reported_by=NULL WHERE false", "UPDATE squawk_updates SET notes='' WHERE false",
		"UPDATE media_attachments SET work_record_id=NULL WHERE false", "UPDATE media_attachments SET squawk_id=NULL WHERE false",
		"UPDATE work_record_technicians SET user_id=NULL WHERE false", "DELETE FROM work_records WHERE false",
	} {
		_, err := db.Exec(ctx, query)
		var pe *pgconn.PgError
		if !errors.As(err, &pe) || pe.Code != "42501" {
			t.Errorf("expected insufficient privileges for %s, got %v", query, err)
		}
	}
}

func TestMeasurementUpgrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	app := dbtest.OpenPool(t, a.AppURL)
	owner := dbtest.OpenPool(t, a.OwnerURL)
	versions, err := database.LoadMigrations(database.EmbeddedMigrations)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.RunMigrations(ctx, app, versions[:9], discardLogger()); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `WITH car AS (INSERT INTO vehicles(display_name) VALUES('Example') RETURNING id),
        metric AS (INSERT INTO metrics(name) VALUES('Depth') RETURNING id),
        sample AS (INSERT INTO measurement_sets(vehicle_id,observed_on) SELECT id,CURRENT_DATE FROM car RETURNING id)
        INSERT INTO measurements(measurement_set_id,metric_id,value,unit) SELECT sample.id,metric.id,0.00,'mm' FROM sample,metric`); err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(ctx, app, discardLogger()); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckAccess(ctx, app); err != nil {
		t.Fatal(err)
	}
	var ok bool
	if err := app.QueryRow(ctx, `SELECT count(*)=1 FROM measurements m JOIN metrics k ON k.id=m.metric_id
        JOIN measurement_sets s ON s.id=m.measurement_set_id WHERE m.value::text='0.00' AND k.name='Depth'`).Scan(&ok); err != nil || !ok {
		t.Fatalf("pre-upgrade measurement lost: %v", err)
	}
	for _, q := range []string{
		"UPDATE metrics SET result_kind='boolean' WHERE false",
		"UPDATE measurements SET measurement_set_id=NULL WHERE false",
		"UPDATE media_attachments SET measurement_id=NULL WHERE false",
		"UPDATE media_attachments SET measurement_set_id=NULL WHERE false",
		"UPDATE measurement_sets SET added_by=NULL WHERE false",
		"SELECT * FROM service_guides",
		"DELETE FROM measurements WHERE false",
	} {
		_, err := app.Exec(ctx, q)
		var pe *pgconn.PgError
		if !errors.As(err, &pe) || pe.Code != "42501" {
			t.Errorf("expected insufficient privileges for %s, got %v", q, err)
		}
	}
}

func TestScheduleUpgrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	app := dbtest.OpenPool(t, a.AppURL)
	owner := dbtest.OpenPool(t, a.OwnerURL)
	versions, err := database.LoadMigrations(database.EmbeddedMigrations)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.RunMigrations(ctx, app, versions[:10], discardLogger()); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `WITH car AS (INSERT INTO vehicles(display_name) VALUES('Example') RETURNING id),
		task AS (INSERT INTO services(name) VALUES('Inspection') RETURNING id),
		job AS (INSERT INTO work_records(vehicle_id,provider_kind,summary,completed_on)
			SELECT car.id,'external','Completed',(CURRENT_TIMESTAMP AT TIME ZONE 'UTC')::date FROM car RETURNING id)
		INSERT INTO work_record_services(work_record_id,service_id,notes) SELECT job.id,task.id,'Earlier' FROM job,task`); err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(ctx, app, discardLogger()); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckAccess(ctx, app); err != nil {
		t.Fatal(err)
	}
	var actor, key pgtype.UUID
	if err := owner.QueryRow(ctx, "INSERT INTO users(username) VALUES ('member') RETURNING id,uuidv7()").Scan(&actor, &key); err != nil {
		t.Fatal(err)
	}
	months := int32(6)
	rule := work.Schedule{Source: "owner", ScheduleKind: "rolling", IntervalMonths: &months, Enabled: true}
	if err := app.QueryRow(ctx, `SELECT w.vehicle_id,l.service_id FROM work_record_services l
		JOIN work_records w ON w.id=l.work_record_id WHERE l.notes='Earlier'`).Scan(&rule.VehicleID, &rule.ServiceID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateSchedule(ctx, app, actor, key, rule); err != nil {
		t.Fatal(err)
	}
	reminders, err := store.ServiceReminders(ctx, app)
	if err != nil || len(reminders) != 1 || reminders[0].Status != "upcoming" || reminders[0].CompletedOn == nil || reminders[0].DueOn == nil {
		t.Fatalf("missing earlier service credit: %v, %v", reminders, err)
	}
	for _, q := range []string{
		"UPDATE service_schedules SET vehicle_id=NULL WHERE false",
		"UPDATE service_schedules SET service_id=NULL WHERE false",
		"UPDATE media_attachments SET service_schedule_id=NULL WHERE false",
		"UPDATE work_record_services SET work_record_id=NULL WHERE false",
		"DELETE FROM service_schedules WHERE false",
	} {
		_, err := app.Exec(ctx, q)
		var pe *pgconn.PgError
		if !errors.As(err, &pe) || pe.Code != "42501" {
			t.Errorf("expected insufficient privileges for %s, got %v", q, err)
		}
	}
}

func TestWorkJournalUpgrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	db := dbtest.OpenPool(t, a.AppURL)
	owner := dbtest.OpenPool(t, a.OwnerURL)
	versions, err := database.LoadMigrations(database.EmbeddedMigrations)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.RunMigrations(ctx, db, versions[:35], discardLogger()); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `WITH car AS (INSERT INTO vehicles(display_name) VALUES ('Car') RETURNING id),
        jobs AS (INSERT INTO work_records(vehicle_id,summary,provider_kind)
            SELECT car.id,summary,'in_house' FROM car CROSS JOIN (VALUES ('First'),('Second')) s(summary)
            RETURNING id,summary),
        file AS (INSERT INTO media(content,content_type) VALUES ('synthetic','text/plain') RETURNING id)
        INSERT INTO media_attachments(media_id,work_record_id) SELECT file.id,jobs.id FROM file,jobs WHERE summary='First'`); err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(ctx, db, discardLogger()); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckAccess(ctx, db); err != nil {
		t.Fatal(err)
	}
	var ok bool
	if err := db.QueryRow(ctx, `SELECT count(*)=1 AND bool_and(work_update_id IS NULL)
        FROM media_attachments WHERE work_record_id IS NOT NULL`).Scan(&ok); err != nil || !ok {
		t.Fatalf("existing evidence changed: %v", err)
	}
	var actor pgtype.UUID
	if err := owner.QueryRow(ctx, "INSERT INTO users(username) VALUES ('mechanic') RETURNING id").Scan(&actor); err != nil {
		t.Fatal(err)
	}
	write := func(query string) error {
		return database.Write(ctx, db, actor, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, query)
			return err
		})
	}
	if err := write(`INSERT INTO work_updates(work_record_id,notes)
        SELECT id,'Inspection' FROM work_records WHERE summary='First'`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ code, query string }{
		{"23503", `INSERT INTO media_attachments(media_id,work_record_id,work_update_id)
            SELECT m.id,w.id,u.id FROM media m,work_records w,work_updates u WHERE w.summary='Second'`},
		{"23514", `INSERT INTO media_attachments(media_id,vehicle_id,work_update_id)
            SELECT m.id,v.id,u.id FROM media m,vehicles v,work_updates u`},
		{"42501", "UPDATE media_attachments SET work_update_id=NULL WHERE false"},
		{"42501", "UPDATE work_updates SET work_record_id=NULL WHERE false"},
		{"42501", "UPDATE work_updates SET added_by=NULL WHERE false"},
		{"42501", "DELETE FROM work_updates WHERE false"},
	} {
		err := write(tc.query)
		var pe *pgconn.PgError
		if !errors.As(err, &pe) || pe.Code != tc.code {
			t.Errorf("expected %s for %s, got %v", tc.code, tc.query, err)
		}
	}
}
