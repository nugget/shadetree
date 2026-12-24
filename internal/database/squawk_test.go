package database_test

import (
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
)

func TestSquawkAttemptUpgrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	app := dbtest.OpenPool(t, a.AppURL)
	owner := dbtest.OpenPool(t, a.OwnerURL)
	versions, err := database.LoadMigrations(database.EmbeddedMigrations)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.RunMigrations(ctx, app, versions[:25], discardLogger()); err != nil {
		t.Fatal(err)
	}
	// A visit can have both active and removed attempts before the upgrade.
	if _, err := owner.Exec(ctx, `WITH car AS (
		INSERT INTO vehicles(display_name) VALUES ('Van') RETURNING id
	), tech AS (
		INSERT INTO users(username) VALUES ('tech') RETURNING id
	), visit AS (
		INSERT INTO work_records(vehicle_id,provider_kind,summary)
		SELECT id,'external','Inspection' FROM car RETURNING id,vehicle_id
	), reports AS (
		INSERT INTO squawks(vehicle_id,reported_by,summary)
		SELECT car.id,tech.id,issue FROM car,tech,(VALUES ('Lamp'),('Rattle')) r(issue)
		RETURNING id,summary
	)
	INSERT INTO work_record_squawks(vehicle_id,work_record_id,squawk_id,outcome,deleted)
	SELECT visit.vehicle_id,visit.id,reports.id,'Checked '||reports.summary,
		CASE WHEN reports.summary='Lamp' THEN now() END
	FROM visit,reports`); err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(ctx, app, discardLogger()); err != nil {
		t.Fatal(err)
	}
	var ok bool
	err = app.QueryRow(ctx, `SELECT count(*)=2 AND bool_and(
		a.vehicle_id=w.vehicle_id AND a.vehicle_id=s.vehicle_id
		AND a.outcome IS NOT DISTINCT FROM 'Checked '||s.summary
		AND (a.deleted IS NULL)=(s.summary='Rattle')
		AND a.active_vehicle_id IS NOT DISTINCT FROM CASE WHEN s.summary='Rattle' THEN s.vehicle_id END)
		FROM work_record_squawks a JOIN work_records w ON w.id=a.work_record_id
		JOIN squawks s ON s.id=a.squawk_id`).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("upgrade changed the earlier attempts or their vehicle constraints: %v", err)
	}

	// A BEFORE trigger sees the old generated vehicle ID but not the new
	// one. Only a change to a stored fact should receive a new editor.
	var actor pgtype.UUID
	if err := owner.QueryRow(ctx, "SELECT id FROM users WHERE username='tech'").Scan(&actor); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		outcome string
		edited  bool
	}{
		{"Checked Rattle", false},
		{"Adjusted bracket", true},
	} {
		var unchanged, edited bool
		err := database.Write(ctx, app, actor, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `UPDATE work_record_squawks SET outcome=$1 WHERE deleted IS NULL
				RETURNING changed=added AND changed_by IS NULL,
					changed>added AND changed_by IS NOT DISTINCT FROM $2::uuid`, tc.outcome, actor).Scan(&unchanged, &edited)
		})
		if err != nil || unchanged == tc.edited || edited != tc.edited {
			t.Fatalf("attempt attribution for %q: unchanged=%t edited=%t: %v", tc.outcome, unchanged, edited, err)
		}
	}
}
