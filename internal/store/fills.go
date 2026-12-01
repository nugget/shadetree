package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/fuel"
)

// Fills returns a vehicle's fuel logs that have not been deleted, in the
// order that [fuel.Compute] needs: by odometer, then by time, then by ID. It
// returns an empty slice, not nil, when there are none. It does not check the
// vehicle itself, so an unknown or deleted vehicle's ID is not an error;
// callers that need that check call [Store.Vehicle] first.
func (s *Store) Fills(ctx context.Context, vehicleID int64) ([]fuel.Fill, error) {
	rows, err := s.db.Query(ctx, `SELECT `+fillColumns+` FROM fuel_logs
		WHERE vehicle_id = $1 AND deleted_at IS NULL
		ORDER BY odometer, filled_at, id`, vehicleID)
	if err != nil {
		return nil, fmt.Errorf("list vehicle %d fuel: %w", vehicleID, database.Redact(err))
	}
	fills, err := pgx.CollectRows(rows, scanFill)
	if err != nil {
		return nil, fmt.Errorf("list vehicle %d fuel: %w", vehicleID, database.Redact(err))
	}
	return fills, nil
}

// fillColumns are the columns scanFill reads, in its order.
const fillColumns = `id, vehicle_id, filled_at, odometer, volume, unit_price, cost_cents, partial,
	follows_missed_fill, fuel_grade, station, notes, import_source, created_at, updated_at`

// scanFill reads one fill. Its volume and unit price scan through their own
// methods, which keep the columns' four places exactly.
func scanFill(row pgx.CollectableRow) (fuel.Fill, error) {
	var f fuel.Fill
	err := row.Scan(&f.ID, &f.VehicleID, &f.FilledAt, &f.Odometer, &f.Volume, &f.UnitPrice, &f.CostCents, &f.Partial,
		&f.FollowsMissedFill, &f.FuelGrade, &f.Station, &f.Notes, &f.ImportSource, &f.CreatedAt, &f.UpdatedAt)
	return f, err
}
