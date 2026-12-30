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

// SetEntry identifies a named wheel set in the fleet.
type SetEntry struct {
	ID pgtype.UUID `json:"id"`
	wheel.Set
}

// WheelEntry identifies a physical wheel in the fleet.
type WheelEntry struct {
	ID pgtype.UUID `json:"id"`
	wheel.Wheel
}

// TireEntry identifies a physical tire, even if its markings match another tire.
type TireEntry struct {
	ID pgtype.UUID `json:"id"`
	wheel.Tire
}

// MountingEntry identifies one pairing, which may span several installations.
type MountingEntry struct {
	ID pgtype.UUID `json:"id"`
	wheel.Mounting
}

// Equipment manages the fleet's physical items and pairings. Use [WheelSets],
// [Wheels], [Tires] or [Mountings] to obtain the corresponding collection.
type Equipment[T interface{ Validate() error }, E any] struct {
	path, from, columns, order, insert, update, hide string
	dest                                             func(*T) []any
	args                                             func(pgtype.UUID, T) []any
	entry                                            func(pgtype.UUID, T) E
	check                                            func(context.Context, pgx.Tx, pgtype.UUID, T, T) error
	beforeWithdraw                                   func(context.Context, pgx.Tx, pgtype.UUID, T) error
}

// WheelSets groups wheels for selection independently of past installations.
func WheelSets() Equipment[wheel.Set, SetEntry] {
	return Equipment[wheel.Set, SetEntry]{
		"POST /api/v1/wheel-sets", "public.wheel_sets g", wheelSetColumns, `name COLLATE "C",id`, wheelSetInsert, wheelSetUpdate,
		`UPDATE public.wheel_sets SET deleted=now() WHERE id=$1
         AND NOT EXISTS(SELECT FROM public.wheels WHERE wheel_set_id=$1 AND deleted IS NULL)
         AND NOT EXISTS(SELECT FROM public.wheel_changes WHERE wheel_set_id=$1 AND deleted IS NULL)`,
		wheelSetDest, wheelSetArgs, func(id pgtype.UUID, v wheel.Set) SetEntry { return SetEntry{id, v} },
		checkOwnership, releaseSet,
	}
}

// Wheels keeps retired rims identifiable by their original IDs.
func Wheels() Equipment[wheel.Wheel, WheelEntry] {
	return Equipment[wheel.Wheel, WheelEntry]{
		"POST /api/v1/wheels", "public.wheels w", rimColumns, `name COLLATE "C",id`, rimInsert, rimUpdate,
		`UPDATE public.wheels SET deleted=now() WHERE id=$1
         AND NOT EXISTS(SELECT FROM public.wheel_sets WHERE id=wheels.wheel_set_id AND disposed_on IS NOT NULL)
         AND NOT EXISTS(SELECT FROM public.tire_mountings WHERE wheel_id=$1 AND deleted IS NULL)
         AND NOT EXISTS(SELECT FROM public.wheel_installations WHERE wheel_id=$1 AND deleted IS NULL)`,
		rimDest, rimArgs, func(id pgtype.UUID, v wheel.Wheel) WheelEntry { return WheelEntry{id, v} }, checkWheel, nil,
	}
}

// Tires keeps retired tires available for measurements and mileage.
func Tires() Equipment[wheel.Tire, TireEntry] {
	return Equipment[wheel.Tire, TireEntry]{
		"POST /api/v1/tires", "public.tires t", tireColumns, `name COLLATE "C",id`, tireInsert, tireUpdate,
		`UPDATE public.tires SET deleted=now() WHERE id=$1
         AND NOT EXISTS(SELECT FROM public.tire_mountings WHERE tire_id=$1 AND deleted IS NULL)
         AND NOT EXISTS(SELECT FROM public.measurements r JOIN public.measurement_sets s ON s.id=r.measurement_set_id
             WHERE r.tire_id=$1 AND r.deleted IS NULL AND s.deleted IS NULL)`,
		tireDest, tireArgs, func(id pgtype.UUID, v wheel.Tire) TireEntry { return TireEntry{id, v} }, checkTire, nil,
	}
}

// Mountings keeps each physical pairing fixed. Correct dates, notes or
// service attribution in place. Dismount before starting a new pairing.
func Mountings() Equipment[wheel.Mounting, MountingEntry] {
	return Equipment[wheel.Mounting, MountingEntry]{
		"POST /api/v1/tire-mountings", "public.tire_mountings m", mountingColumns, `mounted_on DESC NULLS LAST,id DESC`, mountingInsert, mountingUpdate,
		`UPDATE public.tire_mountings SET deleted=now() WHERE id=$1
         AND NOT EXISTS(SELECT FROM public.wheel_installations WHERE tire_mounting_id=$1 AND deleted IS NULL)`,
		mountingDest, mountingArgs, func(id pgtype.UUID, v wheel.Mounting) MountingEntry { return MountingEntry{id, v} }, checkMounting, nil,
	}
}

// List returns retained items, including retired ones, by name then ID.
// Mountings sort by latest mount day first, unknown last, then descending ID.
func (c Equipment[T, E]) List(ctx context.Context, db *pgxpool.Pool) ([]E, error) {
	rows, err := db.Query(ctx, "SELECT id,"+c.columns+" FROM "+c.from+" WHERE deleted IS NULL ORDER BY "+c.order, numericText())
	if err != nil {
		return nil, recordError(err)
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (E, error) {
		var id pgtype.UUID
		var v T
		err := row.Scan(append([]any{&id}, c.dest(&v)...)...)
		return c.entry(id, v), err
	})
	return list, recordError(err)
}

// Get returns the editable fields and version for replacement or withdrawal.
func (c Equipment[T, E]) Get(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (T, string, error) {
	return c.read(ctx, db, id, false)
}

func (c Equipment[T, E]) read(ctx context.Context, db rowReader, id pgtype.UUID, lock bool) (T, string, error) {
	var v T
	query := "SELECT " + c.columns + " FROM " + c.from + " WHERE id=$1 AND deleted IS NULL"
	if lock {
		if err := lockWheelHistory(ctx, db); err != nil {
			return v, "", err
		}
		query += " FOR NO KEY UPDATE"
	}
	if err := db.QueryRow(ctx, query, numericText(), id).Scan(c.dest(&v)...); err != nil {
		return v, "", recordError(err)
	}
	version, err := recordVersion(id, v)
	return v, version, err
}

// Create records an item or mounting. An exact retry returns the first ID.
func (c Equipment[T, E]) Create(ctx context.Context, db *pgxpool.Pool, actor, key pgtype.UUID, v T) (pgtype.UUID, error) {
	if err := v.Validate(); err != nil {
		return pgtype.UUID{}, err
	}
	return database.CreateRecord(ctx, db, actor, key, c.path, v, func(tx pgx.Tx, id pgtype.UUID) error {
		if err := lockWheelHistory(ctx, tx); err != nil {
			return err
		}
		var old T
		if err := c.check(ctx, tx, id, old, v); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, c.insert, c.args(id, v)...)
		return recordError(err)
	})
}

// Replace corrects an item at the version from [Equipment.Get]. Retirement
// preserves past usage and requires the end of any current installation.
func (c Equipment[T, E]) Replace(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, v T) error {
	if err := v.Validate(); err != nil {
		return err
	}
	return editHistory(ctx, db, actor, id, version, c.read, func(tx pgx.Tx, old T) error {
		if err := c.check(ctx, tx, id, old, v); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, c.update, c.args(id, v)...)
		return recordError(err)
	})
}

// Withdraw hides an unused record at the version from [Equipment.Get].
// Retire a used wheel or tire with [Equipment.Replace] instead.
func (c Equipment[T, E]) Withdraw(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string) error {
	return editHistory(ctx, db, actor, id, version, c.read, func(tx pgx.Tx, old T) error {
		if c.beforeWithdraw != nil {
			if err := c.beforeWithdraw(ctx, tx, id, old); err != nil {
				return err
			}
		}
		return hideRecord(ctx, tx, id, c.hide)
	})
}

// A single swap can touch several positions, stored assemblies and two
// sets. Serialize these short writes within the archive so checks on open
// periods and new pairings share one order. Reads take no advisory lock.
func lockWheelHistory(ctx context.Context, db rowReader) error {
	var ignored any
	return recordError(db.QueryRow(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('shadetree.wheels',0))`).Scan(&ignored))
}

func checkWheelSet(ctx context.Context, tx pgx.Tx, id *pgtype.UUID) error {
	if id == nil {
		return nil
	}
	return requireLink(tx.QueryRow(ctx, "SELECT 1 FROM public.wheel_sets WHERE id=$1 AND deleted IS NULL AND disposed_on IS NULL", id),
		"wheel_set_id must identify an available wheel set")
}

func checkWheel(ctx context.Context, tx pgx.Tx, id pgtype.UUID, old, v wheel.Wheel) error {
	if err := checkActualDays(ctx, tx, actualDay{"retired_on", v.RetiredOn}); err != nil {
		return err
	}
	if !sameID(old.WheelSetID, v.WheelSetID) {
		if err := checkWheelSet(ctx, tx, old.WheelSetID); err != nil {
			return err
		}
		if err := checkWheelSet(ctx, tx, v.WheelSetID); err != nil {
			return err
		}
	}
	if v.RetiredOn == nil {
		return nil
	}
	return rejectWheelConflict(ctx, tx, `SELECT EXISTS(
        SELECT FROM public.wheel_installations i LEFT JOIN public.wheel_changes c ON c.id=i.removed_change_id
        WHERE i.wheel_id=$1 AND i.deleted IS NULL AND (c.performed_on IS NULL OR c.performed_on>$2)
        UNION ALL SELECT FROM public.tire_mountings WHERE wheel_id=$1 AND deleted IS NULL
        AND (dismounted_on IS NULL OR dismounted_on>$2))`, "remove and dismount the wheel before retirement", id, v.RetiredOn)
}

func checkTire(ctx context.Context, tx pgx.Tx, id pgtype.UUID, _, v wheel.Tire) error {
	if err := checkActualDays(ctx, tx, actualDay{"retired_on", v.RetiredOn}); err != nil {
		return err
	}
	if v.RetiredOn == nil {
		return nil
	}
	return rejectWheelConflict(ctx, tx, `SELECT EXISTS(SELECT FROM public.tire_mountings
        WHERE tire_id=$1 AND deleted IS NULL AND (dismounted_on IS NULL OR dismounted_on>$2))`,
		"dismount the tire before retirement", id, v.RetiredOn)
}

func rejectWheelConflict(ctx context.Context, tx pgx.Tx, query string, detail validation.Error, args ...any) error {
	var conflict bool
	if err := tx.QueryRow(ctx, query, args...).Scan(&conflict); err != nil {
		return recordError(err)
	}
	if conflict {
		return detail
	}
	return nil
}

func checkMounting(ctx context.Context, tx pgx.Tx, id pgtype.UUID, old, m wheel.Mounting) error {
	if err := checkActualDays(ctx, tx, actualDay{"mounted_on", m.MountedOn}, actualDay{"dismounted_on", m.DismountedOn}); err != nil {
		return err
	}
	if old.WheelID.Valid && (old.WheelID != m.WheelID || old.TireID != m.TireID) {
		return validation.Error("a different wheel or tire requires a new mounting")
	}
	if m.WorkRecordServiceID != nil && !sameID(m.WorkRecordServiceID, old.WorkRecordServiceID) {
		if err := requireLink(tx.QueryRow(ctx, `SELECT 1 FROM public.work_record_services s JOIN public.work_records w ON w.id=s.work_record_id
            WHERE s.id=$1 AND w.deleted IS NULL AND s.deleted IS NULL FOR SHARE OF w,s`, m.WorkRecordServiceID),
			"work_record_service_id must identify a retained performed service"); err != nil {
			return err
		}
	}
	var wheelOK, tireOK, usable bool
	err := tx.QueryRow(ctx, `SELECT w.id IS NOT NULL, t.id IS NOT NULL,
		(w.retired_on IS NULL OR coalesce($3::date,'infinity')<=w.retired_on)
		AND (t.retired_on IS NULL OR coalesce($3::date,'infinity')<=t.retired_on)
		AND (s.disposed_on IS NULL OR $3::date IS NOT NULL AND $3<=s.disposed_on
		    OR $4 AND ($5::date IS NULL OR $5<=s.disposed_on))
		FROM (VALUES ($1::uuid,$2::uuid)) AS input(wheel_id,tire_id)
		LEFT JOIN public.wheels w ON w.id=input.wheel_id AND w.deleted IS NULL
		LEFT JOIN public.wheel_sets s ON s.id=w.wheel_set_id
		LEFT JOIN public.tires t ON t.id=input.tire_id AND t.deleted IS NULL`,
		m.WheelID, m.TireID, m.DismountedOn, old.WheelID.Valid && old.DismountedOn == nil && m.DismountedOn == nil,
		m.MountedOn).Scan(&wheelOK, &tireOK, &usable)
	if err != nil {
		return recordError(err)
	}
	if !wheelOK {
		return validation.Error("wheel_id must identify an available wheel")
	}
	if !tireOK {
		return validation.Error("tire_id must identify an available tire")
	}
	if !usable {
		return validation.Error("mounting extends past retirement or disposal")
	}
	// Allow a replacement on the dismount day. Two open pairings always
	// conflict, including when the mounting day is unknown.
	if err := rejectWheelConflict(ctx, tx, `SELECT EXISTS(SELECT FROM public.tire_mountings
        WHERE id IS DISTINCT FROM $1 AND deleted IS NULL AND (wheel_id=$2 OR tire_id=$3)
        AND (dismounted_on IS NULL OR $4::date IS NULL OR dismounted_on>$4)
        AND ($5::date IS NULL OR mounted_on IS NULL OR mounted_on<$5))`,
		"another mounting uses this wheel or tire during that period", id, m.WheelID, m.TireID, m.MountedOn, m.DismountedOn); err != nil {
		return err
	}
	return rejectWheelConflict(ctx, tx, `SELECT EXISTS(SELECT FROM public.wheel_installations i
        JOIN public.wheel_changes a ON a.id=i.installed_change_id
        LEFT JOIN public.wheel_changes b ON b.id=i.removed_change_id
        WHERE i.tire_mounting_id=$1 AND i.deleted IS NULL
        AND (a.performed_on<$2 OR ($3::date IS NOT NULL AND (b.performed_on IS NULL OR b.performed_on>$3))))`,
		"mounting dates must cover every installation, including removal", id, m.MountedOn, m.DismountedOn)
}
