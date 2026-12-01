package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/nugget/shadetree/internal/database"
)

// Vehicle enumerations and limits, which Go validates rather than the
// database.
var (
	distanceUnits = []string{"mi", "km"}
	volumeUnits   = []string{"us_gal", "l"}
)

const (
	// latestModelYear catches a mistyped year, such as 20224, while leaving
	// room for vehicles on order.
	latestModelYear = 2100
	// maxVIN is the length of a VIN since 1981; older ones are shorter.
	maxVIN = 17
	// vinLockID is the transaction-level advisory lock key that makes VIN
	// checks take turns, so two writes can't both find a VIN free and then
	// both save it. Its bytes spell "vehicVIN".
	vinLockID int64 = 0x766568696356494e
)

// VehicleInput is a vehicle as a client writes it. The zero value of a field
// means unrecorded, except as noted.
type VehicleInput struct {
	// Name is required. It, Make, Model, and Plate are trimmed of
	// surrounding white space and hold at most 500 characters with no
	// control characters. Plate is then upper-cased.
	Name  string
	Make  string
	Model string
	Plate string
	// ModelYear, when not nil, is from 1900 to 2100.
	ModelYear *int
	// VIN is trimmed and upper-cased, and must then be at most 17 letters
	// and digits. No other vehicle that has not been deleted may have it, in
	// any case.
	VIN string
	// DistanceUnit, "mi" or "km", and VolumeUnit, "us_gal" or "l", are
	// required. Changing one changes how the vehicle's existing readings and
	// volumes read; nothing is converted.
	DistanceUnit string
	VolumeUnit   string
	// InServiceOn, AcquiredOn, and RetiredOn are YYYY-MM-DD dates from 1900
	// on, or empty. RetiredOn must not be before AcquiredOn.
	InServiceOn string
	AcquiredOn  string
	RetiredOn   string
	// AcquiredOdometer, when not nil, is from 0 to 2147483647.
	AcquiredOdometer *int64
	// Details must be a JSON object, or empty for {}, that PostgreSQL can
	// store, as [WorkRecordInput.Details] must.
	Details json.RawMessage
	// Notes hold at most 20000 characters and may contain line breaks and
	// tabs.
	Notes string
}

// CreateVehicle validates in and saves it as a new vehicle, with actor as the
// user who created it, and records a "vehicle_created" event. An actor of 0
// records no user. It returns the vehicle as saved. Invalid input, including
// a VIN that another vehicle has, returns a *[ValidationError] and changes
// nothing.
func (s *Store) CreateVehicle(ctx context.Context, actor int64, in VehicleInput) (Vehicle, error) {
	if err := in.normalize(); err != nil {
		return Vehicle{}, err
	}
	var created Vehicle
	err := s.inTx(ctx, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if err := requireUniqueVIN(ctx, tx, in.VIN, 0); err != nil {
			return err
		}
		if err := checkDetails(ctx, tx, in.Details); err != nil {
			return err
		}
		var id int64
		if err := tx.QueryRow(ctx, `INSERT INTO vehicles (name, model_year, make, model, vin, plate, distance_unit,
				volume_unit, in_service_on, acquired_on, acquired_odometer, retired_on, details, notes, created_by, updated_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NULLIF($9, '')::date, NULLIF($10, '')::date, $11,
				NULLIF($12, '')::date, $13::jsonb, $14, NULLIF($15::bigint, 0), NULLIF($15::bigint, 0))
			RETURNING id`, in.Name, in.ModelYear, in.Make, in.Model, in.VIN, in.Plate, in.DistanceUnit, in.VolumeUnit,
			in.InServiceOn, in.AcquiredOn, in.AcquiredOdometer, in.RetiredOn, string(in.Details), in.Notes,
			actor).Scan(&id); err != nil {
			return fmt.Errorf("create vehicle: %w", database.Redact(err))
		}
		after, err := readVehicle(ctx, tx, id)
		if err != nil {
			return fmt.Errorf("read vehicle %d: %w", id, err)
		}
		created = after
		return writeEvent(ctx, tx, actor, "vehicles", id, "vehicle_created", nil, after)
	})
	if err != nil {
		return Vehicle{}, err
	}
	return created, nil
}

// ReplaceVehicle validates in and makes it the whole of vehicle id, with
// actor as the user who changed it, and records a "vehicle_updated" event
// holding the vehicle before and after. An actor of 0 records no user. It
// returns the vehicle as saved. It returns [ErrNotFound] for a vehicle that
// does not exist or has been deleted, [ErrReadOnly] for an imported one, and
// a *[ValidationError] for invalid input; each changes nothing.
func (s *Store) ReplaceVehicle(ctx context.Context, actor, id int64, in VehicleInput) (Vehicle, error) {
	if err := in.normalize(); err != nil {
		return Vehicle{}, err
	}
	var replaced Vehicle
	err := s.inTx(ctx, pgx.TxOptions{}, func(tx pgx.Tx) error {
		before, err := lockVehicle(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := requireUniqueVIN(ctx, tx, in.VIN, id); err != nil {
			return err
		}
		if err := checkDetails(ctx, tx, in.Details); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE vehicles SET name = $2, model_year = $3, make = $4, model = $5, vin = $6,
				plate = $7, distance_unit = $8, volume_unit = $9, in_service_on = NULLIF($10, '')::date,
				acquired_on = NULLIF($11, '')::date, acquired_odometer = $12, retired_on = NULLIF($13, '')::date,
				details = $14::jsonb, notes = $15, updated_by = NULLIF($16::bigint, 0), updated_at = now()
			WHERE id = $1`, id, in.Name, in.ModelYear, in.Make, in.Model, in.VIN, in.Plate, in.DistanceUnit,
			in.VolumeUnit, in.InServiceOn, in.AcquiredOn, in.AcquiredOdometer, in.RetiredOn, string(in.Details),
			in.Notes, actor); err != nil {
			return fmt.Errorf("update vehicle %d: %w", id, database.Redact(err))
		}
		after, err := readVehicle(ctx, tx, id)
		if err != nil {
			return fmt.Errorf("read vehicle %d: %w", id, err)
		}
		replaced = after
		return writeEvent(ctx, tx, actor, "vehicles", id, "vehicle_updated", before, after)
	})
	if err != nil {
		return Vehicle{}, err
	}
	return replaced, nil
}

// DeleteVehicle marks vehicle id deleted, with actor as the user who deleted
// it, and records a "vehicle_deleted" event holding the vehicle as it was. An
// actor of 0 records no user. The row stays in the database, and so do the
// vehicle's fuel logs and work records. It returns [ErrNotFound] for a
// vehicle that does not exist or is already deleted, and [ErrReadOnly] for an
// imported one; each changes nothing.
func (s *Store) DeleteVehicle(ctx context.Context, actor, id int64) error {
	return s.inTx(ctx, pgx.TxOptions{}, func(tx pgx.Tx) error {
		before, err := lockVehicle(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE vehicles SET deleted_at = now(), updated_at = now(),
				updated_by = NULLIF($2::bigint, 0) WHERE id = $1`, id, actor); err != nil {
			return fmt.Errorf("delete vehicle %d: %w", id, database.Redact(err))
		}
		return writeEvent(ctx, tx, actor, "vehicles", id, "vehicle_deleted", before, nil)
	})
}

// lockVehicle locks vehicle id for the rest of tx and returns it as it is
// now. It returns [ErrNotFound] for a vehicle that does not exist or has been
// deleted, and [ErrReadOnly] for an imported one.
func lockVehicle(ctx context.Context, tx pgx.Tx, id int64) (Vehicle, error) {
	var imported bool
	err := tx.QueryRow(ctx, `SELECT import_source IS NOT NULL FROM vehicles
		WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`, id).Scan(&imported)
	if errors.Is(err, pgx.ErrNoRows) {
		return Vehicle{}, ErrNotFound
	}
	if err != nil {
		return Vehicle{}, fmt.Errorf("lock vehicle %d: %w", id, database.Redact(err))
	}
	if imported {
		return Vehicle{}, ErrReadOnly
	}
	vehicle, err := readVehicle(ctx, tx, id)
	if err != nil {
		return Vehicle{}, fmt.Errorf("read vehicle %d: %w", id, err)
	}
	return vehicle, nil
}

// requireUniqueVIN returns a *ValidationError when vin, which is upper case,
// is not empty and a vehicle other than except that has not been deleted has
// it in any case. Importers keep a VIN's case, so the stored one is
// upper-cased to compare. It first takes the VIN lock until tx ends: a
// concurrent write waits for this one to finish, and its own check then sees
// what this one saved.
func requireUniqueVIN(ctx context.Context, tx pgx.Tx, vin string, except int64) error {
	if vin == "" {
		return nil
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, vinLockID); err != nil {
		return fmt.Errorf("lock VINs: %w", database.Redact(err))
	}
	var taken bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM vehicles
			WHERE upper(vin) = $1 AND id <> $2 AND deleted_at IS NULL)`, vin, except).Scan(&taken); err != nil {
		return fmt.Errorf("check VIN: %w", database.Redact(err))
	}
	if taken {
		return &ValidationError{Field: "vin", Problem: "another vehicle has it"}
	}
	return nil
}

// normalize trims and upper-cases in's text as [VehicleInput] describes, and
// checks every rule there except that its VIN is unique. It returns the first
// problem as a *ValidationError.
func (in *VehicleInput) normalize() error {
	for _, f := range []struct {
		name string
		text *string
	}{{"name", &in.Name}, {"make", &in.Make}, {"model", &in.Model}, {"plate", &in.Plate}} {
		if err := checkShortText(f.name, f.text); err != nil {
			return err
		}
	}
	if in.Name == "" {
		return &ValidationError{Field: "name", Problem: "is required"}
	}
	in.Plate = strings.ToUpper(in.Plate)
	if in.ModelYear != nil && (*in.ModelYear < earliestYear || *in.ModelYear > latestModelYear) {
		return &ValidationError{Field: "model_year", Problem: fmt.Sprintf("must be from %d to %d", earliestYear, latestModelYear)}
	}
	in.VIN = strings.ToUpper(strings.TrimSpace(in.VIN))
	if len(in.VIN) > maxVIN || strings.ContainsFunc(in.VIN, func(r rune) bool { return (r < 'A' || r > 'Z') && (r < '0' || r > '9') }) {
		return &ValidationError{Field: "vin", Problem: fmt.Sprintf("must be at most %d letters and digits", maxVIN)}
	}
	if !slices.Contains(distanceUnits, in.DistanceUnit) {
		return &ValidationError{Field: "distance_unit", Problem: "must be one of " + strings.Join(distanceUnits, ", ")}
	}
	if !slices.Contains(volumeUnits, in.VolumeUnit) {
		return &ValidationError{Field: "volume_unit", Problem: "must be one of " + strings.Join(volumeUnits, ", ")}
	}
	for _, f := range []struct{ name, text string }{
		{"in_service_on", in.InServiceOn}, {"acquired_on", in.AcquiredOn}, {"retired_on", in.RetiredOn},
	} {
		if err := checkDate(f.name, f.text); err != nil {
			return err
		}
	}
	// Valid YYYY-MM-DD dates sort as text does.
	if in.AcquiredOn != "" && in.RetiredOn != "" && in.RetiredOn < in.AcquiredOn {
		return &ValidationError{Field: "retired_on", Problem: "must not be before acquired_on"}
	}
	if in.AcquiredOdometer != nil && (*in.AcquiredOdometer < 0 || *in.AcquiredOdometer > math.MaxInt32) {
		return &ValidationError{Field: "acquired_odometer", Problem: fmt.Sprintf("must be from 0 to %d", math.MaxInt32)}
	}
	if err := checkNotes(in.Notes); err != nil {
		return err
	}
	return normalizeDetails(&in.Details)
}
