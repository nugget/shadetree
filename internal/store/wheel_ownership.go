package store

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/wheel"
)

// Set writes already hold the wheel history lock. Hold the vehicle too so
// reactivation cannot race a sale, a reassignment or a withdrawal.
func releaseSet(ctx context.Context, tx pgx.Tx, id pgtype.UUID, old wheel.Set) error {
	if old.VehicleID == nil || old.DisposedOn != nil {
		return nil
	}
	return rejectWheelConflict(ctx, tx, `WITH owner AS (
	    SELECT retired_on FROM public.vehicles WHERE id=$1 AND deleted IS NULL FOR SHARE
	)
	SELECT EXISTS(SELECT FROM owner CROSS JOIN public.workshop_calendar
	    WHERE (retired_on IS NULL OR retired_on>evaluated_on)
	      AND NOT EXISTS(SELECT FROM public.wheel_sets
	          WHERE vehicle_id=$1 AND id<>$2 AND deleted IS NULL AND disposed_on IS NULL))`,
		"assign another wheel set before removing the last set from an active vehicle", old.VehicleID, id)
}

func checkOwnership(ctx context.Context, tx pgx.Tx, id pgtype.UUID, old, next wheel.Set) error {
	if err := checkActualDays(ctx, tx, actualDay{"acquired_on", next.AcquiredOn}, actualDay{"disposed_on", next.DisposedOn}); err != nil {
		return err
	}
	moved := !sameID(old.VehicleID, next.VehicleID)
	if moved || next.DisposedOn != nil {
		if err := releaseSet(ctx, tx, id, old); err != nil {
			return err
		}
	}
	if moved && next.VehicleID != nil {
		if err := lockVehicle(ctx, tx, *next.VehicleID); err != nil {
			return err
		}
	}
	if next.DisposedOn == nil {
		return nil
	}
	// A tire can go with the rim. Its open mounting keeps the pairing
	// and prevents reuse until the record is corrected.
	return rejectWheelConflict(ctx, tx, `SELECT EXISTS(
	    SELECT FROM public.wheels w JOIN public.wheel_installations i ON i.wheel_id=w.id
	    LEFT JOIN public.wheel_changes c ON c.id=i.removed_change_id
	    WHERE w.wheel_set_id=$1 AND i.deleted IS NULL AND (c.performed_on IS NULL OR c.performed_on>$2)
	    UNION ALL
	    SELECT FROM public.wheels w JOIN public.tire_mountings m ON m.wheel_id=w.id
	    WHERE w.wheel_set_id=$1 AND m.deleted IS NULL AND (m.mounted_on>$2 OR m.dismounted_on>$2))`,
		"remove the wheels and check mounting dates before disposing of the set", id, next.DisposedOn)
}
