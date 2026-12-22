// Package store reads and writes the Shadetree archive in PostgreSQL.
// Callers own the pools and must authenticate and authorize each operation.
// Account creation and token administration assume database ownership
// for one transaction per command.
package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/vehicle"
)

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
