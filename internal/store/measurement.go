package store

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/measurement"
	"github.com/nugget/shadetree/internal/media"
	"github.com/nugget/shadetree/internal/validation"
	"github.com/nugget/shadetree/internal/vehicle"
)

// MaxMeasurementSetBytes bounds a full replacement, including all reading IDs.
// Every saved set must fit so a client can PUT the individual GET response.
const MaxMeasurementSetBytes = 128 << 10

// MeasurementEntry identifies a complete observation in vehicle history.
type MeasurementEntry struct {
	ID pgtype.UUID `json:"id"`
	measurement.Set
}

const visibleSets = ` FROM public.measurement_sets s JOIN public.vehicles v ON v.id=s.vehicle_id
    WHERE s.deleted IS NULL AND v.deleted IS NULL`

// Read the entire observation from one snapshot. Aggregating the generated
// projection as JSON preserves decimal scale (including zero) and avoids
// projecting audit columns. UUID order keeps versions stable across edits.
const setColumns = observationColumns + `,
    (SELECT json_agg(r ORDER BY r.id) FROM (
        SELECT m.id,` + resultColumns + ` FROM public.measurements m
        WHERE m.measurement_set_id=s.id AND m.deleted IS NULL
    ) r)`

const setByID = "SELECT " + setColumns + visibleSets + " AND s.id=$1"

func setDest(s *measurement.Set) []any {
	return append(observationDest(&s.Observation), &s.Readings)
}

const measurementOrder = " ORDER BY s.observed_on DESC,s.observed_at DESC NULLS LAST,s.id DESC LIMIT $2 OFFSET $3"

func scanMeasurement(row pgx.CollectableRow) (MeasurementEntry, error) {
	var entry MeasurementEntry
	err := row.Scan(append([]any{&entry.ID}, setDest(&entry.Set)...)...)
	return entry, err
}

// MeasurementHistory lists up to [HistoryPageSize] observations in descending
// local day, instant and ID order. A nil next offset marks the last page.
func MeasurementHistory(ctx context.Context, db *pgxpool.Pool, vehicleID pgtype.UUID, offset int) ([]MeasurementEntry, *int, error) {
	const query = "SELECT s.id," + setColumns + visibleSets + " AND s.vehicle_id=$1" + measurementOrder
	return historyPage(ctx, db, vehicleID, offset, query, scanMeasurement)
}

// TireMeasurements lists complete observations with at least one retained
// reading for this tire, including checks in storage. Follow the returned
// offset for older observations in [MeasurementHistory] order.
func TireMeasurements(ctx context.Context, db *pgxpool.Pool, tireID pgtype.UUID, offset int) ([]MeasurementEntry, *int, error) {
	const query = "SELECT s.id," + setColumns + visibleSets + ` AND EXISTS (
     SELECT FROM public.measurements r JOIN public.tires t ON t.id=r.tire_id
     WHERE r.tire_id=$1 AND r.measurement_set_id=s.id AND r.deleted IS NULL AND t.deleted IS NULL
 )` + measurementOrder
	return historyPageFor(ctx, db, tireID, offset, query, "SELECT 1 FROM public.tires WHERE id=$1 AND deleted IS NULL", scanMeasurement)
}

// MeasurementSet returns an observation with stable result IDs and a version
// covering its context and all visible readings.
func MeasurementSet(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (measurement.Set, string, error) {
	return observation(ctx, db, id, false)
}

func observation(ctx context.Context, db rowReader, id pgtype.UUID, lock bool) (measurement.Set, string, error) {
	query := setByID
	if lock {
		// Wait for any earlier edit before taking the snapshot of its readings.
		var found int
		if err := db.QueryRow(ctx, "SELECT 1 FROM public.measurement_sets WHERE id=$1 AND deleted IS NULL FOR NO KEY UPDATE", id).Scan(&found); err != nil {
			return measurement.Set{}, "", recordError(err)
		}
		query += " FOR SHARE OF v"
	}
	var s measurement.Set
	if err := db.QueryRow(ctx, query, id).Scan(setDest(&s)...); err != nil {
		return measurement.Set{}, "", recordError(err)
	}
	version, err := recordVersion(id, s)
	return s, version, err
}

// CreateMeasurementSet saves an observation, all results, an optional new
// odometer reading and an optional evidence link with one retry receipt.
// Replaying the same input and key returns the original set ID. Read
// [MeasurementSet] for the assigned reading IDs.
func CreateMeasurementSet(ctx context.Context, db *pgxpool.Pool, actor, key pgtype.UUID, input measurement.NewSet) (pgtype.UUID, error) {
	if err := input.Validate(); err != nil {
		return pgtype.UUID{}, err
	}
	return database.CreateRecord(ctx, db, actor, key, "POST /api/v1/measurement-sets", input, func(tx pgx.Tx, id pgtype.UUID) error {
		if err := lockVehicle(ctx, tx, input.VehicleID); err != nil {
			return err
		}
		if err := saveSet(ctx, tx, id, measurement.Set{}, input.Set, input.Odometer, observationInsert); err != nil {
			return err
		}
		if input.MediaID == nil {
			return nil
		}
		link := media.HistoryAttachment{MediaID: *input.MediaID, MeasurementSetID: &id}
		return insertAttachment(ctx, tx, pgtype.UUID{}, link)
	})
}

// ReplaceMeasurementSet corrects an observation at the version from [MeasurementSet].
// Include each visible reading ID once. Omit the ID only to append a result.
// Removing a reading requires [WithdrawMeasurement].
func ReplaceMeasurementSet(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, s measurement.Set) error {
	if err := s.Validate(); err != nil {
		return err
	}
	return changeSet(ctx, db, actor, id, version, func(tx pgx.Tx, old measurement.Set) error {
		if s.VehicleID != old.VehicleID {
			return validation.Error("use PATCH to change vehicle_id")
		}
		return saveSet(ctx, tx, id, old, s, nil, observationUpdate)
	})
}

func changeSet(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, change func(pgx.Tx, measurement.Set) error) error {
	return database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		old, current, err := observation(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if current != version {
			return ErrStaleRecord
		}
		return change(tx, old)
	})
}

func saveSet(ctx context.Context, tx pgx.Tx, id pgtype.UUID, old, s measurement.Set, meter *measurement.Meter, query string) error {
	if err := checkActualDays(ctx, tx, actualDay{"observed_on", &s.ObservedOn}); err != nil {
		return err
	}
	s.TimeZone = sourceZone(s.ObservedAt, s.TimeZone)
	if meter != nil {
		if s.OdometerReadingID != nil {
			return validation.Error("supply either odometer or odometer_reading_id")
		}
		origin := "observed"
		r := vehicle.OdometerReading{VehicleID: s.VehicleID, ObservedOn: s.ObservedOn, ObservedAt: s.ObservedAt,
			TimeZone: s.TimeZone, Reading: meter.Reading, Unit: meter.Unit, Origin: &origin}
		if err := r.ValidateFields(); err != nil {
			return err
		}
		readingID, err := insertReading(ctx, tx, pgtype.UUID{}, r)
		if err != nil {
			return err
		}
		s.OdometerReadingID = &readingID
	} else if err := checkReadingLink(ctx, tx, s.VehicleID, old.OdometerReadingID, s.OdometerReadingID, "odometer_reading_id"); err != nil {
		return err
	}
	if err := checkEventLink(ctx, tx, s.VehicleID, old.EventID, s.EventID); err != nil {
		return err
	}
	if s.WorkRecordID != nil && !sameID(old.WorkRecordID, s.WorkRecordID) {
		if err := requireLink(tx.QueryRow(ctx, "SELECT 1 FROM public.work_records WHERE id=$1 AND vehicle_id=$2 AND deleted IS NULL FOR SHARE",
			s.WorkRecordID, s.VehicleID), "work_record_id must identify a retained visit on this vehicle"); err != nil {
			return err
		}
	}
	if s.SquawkID != nil && !sameID(old.SquawkID, s.SquawkID) {
		if err := requireLink(tx.QueryRow(ctx, "SELECT 1 FROM public.squawks WHERE id=$1 AND vehicle_id=$2 AND deleted IS NULL FOR SHARE",
			s.SquawkID, s.VehicleID), "squawk_id must identify a retained squawk on this vehicle"); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, query, observationArgs(id, s.Observation)...); err != nil {
		return recordError(err)
	}
	if err := saveResults(ctx, tx, id, old.Readings, s.Readings); err != nil {
		return err
	}
	return checkSetSize(ctx, tx, id)
}

// Measure the same projection as GET before committing. Generated IDs,
// source offsets and JSON escaping can expand even a small request.
func checkSetSize(ctx context.Context, tx pgx.Tx, id pgtype.UUID) error {
	var saved measurement.Set
	if err := tx.QueryRow(ctx, setByID, id).Scan(setDest(&saved)...); err != nil {
		return recordError(err)
	}
	return checkReplacementSize(saved, MaxMeasurementSetBytes,
		"the complete measurement set including reading IDs must fit in 128 KiB")
}

func saveResults(ctx context.Context, tx pgx.Tx, setID pgtype.UUID, old, next []measurement.Reading) error {
	remaining := make(map[pgtype.UUID]measurement.Result, len(old))
	for _, r := range old {
		remaining[*r.ID] = r.Result
		if r.DEFReport == nil {
			continue
		}
		// A correction may move the DEF report to another reading. Clear
		// the former designation first, preserving the order of new rows.
		i := slices.IndexFunc(next, func(n measurement.Reading) bool { return sameID(r.ID, n.ID) })
		if i < 0 {
			return validation.Error("include the existing DEF reading with its ID or withdraw it first")
		}
		if i > 0 && next[i].DEFReport == nil {
			first := next[i]
			next = slices.Clone(next)
			copy(next[1:], next[:i])
			next[0] = first
		}
	}
	type definition struct {
		kind     string
		inactive bool
	}
	metrics := make(map[pgtype.UUID]definition)
	for _, r := range next {
		var previous measurement.Result
		query, key := resultInsert, setID
		if r.ID != nil {
			var ok bool
			previous, ok = remaining[*r.ID]
			if !ok {
				return validation.Error("use each existing reading ID once and omit IDs for new readings")
			}
			delete(remaining, *r.ID)
			query, key = resultUpdate, *r.ID
		}
		def, ok := metrics[r.MetricID]
		if !ok {
			err := tx.QueryRow(ctx, "SELECT result_kind,deleted IS NOT NULL FROM public.metrics WHERE id=$1 FOR SHARE", r.MetricID).Scan(&def.kind, &def.inactive)
			if err != nil {
				return linkError(err, "unknown metric_id")
			}
			metrics[r.MetricID] = def
		}
		if def.inactive && previous.MetricID != r.MetricID {
			return validation.Error("metric_id must identify an active metric for a new result")
		}
		if err := r.ValidateResult(def.kind); err != nil {
			return err
		}
		if r.TireID != nil && !sameID(previous.TireID, r.TireID) {
			if err := requireLink(tx.QueryRow(ctx, "SELECT 1 FROM public.tires WHERE id=$1 AND deleted IS NULL FOR SHARE", r.TireID),
				"tire_id must identify an available tire"); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, query, resultArgs(key, r.Result)...); err != nil {
			return recordError(err)
		}
	}
	if len(remaining) != 0 {
		return validation.Error("include every existing reading with its ID or withdraw the unwanted result first")
	}
	return nil
}

// ReassignMeasurementSet moves a standalone observation and its evidence
// to a different vehicle. Unlink vehicle-specific context before moving it.
func ReassignMeasurementSet(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, move vehicle.Reassignment) error {
	return changeSet(ctx, db, actor, id, version, func(tx pgx.Tx, old measurement.Set) error {
		if old.OdometerReadingID != nil || old.SquawkID != nil || old.WorkRecordID != nil || old.EventID != nil {
			return validation.Error("unlink the odometer reading, event, visit and squawk before changing vehicles")
		}
		if err := lockDestination(ctx, tx, old.VehicleID, move.VehicleID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, "UPDATE public.measurement_sets SET vehicle_id=$1 WHERE id=$2", move.VehicleID, id)
		return moveResult(tag, err)
	})
}

// WithdrawMeasurementSet hides a whole observation, its readings and the
// associated uses of originals at the version from [MeasurementSet].
func WithdrawMeasurementSet(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string) error {
	return withdraw(ctx, db, actor, id, version, observation, "UPDATE public.measurement_sets SET deleted=now() WHERE id=$1")
}

// WithdrawMeasurement hides one result at its set's current version.
// To remove the last result, withdraw the whole observation instead.
func WithdrawMeasurement(ctx context.Context, db *pgxpool.Pool, actor, id, readingID pgtype.UUID, version string) error {
	return changeSet(ctx, db, actor, id, version, func(tx pgx.Tx, old measurement.Set) error {
		tag, err := tx.Exec(ctx, "UPDATE public.measurements SET deleted=now() WHERE id=$1 AND measurement_set_id=$2 AND deleted IS NULL", readingID, id)
		if err != nil {
			return recordError(err)
		}
		if tag.RowsAffected() == 0 {
			return ErrRecordNotFound
		}
		if len(old.Readings) == 1 {
			return validation.Error("withdraw the whole observation to remove its last reading")
		}
		return nil
	})
}
