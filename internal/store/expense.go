package store

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/validation"
	"github.com/nugget/shadetree/internal/vehicle"
)

// ExpenseEntry identifies a standalone cost in vehicle history.
type ExpenseEntry struct {
	ID pgtype.UUID `json:"id"`
	vehicle.Expense
}

const visibleExpense = ` FROM public.expenses x JOIN public.vehicles v ON v.id=x.vehicle_id
    WHERE x.deleted IS NULL AND v.deleted IS NULL`

// ExpenseHistory lists up to [HistoryPageSize] entries from a nonnegative
// offset, newest transaction day first and descending ID within a day.
// A nil next offset marks the last page.
func ExpenseHistory(ctx context.Context, db *pgxpool.Pool, vehicleID pgtype.UUID, offset int) ([]ExpenseEntry, *int, error) {
	const query = "SELECT x.id," + expenseColumns + visibleExpense + ` AND x.vehicle_id=$1
        ORDER BY x.incurred_on DESC,x.id DESC LIMIT $2 OFFSET $3`
	return historyPage(ctx, db, vehicleID, offset, query, func(row pgx.CollectableRow) (ExpenseEntry, error) {
		var entry ExpenseEntry
		err := row.Scan(append([]any{&entry.ID}, expenseDest(&entry.Expense)...)...)
		return entry, err
	})
}

// Expense returns the editable expense and its version for correction or withdrawal.
func Expense(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (vehicle.Expense, string, error) {
	return expense(ctx, db, id, false)
}

func expense(ctx context.Context, db rowReader, id pgtype.UUID, lock bool) (vehicle.Expense, string, error) {
	const visible = visibleExpense + " AND x.id=$1"
	query := "SELECT " + expenseColumns + visible
	if lock {
		query += " FOR NO KEY UPDATE OF x FOR SHARE OF v"
	}
	var e vehicle.Expense
	if err := db.QueryRow(ctx, query, numericText(), id).Scan(expenseDest(&e)...); err != nil {
		return vehicle.Expense{}, "", historyReadError(ctx, db, id, lock, visible, err)
	}
	version, err := recordVersion(id, e)
	return e, version, err
}

// CreateExpense records a standalone cost. An exact retry by the same
// account returns the original ID even after a correction or withdrawal.
// The saved expense must fit in [MaxRecordBytes] for later replacement.
func CreateExpense(ctx context.Context, db *pgxpool.Pool, actor, key pgtype.UUID, e vehicle.Expense) (pgtype.UUID, error) {
	if err := e.Validate(); err != nil {
		return pgtype.UUID{}, err
	}
	return database.CreateRecord(ctx, db, actor, key, "POST /api/v1/expenses", e, func(tx pgx.Tx, id pgtype.UUID) error {
		if err := lockVehicle(ctx, tx, e.VehicleID); err != nil {
			return err
		}
		return saveExpense(ctx, tx, id, vehicle.Expense{}, e, expenseInsert)
	})
}

func saveExpense(ctx context.Context, tx pgx.Tx, id pgtype.UUID, old, e vehicle.Expense, query string) error {
	if err := checkActualDays(ctx, tx, actualDay{"incurred_on", &e.IncurredOn}); err != nil {
		return err
	}
	if err := checkEventLink(ctx, tx, e.VehicleID, old.EventID, e.EventID); err != nil {
		return err
	}
	// Cost is the only expense field whose scale changes in storage.
	args := append([]any{numericText()}, expenseArgs(id, e)...)
	if err := tx.QueryRow(ctx, query+" RETURNING cost", args...).Scan(&e.Cost); err != nil {
		return recordError(err)
	}
	return checkReplacementSize(e, MaxRecordBytes, "the complete expense must fit in 64 KiB")
}

// ReplaceExpense corrects the expense on its original vehicle at the
// version from [Expense]. Omitted optional fields clear.
func ReplaceExpense(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, e vehicle.Expense) error {
	if err := e.Validate(); err != nil {
		return err
	}
	return editHistory(ctx, db, actor, id, version, expense, func(tx pgx.Tx, old vehicle.Expense) error {
		if old.VehicleID != e.VehicleID {
			return validation.Error("use PATCH to change vehicle_id")
		}
		return saveExpense(ctx, tx, id, old, e, expenseUpdate)
	})
}

// ReassignExpense moves an expense and its evidence at the
// version from [Expense]. Unlink its event first.
func ReassignExpense(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, move vehicle.Reassignment) error {
	return editHistory(ctx, db, actor, id, version, expense, func(tx pgx.Tx, old vehicle.Expense) error {
		if old.EventID != nil {
			return validation.Error("unlink the event before changing vehicles")
		}
		return moveLinkedRecord(ctx, tx, id, old.VehicleID, move.VehicleID, "UPDATE public.expenses SET vehicle_id=$1 WHERE id=$2")
	})
}

// WithdrawExpense hides an expense and its attachments at the
// version from [Expense]. Original files remain available.
func WithdrawExpense(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string) error {
	return withdraw(ctx, db, actor, id, version, expense, "UPDATE public.expenses SET deleted=now() WHERE id=$1")
}
