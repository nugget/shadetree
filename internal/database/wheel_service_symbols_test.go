package database_test

import (
	"bytes"
	"testing"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
)

func TestWheelServiceSymbolsUpgrade(t *testing.T) {
	versions, err := database.LoadMigrations(database.EmbeddedMigrations)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, edit string
	}{
		{"chosen symbols", `UPDATE services SET indicator='brakes' WHERE name='Wheel Change';
			UPDATE services SET indicator_png=decode('abcd','hex') WHERE name='Tire Rotation'`},
		{"cleared symbol and retirement", `UPDATE services SET indicator='tires' WHERE name='Wheel Change';
			UPDATE services SET indicator=NULL WHERE name='Wheel Change';
			UPDATE services SET deleted=now() WHERE name='Tire Rotation'`},
		{"workshop edits", `INSERT INTO users(username) VALUES ('editor');
			SELECT set_config('shadetree.user_id', id::text, true) FROM users WHERE username='editor';
			UPDATE services SET name='Track swap' WHERE name='Wheel Change';
			UPDATE services SET description='Front to rear' WHERE name='Tire Rotation'`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			a := dbtest.NewArchive(t)
			app := dbtest.OpenPool(t, a.AppURL)
			owner := dbtest.OpenPool(t, a.OwnerURL)
			if err := database.RunMigrations(ctx, app, versions[:34], discardLogger()); err != nil {
				t.Fatal(err)
			}
			var original string
			if err := app.QueryRow(ctx, "SELECT id::text FROM services WHERE name='Tire Mounting'").Scan(&original); err != nil {
				t.Fatal(err)
			}
			// A later owner import can match the name, description and null
			// attribution of the starter exactly.
			if _, err := owner.Exec(ctx, `INSERT INTO services(name, description)
				SELECT name, description FROM services WHERE name='Tire Mounting'`); err != nil {
				t.Fatal(err)
			}
			if _, err := owner.Exec(ctx, tc.edit); err != nil {
				t.Fatal(err)
			}
			otherServices := func() []byte {
				t.Helper()
				var data []byte
				if err := app.QueryRow(ctx, "SELECT jsonb_agg(s ORDER BY id) FROM services s WHERE id<>$1", original).Scan(&data); err != nil {
					t.Fatal(err)
				}
				return data
			}
			before := otherServices()
			if err := database.Migrate(ctx, app, discardLogger()); err != nil {
				t.Fatal(err)
			}
			var ok bool
			err := app.QueryRow(ctx, `SELECT indicator='tires' AND indicator_png IS NULL
				AND added_by IS NULL AND changed_by IS NULL FROM services WHERE id=$1`, original).Scan(&ok)
			if err != nil || !ok {
				t.Fatalf("missing symbol on the original service: %v", err)
			}
			if !bytes.Equal(before, otherServices()) {
				t.Fatal("upgrade modified a workshop edit or a later copy")
			}
		})
	}
}
