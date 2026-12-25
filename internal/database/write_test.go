package database_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
)

func TestWriteBoundary(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	// Reuse the same physical connection to catch session-level actor leaks.
	db := dbtest.OpenPool(t, dbtest.WithSetting(t, dbtest.NewDatabase(t), "pool_max_conns", "1"))
	if err := database.Migrate(ctx, db, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	var actor, key pgtype.UUID
	if err := db.QueryRow(ctx, "INSERT INTO users(username) VALUES ('test') RETURNING id,uuidv7()").Scan(&actor, &key); err != nil {
		t.Fatal(err)
	}
	check := func(want int) {
		t.Helper()
		var cars, receipts int
		var clear bool
		err := db.QueryRow(ctx, `SELECT (SELECT count(*) FROM vehicles), (SELECT count(*) FROM api_writes),
			nullif(current_setting('shadetree.user_id',true),'') IS NULL`).Scan(&cars, &receipts, &clear)
		if err != nil || cars != want || receipts != want || !clear {
			t.Fatalf("unexpected archive or actor state: %v", err)
		}
	}
	var calls int
	fail := errors.New("related write failed")
	create := func(ctx context.Context, op string) (pgtype.UUID, error) {
		return database.CreateRecord(ctx, db, actor, key, op, "example", func(tx pgx.Tx, id pgtype.UUID) error {
			calls++
			if _, err := tx.Exec(ctx, "INSERT INTO vehicles(id,display_name) VALUES ($1,'Example')", id); err != nil {
				return err
			}
			if calls == 1 {
				return fail
			}
			return nil
		})
	}
	if id, err := create(ctx, "first"); !errors.Is(err, fail) || id.Valid {
		t.Fatalf("expected rollback: %v", err)
	}
	check(0)
	id, err := create(ctx, "first")
	if err != nil || !id.Valid {
		t.Fatalf("expected successful retry: %v", err)
	}
	check(1)
	if replay, err := create(ctx, "first"); err != nil || replay != id {
		t.Fatalf("retry lost identity: %v", err)
	}
	if _, err := create(ctx, "different"); !errors.Is(err, database.ErrKeyConflict) {
		t.Fatalf("operation changed: %v", err)
	}
	if calls != 2 {
		t.Fatal("repeat request reached callback")
	}
	check(1)
}

func TestWriteFailureStage(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := dbtest.NewPool(t)
	var actor, key pgtype.UUID
	if err := db.QueryRow(ctx, "INSERT INTO users(username) VALUES ('editor') RETURNING id, uuidv7()").Scan(&actor, &key); err != nil {
		t.Fatal(err)
	}
	// A deferred constraint distinguishes an insert error from a commit error.
	if _, err := db.Exec(ctx, `CREATE TABLE deferred_check (
		actor uuid REFERENCES users(id) DEFERRABLE INITIALLY DEFERRED)`); err != nil {
		t.Fatal(err)
	}
	insert := func(tx pgx.Tx, id pgtype.UUID) error {
		_, err := tx.Exec(ctx, "INSERT INTO deferred_check VALUES ($1)", id)
		return err
	}
	create := func() database.Failure {
		_, err := database.CreateRecord(ctx, db, actor, key, "test", "example", insert)
		return database.Diagnose(err)
	}
	if f := create(); f.Stage != "commit" || f.SQLState != "23503" {
		t.Fatalf("expected deferred constraint at commit, got %+v", f)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE api_writes RENAME TO missing_receipts"); err != nil {
		t.Fatal(err)
	}
	if f := create(); f.Stage != "claim" || f.SQLState != "42P01" {
		t.Fatalf("expected missing receipt table at claim, got %+v", f)
	}
}
