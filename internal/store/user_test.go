package store

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/vehicle"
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
	user, err := AddUser(ctx, db, name, Member)
	if err != nil || !user.ID.Valid || user.Role != Member {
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
		got, err := AddUser(ctx, db, name, Admin)
		if err == nil || err.Error() != "username already exists" || got != (Actor{}) {
			t.Fatal("expected a duplicate error without account details")
		}
		if err := database.CheckLogin(ctx, db); err != nil {
			t.Fatal(err)
		}
		var unchanged bool
		err = owner.QueryRow(ctx, `SELECT username=$2 AND role='member' AND (disabled IS NOT NULL)=$3
			AND NOT EXISTS (SELECT FROM api_tokens) FROM users WHERE id=$1`, user.ID, name, disabled).Scan(&unchanged)
		if err != nil || !unchanged {
			t.Fatalf("unexpected account state or credential: %v", err)
		}
	}
}

func TestConcurrentAdminRenameAndCreate(t *testing.T) {
	t.Parallel()
	a := dbtest.NewArchive(t)
	db := dbtest.OpenPool(t, a.AppURL)
	owner := dbtest.OpenPool(t, a.OwnerURL)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := database.Migrate(ctx, db, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	admin, err := AddUser(ctx, db, "editor", Admin)
	if err != nil {
		t.Fatal(err)
	}
	user, version, err := User(ctx, db, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	user.Username = "renamed"
	profile := account.Profile{Username: "apprentice", Role: "member"}
	key := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}

	// Pause the rename at link cancellation, after it locks the admin
	// but before updating the unique username. Queue creation behind it.
	var wg sync.WaitGroup
	var renameErr, createErr error
	var created pgtype.UUID
	err = pgx.BeginFunc(ctx, owner, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "LOCK TABLE public.provisioning_tokens IN SHARE MODE"); err != nil {
			return err
		}
		wg.Go(func() { renameErr = ReplaceUser(ctx, db, admin.ID, admin.ID, version, user.Profile) })
		if err := waitForBlockedWrites(ctx, db, 1); err != nil {
			return err
		}
		wg.Go(func() { created, createErr = CreateUser(ctx, db, admin.ID, key, profile) })
		return waitForBlockedWrites(ctx, db, 2)
	})
	wg.Wait()
	if err != nil || renameErr != nil || createErr != nil {
		t.Fatalf("link lock: %v, rename: %v, create: %v", err, renameErr, createErr)
	}
	replay, err := CreateUser(ctx, db, admin.ID, key, profile)
	if err != nil || !created.Valid || replay != created {
		t.Fatalf("lost creation receipt after rename: %v", err)
	}
	// A retry must pass the same locked role check as a new creation.
	if _, err := SetRole(ctx, db, user.Username, Member); err != nil {
		t.Fatal(err)
	}
	if id, err := CreateUser(ctx, db, admin.ID, key, profile); !errors.Is(err, ErrUnauthorized) || id.Valid {
		t.Fatalf("demoted administrator could replay a receipt: %v", err)
	}
}

func TestPreferenceLockAllowsVehicleCreation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	db := dbtest.OpenPool(t, dbtest.WithSetting(t, a.AppURL, "lock_timeout", "1s"))
	if err := database.Migrate(ctx, db, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	actor, err := AddUser(ctx, db, "editor", Member)
	if err != nil {
		t.Fatal(err)
	}
	// Keep the preference edit open while a second transaction references
	// the same account for both the retry receipt and vehicle attribution.
	err = database.Write(ctx, db, actor.ID, func(tx pgx.Tx) error {
		if _, _, err := preferences(ctx, tx, actor.ID, true); err != nil {
			return err
		}
		key := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
		_, err := CreateVehicle(ctx, db, actor.ID, key, vehicle.NewVehicle{Vehicle: vehicle.Vehicle{DisplayName: "Van"}})
		return err
	})
	if err != nil {
		t.Fatalf("create vehicle during preference edit: %v", err)
	}
}

func TestInvalidUsername(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"", " ", " leading", "trailing\u00a0", "in\nside", "a\x00b", "\xff"} {
		if got, err := AddUser(t.Context(), nil, name, Admin); err == nil || got != (Actor{}) {
			t.Fatal("expected invalid username to fail before database access")
		}
	}
}

func TestRoleAccess(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		role               Role
		read, write, admin bool
	}{
		{Viewer, true, false, false}, {Member, true, true, false}, {Admin, true, true, true},
		{"", false, false, false}, {"unknown", false, false, false},
	} {
		if tc.role.Allows(Viewer) != tc.read || tc.role.Allows(Member) != tc.write || tc.role.Allows(Admin) != tc.admin ||
			tc.role.Allows("") || tc.role.Allows("unknown") {
			t.Errorf("unexpected permissions for %q", tc.role)
		}
	}
	for _, role := range []Role{"", "unknown"} {
		if _, err := AddUser(t.Context(), nil, "operator", role); err == nil {
			t.Fatal("accepted unknown role")
		}
	}
}
