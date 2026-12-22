package store

import (
	"log/slog"
	"testing"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
)

func TestAddUser(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	// Reuse the same connection to check privileges after commit and rollback.
	db := dbtest.OpenPool(t, dbtest.WithSetting(t, a.AppURL, "pool_max_conns", "1"))
	if err := database.Migrate(ctx, db, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	owner := dbtest.OpenPool(t, a.OwnerURL)
	const name = "Équipe d'essai"
	user, err := AddUser(ctx, db, name, false)
	if err != nil || !user.ID.Valid || user.IsAdmin {
		t.Fatalf("expected an ordinary first account: %v", err)
	}
	if err := database.CheckLogin(ctx, db); err != nil {
		t.Fatal(err)
	}
	for _, disabled := range []bool{false, true} {
		if disabled {
			if _, err := owner.Exec(ctx, "UPDATE users SET disabled=now() WHERE id=$1", user.ID); err != nil {
				t.Fatal(err)
			}
		}
		got, err := AddUser(ctx, db, name, true)
		if err == nil || err.Error() != "username already exists" || got != (Actor{}) {
			t.Fatal("expected a duplicate error without account details")
		}
		if err := database.CheckLogin(ctx, db); err != nil {
			t.Fatal(err)
		}
		var unchanged bool
		err = owner.QueryRow(ctx, `SELECT username=$2 AND NOT is_admin AND (disabled IS NOT NULL)=$3
			AND NOT EXISTS (SELECT FROM api_tokens) FROM users WHERE id=$1`, user.ID, name, disabled).Scan(&unchanged)
		if err != nil || !unchanged {
			t.Fatalf("unexpected account state or credential: %v", err)
		}
	}
}

func TestInvalidUsername(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"", " ", " leading", "trailing\u00a0", "in\nside", "a\x00b", "\xff"} {
		if got, err := AddUser(t.Context(), nil, name, true); err == nil || got != (Actor{}) {
			t.Fatal("expected invalid username to fail before database access")
		}
	}
}
