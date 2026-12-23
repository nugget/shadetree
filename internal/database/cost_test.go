package database_test

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/store"
)

func TestExpenseUpgrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	app := dbtest.OpenPool(t, a.AppURL)
	owner := dbtest.OpenPool(t, a.OwnerURL)
	versions, err := database.LoadMigrations(database.EmbeddedMigrations)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.RunMigrations(ctx, app, versions[:14], discardLogger()); err != nil {
		t.Fatal(err)
	}
	// A partial allocation in a pre-API archive must never inflate or
	// reduce the total. The owner can also have recorded an unknown cost.
	if _, err := owner.Exec(ctx, `WITH car AS (INSERT INTO vehicles(display_name) VALUES('Example') RETURNING id),
        expense AS (INSERT INTO expenses(vehicle_id,incurred_on,description,cost)
            SELECT id,current_date,'Warranty',125 FROM car),
        visits AS (INSERT INTO work_records(vehicle_id,summary,provider_kind,cost,work_kind)
            SELECT id,'Service','external',total,'mixed' FROM car CROSS JOIN (VALUES (100),(NULL)) t(total)
            RETURNING id)
        INSERT INTO work_record_splits(work_record_id,amount,work_kind)
        SELECT id,20,'repair' FROM visits`); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"SELECT cost FROM expenses", "SELECT cost FROM work_costs", "SELECT amount FROM work_record_splits"} {
		if _, err := app.Exec(ctx, q); err == nil {
			t.Fatalf("unexpected access before upgrade: %s", q)
		}
	}
	if err := database.Migrate(ctx, app, discardLogger()); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckAccess(ctx, app); err != nil {
		t.Fatal(err)
	}
	var ok bool
	if err := app.QueryRow(ctx, `SELECT count(*)=2 AND count(c.cost)=1 AND sum(c.cost)=100
        AND bool_and(c.split_status='unbalanced' AND c.work_kind='mixed' AND e.cost=125)
        FROM work_costs c JOIN expenses e ON e.vehicle_id=c.vehicle_id`).Scan(&ok); err != nil || !ok {
		t.Fatalf("lost original costs on upgrade: %v", err)
	}
	for _, q := range []string{
		"UPDATE expenses SET added_by=NULL WHERE false",
		"UPDATE work_record_splits SET amount=0 WHERE false",
		"UPDATE work_record_splits SET work_record_id=NULL WHERE false",
		"UPDATE media_attachments SET expense_id=NULL WHERE false",
		"DELETE FROM expenses WHERE false",
		"DELETE FROM work_record_splits WHERE false",
	} {
		_, err := app.Exec(ctx, q)
		var pe *pgconn.PgError
		if !errors.As(err, &pe) || pe.Code != "42501" {
			t.Errorf("expected insufficient privileges for %s, got %v", q, err)
		}
	}
}
