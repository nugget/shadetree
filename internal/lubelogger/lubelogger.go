// Package lubelogger imports vehicles and directly entered fuel records from a
// database restored from a LubeLogger PostgreSQL dump.
//
// An import has two steps, each in its own transaction on its own database.
// [Read] takes a consistent, read-only [Snapshot] of the LubeLogger database
// and converts its rows to Shadetree's columns, refusing records Shadetree
// cannot represent. [Import] then upserts the snapshot's vehicles into the
// Shadetree database, replaces every fill an earlier run imported with the
// snapshot's fills, and returns a [Report] of the result, which [Report.Write]
// prints for reconciling against LubeLogger. This package does not check that
// the two databases are distinct or migrate the Shadetree schema; the caller
// does both before calling Import.
//
// LubeLogger values are read as miles, US gallons, and dollars, the units it
// was used with. Fuel records whose notes end with the text the Road Trip sync
// tool appends are copies of Road Trip fills; they are skipped and counted per
// vehicle, since Road Trip's own export is the source for those fills. Tags,
// attachments, and other LubeLogger record types are not imported.
//
// Every row Import writes has an import_source naming its LubeLogger table
// and ID, such as lubelogger:vehicles:3 or lubelogger:gasrecords:42. Rows with
// any other import_source, or none, are never touched.
package lubelogger

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nugget/shadetree/internal/database"
)

// Snapshot is what one import reads from LubeLogger, already converted to
// Shadetree's columns. [Read] produces it and [Import] consumes it; it holds no
// database resources.
//
// The zero Snapshot is valid input to Import, which then deletes every
// LubeLogger fill imported earlier and imports nothing in their place.
type Snapshot struct {
	// Vehicles are in LubeLogger ID order.
	Vehicles []Vehicle
	// Fills are the directly entered fuel records, in LubeLogger ID order.
	// Each one's VehicleSourceID is the SourceID of an entry in Vehicles.
	Fills []Fill
	// SyncedCopies counts, by LubeLogger vehicle ID, the fuel records skipped
	// as copies made by the Road Trip sync tool. Each key is the SourceID of
	// an entry in Vehicles. Read gives every vehicle in Vehicles an entry,
	// zero when it has no copies.
	SyncedCopies map[int64]int
}

// beginner is the one method [Read] and [Import] need from a database, so
// either a *pgxpool.Pool or a *pgx.Conn can be passed.
type beginner interface {
	BeginTx(ctx context.Context, opts pgx.TxOptions) (pgx.Tx, error)
}

// Read reads every vehicle and fuel record from the LubeLogger tables
// app.vehicles and app.gasrecords in db, typically a pool from
// [github.com/nugget/shadetree/internal/database.OpenReadOnly]; a *[pgx.Conn]
// also works. It reads in one repeatable-read, read-only transaction, so the
// [Snapshot] is consistent even if the source changes meanwhile, and it never
// writes. loc is the garage timezone. LubeLogger stores each fuel record's
// date as a zoneless midnight timestamp, which Read takes as wall-clock time
// in loc (see [Fill.FilledAt]).
//
// Read returns no partial snapshot. It fails when loc is nil, ctx ends, the
// transaction cannot begin or commit, a query fails, or any record cannot be
// imported: JSON that does not decode into the expected fields, an electric
// or hour-metered vehicle, a model year that is not a whole number or is
// outside 1886 to 2100, a fuel record of a vehicle that does not exist, or a
// directly entered fuel record whose date is not a zoneless midnight
// timestamp such as 2024-03-05T00:00:00, whose mileage, volume, or cost is
// missing, too large, or not a plain non-negative decimal, or whose volume
// rounds to zero at four places. A synced copy is recognized from its
// notes as soon as its JSON decodes, before its date and numbers are checked,
// so an otherwise invalid copy is still skipped; a copy of a vehicle that does
// not exist is still an error. Errors about a record name its LubeLogger ID,
// never its VIN or plate. Errors begin with "read LubeLogger" and wrap their
// cause; there are no sentinel errors. A failure to connect is reported by
// its cause alone, as [github.com/nugget/shadetree/internal/database.Redact]
// does, so the error text never repeats the connection string's user,
// database, or hosts.
func Read(ctx context.Context, db beginner, loc *time.Location) (Snapshot, error) {
	if loc == nil {
		return Snapshot{}, errors.New("read LubeLogger: garage timezone is nil")
	}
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
		// Only beginning the transaction can open a connection, so redacting
		// here covers every connection failure Read can see.
		return Snapshot{}, fmt.Errorf("read LubeLogger: %w", database.Redact(err))
	}
	return snap, nil
}

func readVehicles(ctx context.Context, tx pgx.Tx) ([]Vehicle, error) {
	rows, err := tx.Query(ctx, `SELECT id, data FROM app.vehicles ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("vehicles: %w", err)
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
		return nil, fmt.Errorf("vehicles: %w", err)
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
		return Snapshot{}, fmt.Errorf("fuel records: %w", err)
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
		return Snapshot{}, fmt.Errorf("fuel records: %w", err)
	}
	return snap, nil
}
