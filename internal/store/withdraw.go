package store

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/fuel"
	"github.com/nugget/shadetree/internal/validation"
)

// WithdrawFill hides a purchase at the version from [FuelFill]. An empty
// readingVersion keeps any linked reading and returns its ID. Otherwise
// supply the version from [OdometerReading] to withdraw both together.
// Another active use of the reading rolls back both changes.
func WithdrawFill(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version, readingVersion string) (pgtype.UUID, error) {
	var retained pgtype.UUID
	err := editHistory(ctx, db, actor, id, version, fill, func(tx pgx.Tx, old fuel.Fill) error {
		meter := old.OdometerReadingID
		if readingVersion != "" {
			if meter == nil {
				return validation.Error("this fill has no odometer_reading_id to withdraw")
			}
			_, current, err := reading(ctx, tx, *meter, true)
			if err != nil {
				return err
			}
			if current != readingVersion {
				return ErrStaleRecord
			}
		}
		// The reference check must see this purchase as withdrawn.
		if err := hideRecord(ctx, tx, id, "UPDATE public.fuel_fills SET deleted=now() WHERE id=$1"); err != nil {
			return err
		}
		if readingVersion != "" {
			return hideRecord(ctx, tx, *meter, hideReading)
		}
		if meter != nil {
			retained = *meter
		}
		return nil
	})
	if err != nil {
		return pgtype.UUID{}, err
	}
	return retained, nil
}

const hideReading = `UPDATE public.odometer_readings SET deleted=now()
	WHERE id=$1 AND NOT EXISTS (SELECT FROM public.active_reading_references WHERE reading_id=$1)`

// WithdrawReading hides an observation at the version from [OdometerReading].
// Active records using its value must be corrected or withdrawn first.
func WithdrawReading(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string) error {
	return withdraw(ctx, db, actor, id, version, reading, hideReading)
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
// An active reference can prevent withdrawal even after the version matches.
func withdraw[T any](ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string,
	read func(context.Context, rowReader, pgtype.UUID, bool) (T, string, error), query string) error {
	return editHistory(ctx, db, actor, id, version, read, func(tx pgx.Tx, _ T) error {
		return hideRecord(ctx, tx, id, query)
	})
}

func hideRecord(ctx context.Context, tx pgx.Tx, id pgtype.UUID, query string) error {
	tag, err := tx.Exec(ctx, query, id)
	if err != nil {
		return recordError(err)
	}
	if tag.RowsAffected() == 0 {
		return validation.Error("another active record still references this entry")
	}
	return nil
}
