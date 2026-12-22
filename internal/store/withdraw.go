package store

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/validation"
)

// WithdrawFill hides a purchase at the version from [FuelFill]. Its reading
// remains visible and can be linked to a new fill on the same vehicle.
func WithdrawFill(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string) error {
	return withdraw(ctx, db, actor, id, version, fill,
		"UPDATE public.fuel_fills SET deleted=now() WHERE id=$1")
}

// WithdrawReading hides an observation at the version from [OdometerReading].
// Active records using its value must be corrected or withdrawn first.
func WithdrawReading(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string) error {
	return withdraw(ctx, db, actor, id, version, reading, `UPDATE public.odometer_readings SET deleted=now()
		WHERE id=$1 AND NOT EXISTS (SELECT FROM public.active_reading_references WHERE reading_id=$1)`)
}

// WithdrawMedia hides an original at the version from [Media]. Its bytes
// and links are retained. All uses and downloads become unavailable.
func WithdrawMedia(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string) error {
	return withdraw(ctx, db, actor, id, version, original,
		"UPDATE public.media SET deleted=now() WHERE id=$1")
}

// WithdrawAttachment hides one use at the version from [Attachment].
// The original remains downloadable and can be attached again.
func WithdrawAttachment(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string) error {
	return withdraw(ctx, db, actor, id, version, attachment,
		"UPDATE public.media_attachments SET deleted=now() WHERE id=$1")
}

// Use the same visibility, row locks and version checks as replacement.
// Only the additional reading dependency check can exclude the locked row.
func withdraw[T any](ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string,
	read func(context.Context, rowReader, pgtype.UUID, bool) (T, string, error), query string) error {
	return database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		_, current, err := read(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if current != version {
			return ErrStaleRecord
		}
		tag, err := tx.Exec(ctx, query, id)
		if err != nil {
			return recordError(err)
		}
		if tag.RowsAffected() == 0 {
			return validation.Error("another active record still uses this odometer reading")
		}
		return nil
	})
}
