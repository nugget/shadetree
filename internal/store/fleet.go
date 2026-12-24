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

// Keep vehicles in the result when their selected image is withdrawn.
// Profiles and summaries must agree without fetching the original bytes.
const visibleVehicles = `
    FROM public.vehicles v
    LEFT JOIN (public.media_attachments a JOIN public.media m ON m.id=a.media_id AND m.deleted IS NULL)
        ON a.id=v.thumbnail_attachment_id AND a.deleted IS NULL
    WHERE v.deleted IS NULL`

const fleetQuery = "SELECT " + summaryColumns + visibleVehicles + `
        AND ($1::text='all' OR $1=CASE WHEN retired_on <= (SELECT evaluated_on FROM public.workshop_calendar) THEN 'retired' ELSE 'active' END)
    ORDER BY v.display_name COLLATE "C",v.id`

// Fleet returns active, retired or all vehicle summaries ordered by display
// name and then ID. Supply "active", "retired" or "all". Retirement takes
// effect on the workshop calendar date, as in registration_renewals.
// Withdrawn vehicles never appear. An empty result is a non-nil slice.
func Fleet(ctx context.Context, db *pgxpool.Pool, status string) ([]vehicle.Summary, error) {
	rows, err := db.Query(ctx, fleetQuery, status)
	if err != nil {
		return nil, fmt.Errorf("query fleet: %w", database.Redact(err))
	}
	fleet, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (vehicle.Summary, error) {
		var v vehicle.Summary
		err := row.Scan(summaryDest(&v)...)
		return v, err
	})
	if err != nil {
		return nil, fmt.Errorf("read fleet: %w", database.Redact(err))
	}
	return fleet, nil
}
