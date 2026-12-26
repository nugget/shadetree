package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
)

// GuestAuthorized checks the installation's consent to anonymous fleet reads.
// The server must also opt in at startup. Check again on every guest request
// so revoking consent takes effect without restarting the server.
func GuestAuthorized(ctx context.Context, db *pgxpool.Pool) (bool, error) {
	var authorized bool
	err := db.QueryRow(ctx, "SELECT EXISTS (SELECT FROM public.guest_access WHERE authorized)").Scan(&authorized)
	if err != nil {
		return false, fmt.Errorf("check guest access: %w", database.Redact(err))
	}
	return authorized, nil
}

// SetGuestAccess changes the installation's consent in an owner transaction.
// Only the operator CLI may call it. Repeating a decision is harmless.
func SetGuestAccess(ctx context.Context, db *pgxpool.Pool, enable bool) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if err := database.SetLocalOwner(ctx, tx); err != nil {
			return err
		}
		query := "DELETE FROM public.guest_access"
		if enable {
			query = "INSERT INTO public.guest_access VALUES (true) ON CONFLICT DO NOTHING"
		}
		if _, err := tx.Exec(ctx, query); err != nil {
			return fmt.Errorf("change guest access: %w", database.Redact(err))
		}
		return nil
	})
}
