// Package lubelogger imports vehicles and directly entered fuel records from a
// database restored from a LubeLogger PostgreSQL dump. Fuel records that the
// Road Trip sync tool copied into LubeLogger are skipped and counted, since
// Road Trip's own export is the source for those fills.
package lubelogger

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Snapshot is what one import reads from LubeLogger.
type Snapshot struct {
	// Vehicles are in LubeLogger ID order.
	Vehicles []Vehicle
	// Fills are the directly entered fuel records, in LubeLogger ID order.
	Fills []Fill
	// SyncedCopies counts, by LubeLogger vehicle ID, the fuel records skipped
	// as copies made by the Road Trip sync tool.
	SyncedCopies map[int64]int
}

// beginner starts transactions; *pgxpool.Pool satisfies it.
type beginner interface {
	BeginTx(ctx context.Context, opts pgx.TxOptions) (pgx.Tx, error)
}

// Read reads every vehicle and fuel record from one read-only snapshot of the
// LubeLogger database. LubeLogger's dates are read as midnight in loc, the
// garage timezone.
func Read(ctx context.Context, db beginner, loc *time.Location) (Snapshot, error) {
	var snap Snapshot
	err := pgx.BeginTxFunc(ctx, db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		vehicles, err := readVehicles(ctx, tx)
		if err != nil {
			return err
		}
		snap, err = readFills(ctx, tx, vehicles, loc)
		return err
	})
	if err != nil {
		return Snapshot{}, err
	}
	return snap, nil
}

func readVehicles(ctx context.Context, tx pgx.Tx) ([]Vehicle, error) {
	rows, err := tx.Query(ctx, `SELECT id, data FROM app.vehicles ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("read LubeLogger vehicles: %w", err)
	}
	vehicles, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Vehicle, error) {
		var id int64
		var data []byte
		if err := row.Scan(&id, &data); err != nil {
			return Vehicle{}, err
		}
		return parseVehicle(id, data)
	})
	if err != nil {
		return nil, fmt.Errorf("read LubeLogger vehicles: %w", err)
	}
	return vehicles, nil
}

// readFills reads the fuel records of vehicles into a snapshot. A record of
// any other vehicle is an error.
func readFills(ctx context.Context, tx pgx.Tx, vehicles []Vehicle, loc *time.Location) (Snapshot, error) {
	snap := Snapshot{Vehicles: vehicles, SyncedCopies: make(map[int64]int, len(vehicles))}
	for _, vehicle := range vehicles {
		snap.SyncedCopies[vehicle.SourceID] = 0
	}
	rows, err := tx.Query(ctx, `SELECT id, vehicleid, data FROM app.gasrecords ORDER BY id`)
	if err != nil {
		return Snapshot{}, fmt.Errorf("read LubeLogger fuel records: %w", err)
	}
	var id, vehicleID int64
	var data []byte
	_, err = pgx.ForEachRow(rows, []any{&id, &vehicleID, &data}, func() error {
		copies, ok := snap.SyncedCopies[vehicleID]
		if !ok {
			return fmt.Errorf("LubeLogger fuel record %d belongs to vehicle %d, which does not exist", id, vehicleID)
		}
		fill, synced, err := parseFill(id, vehicleID, data, loc)
		if err != nil {
			return err
		}
		if synced {
			snap.SyncedCopies[vehicleID] = copies + 1
			return nil
		}
		snap.Fills = append(snap.Fills, fill)
		return nil
	})
	if err != nil {
		return Snapshot{}, fmt.Errorf("read LubeLogger fuel records: %w", err)
	}
	return snap, nil
}
