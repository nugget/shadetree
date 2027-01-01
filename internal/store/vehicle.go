package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/media"
	"github.com/nugget/shadetree/internal/validation"
	"github.com/nugget/shadetree/internal/vehicle"
	"github.com/nugget/shadetree/internal/wheel"
)

// Use one spelling for storage, retry receipts and ETags. Leave the
// caller's string untouched, even when the profile shares its pointer.
func canonicalDisplayColor(color *string) *string {
	if color == nil {
		return nil
	}
	lower := strings.ToLower(*color)
	return &lower
}

const defaultWheelSetName = "Road wheels"

// CreateVehicle saves a profile and its first wheel set together.
// Retries use [database.CreateRecord] and return the original
// ID even after subsequent edits. A new vehicle has no readings or attachments.
// The case of display color digits does not affect retries.
func CreateVehicle(ctx context.Context, db *pgxpool.Pool, actor, key pgtype.UUID, v vehicle.NewVehicle) (pgtype.UUID, error) {
	if err := v.Validate(); err != nil {
		return pgtype.UUID{}, err
	}
	v.DisplayColor = canonicalDisplayColor(v.DisplayColor)
	return database.CreateRecord(ctx, db, actor, key, "POST /api/v1/vehicles", v, func(tx pgx.Tx, id pgtype.UUID) error {
		// Keep the default out of the original request's retry receipt.
		initial := wheel.InitialSet{Name: defaultWheelSetName}
		if v.InitialWheelSet != nil {
			initial = *v.InitialWheelSet
		}
		if err := checkActualDays(ctx, tx, actualDay{"first_in_service_on", v.FirstInServiceOn},
			actualDay{"acquired_on", v.AcquiredOn}, actualDay{"initial_wheel_set.acquired_on", initial.AcquiredOn}); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, profileInsert, profileArgs(id, v.Vehicle)...); err != nil {
			return recordError(err)
		}
		return createInitialSet(ctx, tx, id, initial)
	})
}

func createInitialSet(ctx context.Context, tx pgx.Tx, id pgtype.UUID, initial wheel.InitialSet) error {
	set := initial.Set()
	set.VehicleID = &id
	var setID pgtype.UUID
	if err := tx.QueryRow(ctx, wheelSetInsert+" RETURNING id", wheelSetArgs(pgtype.UUID{}, set)...).Scan(&setID); err != nil {
		return recordError(err)
	}
	for i, position := range initial.Positions {
		rim := wheel.Wheel{WheelSetID: &setID, Name: fmt.Sprintf("Wheel %d", i+1), PreferredPosition: &position}
		if _, err := tx.Exec(ctx, rimInsert, rimArgs(pgtype.UUID{}, rim)...); err != nil {
			return recordError(err)
		}
	}
	return nil
}

// VehicleProfile returns the full writable profile and an opaque version for
// [ReplaceVehicle]. Withdrawing the thumbnail link or original hides the
// selection and changes the version. Retired vehicles remain accessible.
// Withdrawn vehicles return [ErrRecordNotFound].
func VehicleProfile(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (vehicle.Vehicle, string, error) {
	return profile(ctx, db, id, false)
}

func profile(ctx context.Context, db rowReader, id pgtype.UUID, lock bool) (vehicle.Vehicle, string, error) {
	if lock {
		// If we wait for a concurrent edit, the new attachment may not
		// exist in the locking statement's snapshot. Join after the wait.
		var found int
		err := db.QueryRow(ctx, "SELECT 1 FROM public.vehicles WHERE id=$1 AND deleted IS NULL FOR UPDATE", id).Scan(&found)
		if err != nil {
			return vehicle.Vehicle{}, "", recordError(err)
		}
	}
	const query = "SELECT " + profileColumns + visibleVehicles + " AND v.id=$1"
	var v vehicle.Vehicle
	err := db.QueryRow(ctx, query, numericText(), id).Scan(profileDest(&v)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return vehicle.Vehicle{}, "", ErrRecordNotFound
	}
	if err != nil {
		return vehicle.Vehicle{}, "", fmt.Errorf("read vehicle: %w", database.Redact(err))
	}
	version, err := recordVersion(id, v)
	return v, version, err
}

// ReplaceVehicle replaces all writable fields for an authenticated
// user. Pass the version returned by [VehicleProfile]. A mismatch
// returns [ErrStaleRecord] without overwriting the current record.
// A new thumbnail must pass [media.ValidateThumbnail] and be attached
// directly to this vehicle. Clearing the selection keeps the attachment.
func ReplaceVehicle(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, v vehicle.Vehicle) error {
	if err := v.Validate(); err != nil {
		return err
	}
	return database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		thumbnail, err := lockThumbnail(ctx, tx, id, v.ThumbnailAttachmentID)
		if err != nil {
			return err
		}
		old, current, err := profile(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if current != version {
			return ErrStaleRecord
		}
		if err := checkActualDays(ctx, tx, actualDay{"first_in_service_on", v.FirstInServiceOn}, actualDay{"acquired_on", v.AcquiredOn}); err != nil {
			return err
		}
		if v.ThumbnailAttachmentID != nil && !sameID(old.ThumbnailAttachmentID, v.ThumbnailAttachmentID) {
			if err := checkThumbnail(ctx, tx, thumbnail); err != nil {
				return err
			}
		}
		if err := checkReadingLink(ctx, tx, id, old.OdometerInID, v.OdometerInID, "odometer_in_id"); err != nil {
			return err
		}
		if err := checkReadingLink(ctx, tx, id, old.OdometerOutID, v.OdometerOutID, "odometer_out_id"); err != nil {
			return err
		}
		if err := saveProfile(ctx, tx, id, v); err != nil {
			return err
		}
		if old.RetiredOn != nil && (v.RetiredOn == nil || v.RetiredOn.Time.After(old.RetiredOn.Time)) {
			return ensureActiveWheelSet(ctx, tx, id)
		}
		return nil
	})
}

// A retired vehicle may have lost its last set. The profile lock serializes
// reactivation with disposal, reassignment and withdrawal of that set.
func ensureActiveWheelSet(ctx context.Context, tx pgx.Tx, id pgtype.UUID) error {
	_, err := tx.Exec(ctx, `INSERT INTO public.wheel_sets (vehicle_id, name)
		SELECT v.id, $2 FROM public.vehicles v CROSS JOIN public.workshop_calendar c
		WHERE v.id=$1 AND (v.retired_on IS NULL OR v.retired_on>c.evaluated_on)
		AND NOT EXISTS (SELECT FROM public.wheel_sets s
			WHERE s.vehicle_id=v.id AND s.deleted IS NULL AND s.disposed_on IS NULL)`, id, defaultWheelSetName)
	return recordError(err)
}

// Caption edits lock the attachment before the vehicle. Use the same order
// and hold both link and original against withdrawal through commit. Defer
// reporting a missing link until we have checked the profile version.
func lockThumbnail(ctx context.Context, tx pgx.Tx, vehicleID pgtype.UUID, attachmentID *pgtype.UUID) (pgtype.UUID, error) {
	var id pgtype.UUID
	if attachmentID == nil {
		return id, nil
	}
	err := tx.QueryRow(ctx, `SELECT m.id FROM public.media_attachments a
		JOIN public.media m ON m.id=a.media_id
		WHERE a.id=$1 AND a.vehicle_id=$2 AND a.deleted IS NULL AND m.deleted IS NULL
		FOR SHARE OF a,m`, attachmentID, vehicleID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return id, nil
	}
	return id, database.Redact(err)
}

// Original bytes are immutable. Only fetch and decode a new selection.
func checkThumbnail(ctx context.Context, tx pgx.Tx, id pgtype.UUID) error {
	if !id.Valid {
		return validation.Error("thumbnail_attachment_id must identify an active attachment directly on this vehicle")
	}
	var data []byte
	err := tx.QueryRow(ctx, "SELECT content FROM public.media WHERE id=$1 AND byte_size<=$2", id, media.MaxThumbnailBytes).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return validation.Error("thumbnail must be at most 2 MiB")
	}
	if err != nil {
		return database.Redact(err)
	}
	return media.ValidateThumbnail(data)
}

func saveProfile(ctx context.Context, tx pgx.Tx, id pgtype.UUID, v vehicle.Vehicle) error {
	v.DisplayColor = canonicalDisplayColor(v.DisplayColor)
	tag, err := tx.Exec(ctx, profileUpdate, profileArgs(id, v)...)
	if err != nil {
		return recordError(err)
	}
	if tag.RowsAffected() != 1 {
		return ErrRecordNotFound
	}
	return nil
}
