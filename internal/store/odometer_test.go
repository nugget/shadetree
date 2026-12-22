package store

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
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
