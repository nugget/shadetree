package store

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/validation"
	"github.com/nugget/shadetree/internal/wheel"
)

// ChangeEntry identifies one checkpoint and all positions changed together.
type ChangeEntry struct {
	ID pgtype.UUID `json:"id"`
	wheel.Change
}

// A rotation has both incoming and outgoing rows at a position. Report
// removal only where there was no replacement at this checkpoint.
const changeQuery = `SELECT c.id,` + checkpointColumns + `,
    (SELECT jsonb_agg(jsonb_build_object('position',p.position,'wheel_id',p.wheel_id,
        'tire_mounting_id',p.tire_mounting_id,'remove',p.wheel_id IS NULL) ORDER BY p.position)
    FROM (
        SELECT position,wheel_id,tire_mounting_id FROM public.wheel_installations
        WHERE installed_change_id=c.id AND deleted IS NULL
        UNION ALL
        SELECT o.position,NULL,NULL FROM public.wheel_installations o
        WHERE o.removed_change_id=c.id AND o.deleted IS NULL AND NOT EXISTS (
            SELECT FROM public.wheel_installations i WHERE i.installed_change_id=c.id
            AND i.position=o.position AND i.deleted IS NULL)
    ) p)
    FROM public.wheel_changes c JOIN public.vehicles v ON v.id=c.vehicle_id
    WHERE c.deleted IS NULL AND v.deleted IS NULL`

func scanChange(row pgx.Row) (ChangeEntry, error) {
	var e ChangeEntry
	dest := append([]any{&e.ID}, checkpointDest(&e.Checkpoint)...)
	err := row.Scan(append(dest, &e.Positions)...)
	return e, err
}

const changeOrder = " ORDER BY c.performed_on DESC,c.added DESC,c.id DESC LIMIT $2 OFFSET $3"

// WheelHistory lists up to [HistoryPageSize] changes, latest day first,
// then most recently filed first. A nil next offset ends the history.
func WheelHistory(ctx context.Context, db *pgxpool.Pool, vehicleID pgtype.UUID, offset int) ([]ChangeEntry, *int, error) {
	return historyPage(ctx, db, vehicleID, offset, changeQuery+" AND c.vehicle_id=$1"+changeOrder,
		func(row pgx.CollectableRow) (ChangeEntry, error) { return scanChange(row) })
}

// WheelChange returns a checkpoint and its version. The response covers
// just the affected positions, sorted by name.
func WheelChange(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (wheel.Change, string, error) {
	return change(ctx, db, id, false)
}

func change(ctx context.Context, db rowReader, id pgtype.UUID, lock bool) (wheel.Change, string, error) {
	query := changeQuery + " AND c.id=$1"
	if lock {
		if err := lockWheelHistory(ctx, db); err != nil {
			return wheel.Change{}, "", err
		}
		query += " FOR NO KEY UPDATE OF c FOR SHARE OF v"
	}
	entry, err := scanChange(db.QueryRow(ctx, query, id))
	if err != nil {
		return wheel.Change{}, "", recordError(err)
	}
	version, err := recordVersion(id, entry.Change)
	return entry.Change, version, err
}

// CreateWheelChange appends a checkpoint in chronological order. A failure
// at any position rolls back the entire swap. An exact retry returns the
// original ID even after later changes or withdrawal. A wheel can move
// between vehicles at the same instant. If either time is unknown, the
// transfer can occur on the same local day.
func CreateWheelChange(ctx context.Context, db *pgxpool.Pool, actor, key pgtype.UUID, c wheel.Change) (pgtype.UUID, error) {
	if err := c.Validate(); err != nil {
		return pgtype.UUID{}, err
	}
	return database.CreateRecord(ctx, db, actor, key, "POST /api/v1/wheel-changes", c, func(tx pgx.Tx, id pgtype.UUID) error {
		if err := lockWheelHistory(ctx, tx); err != nil {
			return err
		}
		if err := lockVehicle(ctx, tx, c.VehicleID); err != nil {
			return err
		}
		if err := saveCheckpoint(ctx, tx, id, wheel.Checkpoint{}, c.Checkpoint, checkpointInsert); err != nil {
			return err
		}
		if err := requireLatest(ctx, tx, id); err != nil {
			return err
		}
		return fitPositions(ctx, tx, id, c)
	})
}

func saveCheckpoint(ctx context.Context, tx pgx.Tx, id pgtype.UUID, old, c wheel.Checkpoint, query string) error {
	if err := checkActualDays(ctx, tx, actualDay{"performed_on", &c.PerformedOn}); err != nil {
		return err
	}
	if err := checkReadingLink(ctx, tx, c.VehicleID, old.OdometerReadingID, c.OdometerReadingID, "odometer_reading_id"); err != nil {
		return err
	}
	if !sameID(old.WheelSetID, c.WheelSetID) {
		if err := checkWheelSet(ctx, tx, c.WheelSetID); err != nil {
			return err
		}
	}
	if c.WorkRecordID != nil {
		if err := requireLink(tx.QueryRow(ctx, `SELECT 1 FROM public.work_records w JOIN public.work_record_services s ON s.work_record_id=w.id
            WHERE w.id=$1 AND w.vehicle_id=$2 AND s.service_id=$3 AND w.deleted IS NULL AND s.deleted IS NULL
            FOR SHARE OF w,s`, c.WorkRecordID, c.VehicleID, c.ServiceID),
			"work_record_id and service_id must identify a performed service on this vehicle"); err != nil {
			return err
		}
	}
	c.TimeZone = sourceZone(c.PerformedAt, c.TimeZone)
	if _, err := tx.Exec(ctx, query, checkpointArgs(id, c)...); err != nil {
		return recordError(err)
	}
	// Filing order resolves date-only swaps on the same day. Never
	// infer an intervening rotation when correcting a checkpoint.
	return rejectWheelConflict(ctx, tx, `SELECT EXISTS(SELECT FROM public.wheel_changes a
        JOIN public.wheel_changes b ON a.vehicle_id=b.vehicle_id AND (a.added,a.id)<(b.added,b.id)
        WHERE (a.id=$1 OR b.id=$1) AND a.deleted IS NULL AND b.deleted IS NULL
        AND (a.performed_on>b.performed_on OR (a.performed_on=b.performed_on AND a.performed_at>b.performed_at)))`,
		"record wheel changes in chronological order", id)
}

func requireLatest(ctx context.Context, tx pgx.Tx, id pgtype.UUID) error {
	return rejectWheelConflict(ctx, tx, `SELECT EXISTS(SELECT FROM public.wheel_changes c JOIN public.wheel_changes n
        ON n.vehicle_id=c.vehicle_id WHERE c.id=$1 AND n.deleted IS NULL AND (n.added,n.id)>(c.added,c.id))`,
		"only the latest wheel change can be withdrawn or have its positions corrected", id)
}

// ReplaceWheelChange corrects the checkpoint on its original vehicle at
// the version from [WheelChange]. Only the latest change may revise
// positions. Omitted positions revert to their previous assemblies if
// available. Older readings, dates and service links remain editable.
func ReplaceWheelChange(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, c wheel.Change) error {
	if err := c.Validate(); err != nil {
		return err
	}
	return editHistory(ctx, db, actor, id, version, change, func(tx pgx.Tx, old wheel.Change) error {
		if old.VehicleID != c.VehicleID {
			return validation.Error("a wheel change stays with its vehicle")
		}
		if err := saveCheckpoint(ctx, tx, id, old.Checkpoint, c.Checkpoint, checkpointUpdate); err != nil {
			return err
		}
		if !samePositions(old.Positions, c.Positions) {
			if err := resetPositions(ctx, tx, id, c.Positions); err != nil {
				return err
			}
			return fitPositions(ctx, tx, id, c)
		}
		// Later regrouping leaves past checkpoints alone. A newly
		// selected set must describe the wheels at this checkpoint.
		if c.WheelSetID != nil && !sameID(old.WheelSetID, c.WheelSetID) {
			if err := rejectWheelConflict(ctx, tx, `SELECT EXISTS(SELECT FROM public.wheel_installations i
                JOIN public.wheels w ON w.id=i.wheel_id WHERE i.installed_change_id=$1
                AND i.deleted IS NULL AND w.wheel_set_id IS DISTINCT FROM $2)`,
				"the selected set must contain the incoming wheels", id, c.WheelSetID); err != nil {
				return err
			}
		}
		return checkPeriods(ctx, tx, c.VehicleID)
	})
}

func samePositions(a, b []wheel.Fitment) bool {
	if len(a) != len(b) {
		return false
	}
	byName := make(map[string]wheel.Fitment, len(a))
	for _, p := range a {
		byName[p.Position] = p
	}
	for _, p := range b {
		q, ok := byName[p.Position]
		if !ok || p.Remove != q.Remove || !sameID(p.WheelID, q.WheelID) || !sameID(p.TireMountingID, q.TireMountingID) {
			return false
		}
	}
	return true
}

// WithdrawWheelChange undoes the latest swap at the version from
// [WheelChange]. It cannot restore an unavailable wheel or pairing.
func WithdrawWheelChange(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string) error {
	return editHistory(ctx, db, actor, id, version, change, func(tx pgx.Tx, old wheel.Change) error {
		if err := resetPositions(ctx, tx, id, nil); err != nil {
			return err
		}
		if err := checkPeriods(ctx, tx, old.VehicleID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "UPDATE public.wheel_changes SET deleted=now() WHERE id=$1", id)
		return recordError(err)
	})
}

// Reopen only the outgoing positions omitted from the replacement.
// A wheel still removed at this checkpoint may now be on another car.
// Withdrawal supplies no positions, so it restores every outgoing wheel.
func resetPositions(ctx context.Context, tx pgx.Tx, id pgtype.UUID, replacement []wheel.Fitment) error {
	if err := requireLatest(ctx, tx, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE public.wheel_installations SET deleted=now() WHERE installed_change_id=$1 AND deleted IS NULL", id); err != nil {
		return recordError(err)
	}
	keep := make([]string, len(replacement))
	for i, p := range replacement {
		keep[i] = p.Position
	}
	_, err := tx.Exec(ctx, `UPDATE public.wheel_installations SET removed_change_id=NULL
        WHERE removed_change_id=$1 AND deleted IS NULL AND position<>ALL($2::text[])`, id, keep)
	return recordError(err)
}

func fitPositions(ctx context.Context, tx pgx.Tx, id pgtype.UUID, c wheel.Change) error {
	if err := closePositions(ctx, tx, id, c); err != nil {
		return err
	}
	return installPositions(ctx, tx, id, c)
}

func closePositions(ctx context.Context, tx pgx.Tx, id pgtype.UUID, c wheel.Change) error {
	// Close every outgoing period before opening any. A rotation can
	// then reuse wheels that were installed at different positions.
	// A correction may already have closed a position at this checkpoint.
	for _, p := range c.Positions {
		tag, err := tx.Exec(ctx, `UPDATE public.wheel_installations SET removed_change_id=$1
            WHERE vehicle_id=$2 AND position=$3 AND deleted IS NULL
            AND (removed_change_id IS NULL OR removed_change_id=$1)`, id, c.VehicleID, p.Position)
		if err != nil {
			return recordError(err)
		}
		if p.Remove && tag.RowsAffected() == 0 {
			return validation.Error("cannot remove a wheel from an empty position")
		}
	}
	return nil
}

func installPositions(ctx context.Context, tx pgx.Tx, id pgtype.UUID, c wheel.Change) error {
	for _, p := range c.Positions {
		if p.Remove {
			continue
		}
		if err := requireLink(tx.QueryRow(ctx, `SELECT 1 FROM public.wheels w
            LEFT JOIN public.tire_mountings m ON m.wheel_id=w.id AND m.dismounted_on IS NULL AND m.deleted IS NULL
            WHERE w.id=$1 AND w.retired_on IS NULL AND w.deleted IS NULL
            AND m.id IS NOT DISTINCT FROM $2::uuid AND ($3::uuid IS NULL OR w.wheel_set_id=$3)`,
			p.WheelID, p.TireMountingID, c.WheelSetID),
			"check wheel_id, its current tire_mounting_id and the selected wheel_set_id"); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO public.wheel_installations(vehicle_id,position,wheel_id,tire_mounting_id,installed_change_id)
            VALUES($1,$2,$3,$4,$5)`, c.VehicleID, p.Position, p.WheelID, p.TireMountingID, id)
		if err != nil {
			return recordError(err)
		}
	}
	return checkPeriods(ctx, tx, c.VehicleID)
}

// Check both endpoints after edits and undo. The unique indexes enforce
// one current wheel per position and one current position per wheel.
func checkPeriods(ctx context.Context, tx pgx.Tx, vehicleID pgtype.UUID) error {
	return rejectWheelConflict(ctx, tx, `SELECT EXISTS(
        SELECT FROM public.wheel_installations i JOIN public.wheels w ON w.id=i.wheel_id
        LEFT JOIN public.wheel_sets s ON s.id=w.wheel_set_id
        JOIN public.wheel_changes a ON a.id=i.installed_change_id
        LEFT JOIN public.wheel_changes b ON b.id=i.removed_change_id
        LEFT JOIN public.tire_mountings m ON m.id=i.tire_mounting_id
        WHERE i.vehicle_id=$1 AND i.deleted IS NULL AND
          (w.deleted IS NOT NULL OR m.deleted IS NOT NULL OR a.performed_on<m.mounted_on
          OR coalesce(b.performed_on,'infinity')>m.dismounted_on
          OR coalesce(b.performed_on,'infinity')>w.retired_on
          OR coalesce(b.performed_on,'infinity')>s.disposed_on
          OR EXISTS (SELECT FROM public.wheel_installations j
             JOIN public.wheel_changes x ON x.id=j.installed_change_id
             LEFT JOIN public.wheel_changes y ON y.id=j.removed_change_id
             WHERE j.wheel_id=i.wheel_id AND j.vehicle_id<>i.vehicle_id AND j.deleted IS NULL
             AND (y.id IS NULL OR coalesce(y.performed_at>a.performed_at, y.performed_on>a.performed_on))
             AND (b.id IS NULL OR coalesce(b.performed_at>x.performed_at, b.performed_on>x.performed_on)))))`,
		"installation conflicts with mounting dates, retirement, disposal or another vehicle", vehicleID)
}
