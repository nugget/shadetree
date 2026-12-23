package database_test

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/store"
)

func TestVehicleAppearanceUpgrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	app := dbtest.OpenPool(t, a.AppURL)
	owner := dbtest.OpenPool(t, a.OwnerURL)
	versions, err := database.LoadMigrations(database.EmbeddedMigrations)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.RunMigrations(ctx, app, versions[:15], discardLogger()); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `WITH cars AS (
		INSERT INTO vehicles(display_name) VALUES ('Van'), ('Trailer') RETURNING id,display_name
	), file AS (
		INSERT INTO media(content,content_type) VALUES ('synthetic','text/plain') RETURNING id
	)
	INSERT INTO media_attachments(vehicle_id,media_id)
	SELECT cars.id,file.id FROM cars,file WHERE display_name='Van'`); err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(ctx, app, discardLogger()); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckAccess(ctx, app); err != nil {
		t.Fatal(err)
	}
	var ok bool
	err = app.QueryRow(ctx, `SELECT count(*)=2 AND count(a.id)=1
		AND bool_and(v.display_color IS NULL AND v.thumbnail_attachment_id IS NULL)
		AND bool_and(v.display_name='Van' AND m.content='synthetic') FILTER (WHERE a.id IS NOT NULL)
		FROM vehicles v LEFT JOIN media_attachments a ON a.vehicle_id=v.id
		LEFT JOIN media m ON m.id=a.media_id`).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("upgrade changed existing vehicles or attachments: %v", err)
	}
	// Bypass Go validation to exercise the composite key independently.
	_, err = owner.Exec(ctx, `UPDATE vehicles SET thumbnail_attachment_id=(SELECT id FROM media_attachments)
		WHERE display_name='Trailer'`)
	var pe *pgconn.PgError
	if !errors.As(err, &pe) || pe.Code != "23503" || pe.ConstraintName != "vehicles_thumbnail_attachment_fkey" {
		t.Fatalf("expected cross-vehicle thumbnail rejection, got %v", err)
	}
}
