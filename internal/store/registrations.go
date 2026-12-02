package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/registration"
)

// Registrations returns the registrations that have not been deleted: every
// vehicle's when vehicleID is 0, and otherwise that vehicle's alone, which
// is empty for an unknown vehicle. The latest period comes first, so a
// vehicle's current registration leads its list; a tie goes to the newer
// row. It returns an empty slice, not nil, when there are none.
func (s *Store) Registrations(ctx context.Context, vehicleID int64) ([]registration.Registration, error) {
	query := `SELECT ` + registrationColumns + ` FROM registrations WHERE deleted_at IS NULL`
	var args []any
	if vehicleID != 0 {
		query += ` AND vehicle_id = $1`
		args = append(args, vehicleID)
	}
	query += ` ORDER BY starts_on DESC, id DESC`
	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list registrations: %w", database.Redact(err))
	}
	registrations, err := pgx.CollectRows(rows, scanRegistration)
	if err != nil {
		return nil, fmt.Errorf("list registrations: %w", database.Redact(err))
	}
	return registrations, nil
}

// Registration returns registration id. It returns [ErrNotFound] if no such
// registration exists or it has been deleted, and a wrapped error if the
// query fails.
func (s *Store) Registration(ctx context.Context, id int64) (registration.Registration, error) {
	r, err := readRegistration(ctx, s.db, id, false)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return registration.Registration{}, fmt.Errorf("read registration %d: %w", id, err)
	}
	return r, err
}

// CreateRegistration normalizes and checks f, as
// [registration.Fields.Normalize] describes, and saves it as a new
// registration, with actor as the user who created it (0 records no user),
// and records a "registration_created" event. It returns the registration
// as saved. Invalid input, including a vehicle that does not exist or has
// been deleted, returns a *[check.Error] and changes nothing.
func (s *Store) CreateRegistration(ctx context.Context, actor int64, f registration.Fields) (
	registration.Registration, error) {
	if err := f.Normalize(); err != nil {
		return registration.Registration{}, err
	}
	var created registration.Registration
	err := s.inTx(ctx, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if err := requireVehicle(ctx, tx, f.VehicleID); err != nil {
			return err
		}
		if err := requireStorableJSON(ctx, tx, "details", f.Details); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `INSERT INTO registrations (vehicle_id, jurisdiction, plate, class, starts_on,
				issued_on, expires_on, cost_cents, details, notes, created_by, updated_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::jsonb, $10, NULLIF($11::bigint, 0), NULLIF($11::bigint, 0))
			RETURNING `+registrationColumns, f.VehicleID, f.Jurisdiction, f.Plate, f.Class, f.StartsOn, f.IssuedOn,
			f.ExpiresOn, f.CostCents, string(f.Details), f.Notes, actor)
		if err != nil {
			return fmt.Errorf("create registration: %w", database.Redact(err))
		}
		if created, err = pgx.CollectExactlyOneRow(rows, scanRegistration); err != nil {
			return fmt.Errorf("create registration: %w", database.Redact(err))
		}
		return writeEvent(ctx, tx, actor, "registrations", created.ID, "registration_created", nil, &created)
	})
	if err != nil {
		return registration.Registration{}, err
	}
	return created, nil
}

// ReplaceRegistration normalizes and checks f, as
// [registration.Fields.Normalize] describes, and makes it the whole of
// registration id, with actor as the user who changed it, and records a
// "registration_updated" event holding the registration before and after.
// It returns the registration as saved. It returns [ErrNotFound] for a
// registration that does not exist or has been deleted, [ErrReadOnly] for
// an imported one, and a *[check.Error] for invalid input; each changes
// nothing.
func (s *Store) ReplaceRegistration(ctx context.Context, actor, id int64, f registration.Fields) (
	registration.Registration, error) {
	if err := f.Normalize(); err != nil {
		return registration.Registration{}, err
	}
	var replaced registration.Registration
	err := s.inTx(ctx, pgx.TxOptions{}, func(tx pgx.Tx) error {
		before, err := lockRegistration(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := requireVehicle(ctx, tx, f.VehicleID); err != nil {
			return err
		}
		if err := requireStorableJSON(ctx, tx, "details", f.Details); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `UPDATE registrations SET vehicle_id = $2, jurisdiction = $3, plate = $4,
				class = $5, starts_on = $6, issued_on = $7, expires_on = $8, cost_cents = $9, details = $10::jsonb,
				notes = $11, updated_by = NULLIF($12::bigint, 0), updated_at = now()
			WHERE id = $1 RETURNING `+registrationColumns, id, f.VehicleID, f.Jurisdiction, f.Plate, f.Class,
			f.StartsOn, f.IssuedOn, f.ExpiresOn, f.CostCents, string(f.Details), f.Notes, actor)
		if err != nil {
			return fmt.Errorf("update registration %d: %w", id, database.Redact(err))
		}
		if replaced, err = pgx.CollectExactlyOneRow(rows, scanRegistration); err != nil {
			return fmt.Errorf("update registration %d: %w", id, database.Redact(err))
		}
		return writeEvent(ctx, tx, actor, "registrations", id, "registration_updated", &before, &replaced)
	})
	if err != nil {
		return registration.Registration{}, err
	}
	return replaced, nil
}

// DeleteRegistration marks registration id deleted, with actor as the user
// who deleted it, and records a "registration_deleted" event holding the
// registration as it was. The row stays in the database, and no longer
// counts as the vehicle's current registration. It returns [ErrNotFound]
// for a registration that does not exist or is already deleted, and
// [ErrReadOnly] for an imported one; each changes nothing.
func (s *Store) DeleteRegistration(ctx context.Context, actor, id int64) error {
	return s.inTx(ctx, pgx.TxOptions{}, func(tx pgx.Tx) error {
		before, err := lockRegistration(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE registrations SET deleted_at = now(), updated_at = now(),
				updated_by = NULLIF($2::bigint, 0) WHERE id = $1`, id, actor); err != nil {
			return fmt.Errorf("delete registration %d: %w", id, database.Redact(err))
		}
		return writeEvent(ctx, tx, actor, "registrations", id, "registration_deleted", &before, nil)
	})
}

// lockRegistration locks registration id for the rest of tx and returns it
// as it is now. It returns [ErrNotFound] for a registration that does not
// exist or has been deleted, and [ErrReadOnly] for an imported one.
func lockRegistration(ctx context.Context, tx pgx.Tx, id int64) (registration.Registration, error) {
	r, err := readRegistration(ctx, tx, id, true)
	if errors.Is(err, ErrNotFound) {
		return registration.Registration{}, err
	}
	if err != nil {
		return registration.Registration{}, fmt.Errorf("lock registration %d: %w", id, err)
	}
	if r.ImportSource != nil {
		return registration.Registration{}, ErrReadOnly
	}
	return r, nil
}

// readRegistration returns registration id, or [ErrNotFound] when it does
// not exist or has been deleted. With lock, it also locks the row for the
// rest of q's transaction. Its errors are redacted and carry no context of
// their own.
func readRegistration(ctx context.Context, q querier, id int64, lock bool) (registration.Registration, error) {
	query := `SELECT ` + registrationColumns + ` FROM registrations WHERE id = $1 AND deleted_at IS NULL`
	if lock {
		query += ` FOR UPDATE`
	}
	rows, err := q.Query(ctx, query, id)
	if err != nil {
		return registration.Registration{}, database.Redact(err)
	}
	r, err := pgx.CollectExactlyOneRow(rows, scanRegistration)
	if errors.Is(err, pgx.ErrNoRows) {
		return registration.Registration{}, ErrNotFound
	}
	if err != nil {
		return registration.Registration{}, database.Redact(err)
	}
	return r, nil
}

// registrationColumns are the columns scanRegistration reads, in its order.
const registrationColumns = `id, vehicle_id, jurisdiction, plate, class, starts_on, issued_on, expires_on,
	cost_cents, details, notes, import_source, created_at, updated_at`

func scanRegistration(row pgx.CollectableRow) (registration.Registration, error) {
	var r registration.Registration
	err := row.Scan(&r.ID, &r.VehicleID, &r.Jurisdiction, &r.Plate, &r.Class, &r.StartsOn, &r.IssuedOn,
		&r.ExpiresOn, &r.CostCents, &r.Details, &r.Notes, &r.ImportSource, &r.CreatedAt, &r.UpdatedAt)
	return r, err
}
