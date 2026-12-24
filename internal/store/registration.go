package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/validation"
	"github.com/nugget/shadetree/internal/vehicle"
)

// RegistrationRenewals lists every active vehicle by renewal deadline,
// earliest first, then by display name and ID. Unknown deadlines sort last.
// The database computes coverage and days remaining as of the workshop day.
func RegistrationRenewals(ctx context.Context, db *pgxpool.Pool) ([]vehicle.RegistrationRenewal, error) {
	const query = "SELECT " + renewalColumns + ` FROM public.registration_renewals n
        ORDER BY n.renew_by ASC NULLS LAST, n.display_name COLLATE "C", n.vehicle_id`
	rows, err := db.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("query registration renewals: %w", database.Redact(err))
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (vehicle.RegistrationRenewal, error) {
		var r vehicle.RegistrationRenewal
		err := row.Scan(renewalDest(&r)...)
		return r, err
	})
	if err != nil {
		return nil, fmt.Errorf("read registration renewals: %w", database.Redact(err))
	}
	return list, nil
}

// CreateRegistration records one confirmed term. A retry with the same
// actor, key and input returns its original ID, even after withdrawal.
func CreateRegistration(ctx context.Context, db *pgxpool.Pool, actor, key pgtype.UUID, r vehicle.Registration) (pgtype.UUID, error) {
	if err := r.Validate(); err != nil {
		return pgtype.UUID{}, err
	}
	return database.CreateRecord(ctx, db, actor, key, "POST /api/v1/registrations", r, func(tx pgx.Tx, id pgtype.UUID) error {
		if err := checkActualDays(ctx, tx, actualDay{"issued_on", r.IssuedOn}); err != nil {
			return err
		}
		if err := lockVehicle(ctx, tx, r.VehicleID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, registrationInsert, registrationArgs(id, r)...)
		return recordError(err)
	})
}

// RegistrationEntry identifies a confirmed term in vehicle history.
type RegistrationEntry struct {
	ID pgtype.UUID `json:"id"`
	vehicle.Registration
}

const visibleRegistrations = `
    FROM public.registrations g JOIN public.vehicles v ON v.id=g.vehicle_id
    WHERE g.deleted IS NULL AND v.deleted IS NULL`

// RegistrationHistory lists up to [HistoryPageSize] terms from a nonnegative
// offset. Sort by start date, falling back to expiration then issue date,
// newest first and undated last. A nil next offset marks the last page.
func RegistrationHistory(ctx context.Context, db *pgxpool.Pool, vehicleID pgtype.UUID, offset int) ([]RegistrationEntry, *int, error) {
	const query = "SELECT g.id," + registrationColumns + visibleRegistrations + ` AND g.vehicle_id=$1
        ORDER BY coalesce(g.starts_on,g.expires_on,g.issued_on) DESC NULLS LAST,g.id DESC LIMIT $2 OFFSET $3`
	return historyPage(ctx, db, vehicleID, offset, query, func(row pgx.CollectableRow) (RegistrationEntry, error) {
		var entry RegistrationEntry
		err := row.Scan(append([]any{&entry.ID}, registrationDest(&entry.Registration)...)...)
		return entry, err
	})
}

// Registration returns the term and its version for correction or withdrawal.
func Registration(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (vehicle.Registration, string, error) {
	return registration(ctx, db, id, false)
}

func registration(ctx context.Context, db rowReader, id pgtype.UUID, lock bool) (vehicle.Registration, string, error) {
	const visible = visibleRegistrations + " AND g.id=$1"
	query := "SELECT " + registrationColumns + visible
	if lock {
		query += " FOR NO KEY UPDATE OF g FOR SHARE OF v"
	}
	var r vehicle.Registration
	if err := db.QueryRow(ctx, query, numericText(), id).Scan(registrationDest(&r)...); err != nil {
		return vehicle.Registration{}, "", historyReadError(ctx, db, id, lock, visible, err)
	}
	version, err := recordVersion(id, r)
	return r, version, err
}

// ReplaceRegistration corrects the term on the original vehicle at the
// version from [Registration]. Use [CreateRegistration] for a new term.
func ReplaceRegistration(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, r vehicle.Registration) error {
	if err := r.Validate(); err != nil {
		return err
	}
	return database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		old, current, err := registration(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if current != version {
			return ErrStaleRecord
		}
		if old.VehicleID != r.VehicleID {
			return validation.Error("use PATCH to change vehicle_id")
		}
		if err := checkActualDays(ctx, tx, actualDay{"issued_on", r.IssuedOn}); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, registrationUpdate, registrationArgs(id, r)...)
		return recordError(err)
	})
}

// ReassignRegistration moves a term and its evidence to another vehicle
// at the version from [Registration]. Neither vehicle profile changes.
func ReassignRegistration(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, move vehicle.Reassignment) error {
	return database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		old, current, err := registration(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if current != version {
			return ErrStaleRecord
		}
		if err := lockDestination(ctx, tx, old.VehicleID, move.VehicleID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE public.registrations SET vehicle_id=$1 WHERE id=$2", move.VehicleID, id)
		return recordError(err)
	})
}

// WithdrawRegistration hides a term at the version from [Registration].
// Its attachments disappear from history. Originals remain available.
func WithdrawRegistration(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string) error {
	return withdraw(ctx, db, actor, id, version, registration,
		"UPDATE public.registrations SET deleted=now() WHERE id=$1")
}
