// Package store reads and writes the Shadetree archive in PostgreSQL.
// Callers own the pools and must authenticate and authorize each operation.
// Use a separate owner connection for token administration.
package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/vehicle"
)

func checkNonOwner(ctx context.Context, db *pgxpool.Pool) error {
	var owner bool
	err := db.QueryRow(ctx, `SELECT bool_or(pg_has_role(relowner, 'USAGE'))
		FROM pg_catalog.pg_class WHERE oid IN ('public.api_tokens'::regclass,
		'public.users'::regclass, 'public.vehicles'::regclass, 'public.api_writes'::regclass)`).Scan(&owner)
	if err != nil {
		return fmt.Errorf("check archive role: %w", database.Redact(err))
	}
	if owner {
		return errors.New("serve requires a separate database role without archive ownership")
	}
	return nil
}

// CheckReader rejects an API connection with archive owner privileges or
// missing read permissions for the accounts or fleet.
// Call it after [database.RequireCurrent] and before accepting requests.
func CheckReader(ctx context.Context, db *pgxpool.Pool) error {
	if err := checkNonOwner(ctx, db); err != nil {
		return err
	}
	// Check the actual column grants without reading credentials or records.
	if _, err := db.Exec(ctx, actorQuery+" LIMIT 0", []byte{}); err != nil {
		return fmt.Errorf("check credential access: %w", database.Redact(err))
	}
	if _, err := db.Exec(ctx, fleetQuery+" LIMIT 0"); err != nil {
		return fmt.Errorf("check fleet access: %w", database.Redact(err))
	}
	return nil
}

const fleetQuery = `SELECT id,display_name,vehicle_type,make,model,"trim",model_year,odometer_unit
	FROM public.vehicles WHERE deleted IS NULL AND retired_on IS NULL
	ORDER BY display_name COLLATE "C",id`

// ActiveFleet returns a non-nil slice ordered by display name and then ID.
// Retirement and withdrawal both remove a vehicle from this list.
func ActiveFleet(ctx context.Context, db *pgxpool.Pool) ([]vehicle.Summary, error) {
	rows, err := db.Query(ctx, fleetQuery)
	if err != nil {
		return nil, fmt.Errorf("query fleet: %w", database.Redact(err))
	}
	fleet, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (vehicle.Summary, error) {
		var v vehicle.Summary
		err := row.Scan(&v.ID, &v.DisplayName, &v.VehicleType, &v.Make, &v.Model, &v.Trim, &v.ModelYear, &v.OdometerUnit)
		return v, err
	})
	if err != nil {
		return nil, fmt.Errorf("read fleet: %w", database.Redact(err))
	}
	return fleet, nil
}
