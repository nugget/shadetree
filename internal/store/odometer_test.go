package store

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/fuel"
	"github.com/nugget/shadetree/internal/vehicle"
)

func TestReadingHistory(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := dbtest.NewPool(t)
	var actor, key, car pgtype.UUID
	err := db.QueryRow(ctx, `WITH tech AS (INSERT INTO users(username) VALUES ('operator') RETURNING id)
		INSERT INTO vehicles(display_name,retired_on) VALUES ('Old','2026-01-02')
		RETURNING (SELECT id FROM tech),uuidv7(),id`).Scan(&actor, &key, &car)
	if err != nil {
		t.Fatal(err)
	}
	r := decode[vehicle.OdometerReading](t, `{"observed_on":"2026-01-01","reading":0,"unit":"mi"}`)
	r.VehicleID = car
	id, err := CreateReading(ctx, db, actor, key, r)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := CreateReading(ctx, db, actor, key, r); err != nil || again != id {
		t.Fatalf("retry: %v", err)
	}
	_, tag, err := OdometerReading(ctx, db, id)
	if err != nil {
		t.Fatal(err)
	}
	r.Unit = "km"
	if _, err := CreateReading(ctx, db, actor, key, r); !errors.Is(err, database.ErrKeyConflict) {
		t.Fatalf("changed input: %v", err)
	}
	if err := ReplaceReading(ctx, db, actor, id, tag, r); err != nil {
		t.Fatal(err)
	}
	if err := ReplaceReading(ctx, db, actor, id, tag, r); !errors.Is(err, ErrStaleRecord) {
		t.Fatalf("stale correction: %v", err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO odometer_readings(vehicle_id,observed_on,observed_at,reading,unit)
		SELECT $1,'2026-01-01','2026-01-01 00:00Z'::timestamptz + i * interval '1 second',i,'mi'
		FROM generate_series(1,$2::int) i`, car, HistoryPageSize); err != nil {
		t.Fatal(err)
	}
	first, next, err := ReadingHistory(ctx, db, car, 0)
	if err != nil || len(first) != HistoryPageSize || next == nil || *next != HistoryPageSize ||
		first[0].ObservedAt.Second() != HistoryPageSize || first[len(first)-1].ObservedAt.Second() != 1 {
		t.Fatalf("incorrect first page: %v", err)
	}
	last, next, err := ReadingHistory(ctx, db, car, *next)
	if err != nil || len(last) != 1 || next != nil || last[0].ID != id || last[0].Unit != "km" || last[0].Reading.Exp != -4 {
		t.Fatalf("expected corrected, untimed zero on last page: %v", err)
	}
}

func checkpointFixture(t *testing.T, db *pgxpool.Pool) (pgtype.UUID, pgtype.UUID, pgtype.UUID) {
	t.Helper()
	var actor, car, id pgtype.UUID
	err := db.QueryRow(t.Context(), `WITH tech AS (INSERT INTO users(username) VALUES ('operator') RETURNING id),
		car AS (INSERT INTO vehicles(display_name) VALUES ('Car') RETURNING id)
		INSERT INTO odometer_readings(vehicle_id,observed_on,reading,unit)
		SELECT id,'2026-01-01',123,'mi' FROM car RETURNING (SELECT id FROM tech),vehicle_id,id`).Scan(&actor, &car, &id)
	if err != nil {
		t.Fatal(err)
	}
	return actor, car, id
}

func TestConcurrentCheckpointAndReadingEdit(t *testing.T) {
	t.Parallel()
	db := dbtest.NewPool(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	actor, car, id := checkpointFixture(t, db)
	v, vehicleTag, err := VehicleProfile(ctx, db, car)
	if err != nil {
		t.Fatal(err)
	}
	r, readingTag, err := OdometerReading(ctx, db, id)
	if err != nil {
		t.Fatal(err)
	}
	v.OdometerInID = &id
	r.Unit = "km"

	// Queue the profile first and the reading edit second behind the
	// same vehicle lock. If the edit already holds the reading, releasing
	// the vehicle lets the profile complete the deadlock cycle.
	var wg sync.WaitGroup
	var profileErr, editErr error
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if _, _, err := profile(ctx, tx, car, true); err != nil {
			return err
		}
		wg.Go(func() { profileErr = ReplaceVehicle(ctx, db, actor, car, vehicleTag, v) })
		if err := waitForBlockedWrites(ctx, db, 1); err != nil {
			return err
		}
		wg.Go(func() { editErr = ReplaceReading(ctx, db, actor, id, readingTag, r) })
		return waitForBlockedWrites(ctx, db, 2)
	})
	wg.Wait()
	if err != nil || profileErr != nil || editErr != nil {
		t.Fatalf("vehicle lock: %v, checkpoint: %v, reading: %v", err, profileErr, editErr)
	}
	var ok bool
	err = db.QueryRow(ctx, `SELECT r.id=$2 AND r.unit='km' FROM vehicles v
		JOIN odometer_readings r ON r.id=v.odometer_in_id WHERE v.id=$1`, car, id).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("expected both changes to commit: %v", err)
	}
}

func TestReadingChangedWhileWaitingForVehicle(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, change string
		want         error
	}{
		{"withdrawn", `UPDATE odometer_readings SET deleted=now() WHERE id=$1`, ErrRecordNotFound},
		{"moved", `WITH dest AS (INSERT INTO vehicles(display_name) VALUES ('Other') RETURNING id)
			UPDATE odometer_readings SET vehicle_id=(SELECT id FROM dest) WHERE id=$1`, ErrStaleRecord},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := dbtest.NewPool(t)
			actor, car, id := checkpointFixture(t, db)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			r, tag, err := OdometerReading(ctx, db, id)
			if err != nil {
				t.Fatal(err)
			}
			r.Unit = "km"
			var wg sync.WaitGroup
			var editErr error
			err = database.Write(ctx, db, actor, func(tx pgx.Tx) error {
				if _, _, err := profile(ctx, tx, car, true); err != nil {
					return err
				}
				// Let the editor see the original vehicle, then change the
				// reading before the editor can lock that vehicle.
				wg.Go(func() { editErr = ReplaceReading(ctx, db, actor, id, tag, r) })
				if err := waitForBlockedWrites(ctx, db, 1); err != nil {
					return err
				}
				_, err := tx.Exec(ctx, tc.change, id)
				return err
			})
			wg.Wait()
			if err != nil || !errors.Is(editErr, tc.want) {
				t.Fatalf("concurrent change: %v, edit: %v, want %v", err, editErr, tc.want)
			}
		})
	}
}

// Each test has its own database. Observe the lock queue from a separate
// connection so each poll sees fresh activity.
func waitForBlockedWrites(ctx context.Context, db *pgxpool.Pool, count int) error {
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		var ready bool
		err := db.QueryRow(ctx, `SELECT count(*)=$1 FROM pg_stat_activity
			WHERE datname=current_database() AND backend_type='client backend' AND cardinality(pg_blocking_pids(pid))>0`, count).Scan(&ready)
		if err != nil || ready {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func TestEditWhileMovingHistory(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"reading", "fill"} {
		t.Run(kind, func(t *testing.T) {
			db := dbtest.NewPool(t)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			actor, car, id := checkpointFixture(t, db)
			change := `UPDATE odometer_readings SET vehicle_id=$1 WHERE id=$2`
			r, tag, err := OdometerReading(ctx, db, id)
			if err != nil {
				t.Fatal(err)
			}
			edit := func() error { return ReplaceReading(ctx, db, actor, id, tag, r) }
			if kind == "fill" {
				err := db.QueryRow(ctx, `INSERT INTO fuel_fills(vehicle_id,filled_on,volume,volume_unit)
					VALUES ($1,'2026-01-01',10,'L') RETURNING id`, car).Scan(&id)
				if err != nil {
					t.Fatal(err)
				}
				f, version, err := FuelFill(ctx, db, id)
				if err != nil {
					t.Fatal(err)
				}
				change = `UPDATE fuel_fills SET vehicle_id=$1 WHERE id=$2`
				edit = func() error { return ReplaceFill(ctx, db, actor, id, version, fuel.Replacement{Fill: f}) }
			}
			var dest pgtype.UUID
			if err := db.QueryRow(ctx, `INSERT INTO vehicles(display_name) VALUES ('Other') RETURNING id`).Scan(&dest); err != nil {
				t.Fatal(err)
			}
			var wg sync.WaitGroup
			var editErr error
			err = database.Write(ctx, db, actor, func(tx pgx.Tx) error {
				if _, err := tx.Exec(ctx, change, dest, id); err != nil {
					return err
				}
				wg.Go(func() { editErr = edit() })
				return waitForBlockedWrites(ctx, db, 1)
			})
			wg.Wait()
			if err != nil || !errors.Is(editErr, ErrStaleRecord) {
				t.Fatalf("move: %v, concurrent edit: %v, want stale record", err, editErr)
			}
		})
	}
}
