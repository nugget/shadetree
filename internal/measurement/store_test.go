package measurement

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed testdata/claim-api-write.sql
var claim string

//go:embed testdata/replay-api-write.sql
var replay string

// Exercise one proposed write transaction without exposing an API or
// accepting credentials. The test supplies the authenticated account.
func submit(ctx context.Context, conn *pgxpool.Pool, actor, key pgtype.UUID, s Set) (pgtype.UUID, error) {
	var id pgtype.UUID
	if !s.VehicleID.Valid || !s.ObservedOn.Valid || s.ObservedOn.InfinityModifier != pgtype.Finite || len(s.Readings) == 0 {
		return id, errors.New("vehicle, day and readings required")
	}
	encoded, err := json.Marshal(s)
	if err != nil {
		return id, fmt.Errorf("encode input: %w", err)
	}
	digest := sha256.Sum256(append([]byte("POST /api/v1/measurement-sets\n"), encoded...))
	err = pgx.BeginTxFunc(ctx, conn, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT set_config('shadetree.user_id',$1,true)", actor.String()); err != nil {
			return fmt.Errorf("set actor: %w", err)
		}
		err := tx.QueryRow(ctx, claim, key, digest[:]).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			if err := tx.QueryRow(ctx, replay, key, digest[:]).Scan(&id); err != nil {
				return fmt.Errorf("retry: %w", err)
			}
			if !id.Valid {
				return errors.New("different input with the same key")
			}
			return nil
		}
		if err != nil {
			return fmt.Errorf("claim: %w", err)
		}
		_, err = tx.Exec(ctx, `INSERT INTO measurement_sets
   (id,vehicle_id,observed_on,observed_at,time_zone,odometer_reading_id,event_id,work_record_id,squawk_id,notes)
   VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, id, s.VehicleID, s.ObservedOn, s.ObservedAt, s.TimeZone, s.OdometerReadingID, s.EventID, s.WorkRecordID, s.SquawkID, s.Notes)
		if err != nil {
			return fmt.Errorf("insert set: %w", err)
		}
		kinds := make(map[pgtype.UUID]string)
		for i, r := range s.Readings {
			kind, ok := kinds[r.MetricID]
			if !ok {
				if err := tx.QueryRow(ctx, "SELECT result_kind FROM metrics WHERE id=$1 AND deleted IS NULL", r.MetricID).Scan(&kind); err != nil {
					return fmt.Errorf("metric %d: %w", i, err)
				}
				kinds[r.MetricID] = kind
			}
			if err := r.ValidateResult(kind); err != nil {
				return fmt.Errorf("reading %d: %w", i, err)
			}
			_, err = tx.Exec(ctx, `INSERT INTO measurements
    (measurement_set_id,metric_id,position,point,tire_id,value,unit,qualifier,boolean_value,notes)
    VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, id, r.MetricID, r.Position, r.Point, r.TireID, r.Value, r.Unit, r.Qualifier, r.BooleanValue, r.Notes)
			if err != nil {
				return fmt.Errorf("insert reading %d: %w", i, err)
			}
		}
		return nil
	})
	if err != nil {
		return pgtype.UUID{}, err
	}
	return id, nil
}

func loadSet(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (Set, error) {
	var s Set
	err := db.QueryRow(ctx, `SELECT vehicle_id,observed_on,observed_at,time_zone,odometer_reading_id,event_id,work_record_id,squawk_id,notes
 FROM measurement_sets s WHERE id=$1 AND deleted IS NULL
 AND EXISTS (SELECT FROM vehicles v WHERE v.id=s.vehicle_id AND v.deleted IS NULL)`, id).Scan(&s.VehicleID, &s.ObservedOn, &s.ObservedAt, &s.TimeZone, &s.OdometerReadingID, &s.EventID, &s.WorkRecordID, &s.SquawkID, &s.Notes)
	if err != nil {
		return Set{}, fmt.Errorf("read set: %w", err)
	}
	// The pgx binary numeric decoder drops the scale of zero. Ask for the
	// textual wire representation only for numeric, still scanning into Numeric.
	formats := pgx.QueryResultFormatsByOID{pgtype.NumericOID: pgx.TextFormatCode}
	rows, err := db.Query(ctx, `SELECT metric_id,position,point,tire_id,value,unit,qualifier,boolean_value,notes
  FROM measurements WHERE measurement_set_id=$1 AND deleted IS NULL ORDER BY id`, formats, id)
	if err != nil {
		return Set{}, fmt.Errorf("query results: %w", err)
	}
	s.Readings, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Reading])
	if err != nil {
		return Set{}, fmt.Errorf("decode results: %w", err)
	}
	return s, nil
}
