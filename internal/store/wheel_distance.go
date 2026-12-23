package store

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/wheel"
)

// InstallationEntry shows one installation period and its distance
// evidence. Readings outside the installation period retain their IDs
// but leave DistanceKM nil, as do missing or reversed readings. A nil
// TireID leaves the tire unknown.
type InstallationEntry struct {
	ID pgtype.UUID `json:"id"`
	wheel.Installation
	TireID           *pgtype.UUID    `json:"tire_id,omitempty"`
	FromReadingID    *pgtype.UUID    `json:"from_reading_id,omitempty"`
	ThroughReadingID *pgtype.UUID    `json:"through_reading_id,omitempty"`
	DistanceKM       *pgtype.Numeric `json:"distance_km,omitempty"`
	Installed        bool            `json:"installed"`
}

// InstallationHistory lists up to [HistoryPageSize] periods. Current
// wheels come first, then earlier installations, newest first. A nil
// next offset marks the final page.
func InstallationHistory(ctx context.Context, db *pgxpool.Pool, vehicleID pgtype.UUID, offset int) ([]InstallationEntry, *int, error) {
	return historyPage(ctx, db, vehicleID, offset, "SELECT i.id,"+installationColumns+`,d.tire_id,d.from_reading_id,d.through_reading_id,d.distance_km,d.installed
        FROM public.wheel_installations i JOIN public.wheel_installation_distances d ON d.wheel_installation_id=i.id
        JOIN public.wheel_changes c ON c.id=i.installed_change_id WHERE i.vehicle_id=$1
        ORDER BY d.installed DESC,c.performed_on DESC,c.added DESC,c.id DESC,i.position LIMIT $2 OFFSET $3`,
		func(row pgx.CollectableRow) (InstallationEntry, error) {
			var e InstallationEntry
			dest := append([]any{&e.ID}, installationDest(&e.Installation)...)
			err := row.Scan(append(dest, &e.TireID, &e.FromReadingID, &e.ThroughReadingID, &e.DistanceKM, &e.Installed)...)
			return e, err
		})
}

// TireMileage lists all retained tires by ID. The database sums measured
// periods across rotations and storage, rounding only the final totals.
func TireMileage(ctx context.Context, db *pgxpool.Pool) ([]wheel.Mileage, error) {
	rows, err := db.Query(ctx, "SELECT "+mileageColumns+" FROM public.tire_mileage d ORDER BY d.tire_id", numericText())
	if err != nil {
		return nil, recordError(err)
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (wheel.Mileage, error) {
		var m wheel.Mileage
		err := row.Scan(mileageDest(&m)...)
		return m, err
	})
	return list, recordError(err)
}
