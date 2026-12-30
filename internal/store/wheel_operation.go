package store

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/validation"
	"github.com/nugget/shadetree/internal/vehicle"
	"github.com/nugget/shadetree/internal/wheel"
)

// ChangeEquipment applies a group of changes at the version returned by
// [VehicleEquipment]. Repeating the same request and key confirms the first
// transaction even after a later change. A failed operation leaves no parts,
// readings or open installations behind.
func ChangeEquipment(ctx context.Context, db *pgxpool.Pool, actor, key, id pgtype.UUID, version string, op wheel.Operation) error {
	if err := op.Validate(); err != nil {
		return err
	}
	input := struct {
		Vehicle   pgtype.UUID
		Version   string
		Operation wheel.Operation
	}{id, version, op}
	_, err := database.CreateRecord(ctx, db, actor, key, "POST /api/v1/vehicles/{id}/wheel-equipment", input, func(tx pgx.Tx, receipt pgtype.UUID) error {
		if err := lockWheelHistory(ctx, tx); err != nil {
			return err
		}
		var found int
		if err := tx.QueryRow(ctx, "SELECT 1 FROM public.vehicles WHERE id=$1 AND deleted IS NULL FOR SHARE", id).Scan(&found); err != nil {
			return recordError(err)
		}
		equipment, current, err := readEquipment(ctx, tx, id)
		if err != nil {
			return err
		}
		if current != version {
			return ErrStaleRecord
		}
		if err := checkActualDays(ctx, tx, actualDay{"performed_on", op.PerformedOn}, actualDay{"mounted_on", op.MountedOn}, actualDay{"acquired_on", op.AcquiredOn}); err != nil {
			return err
		}
		// Resolve the saved layout only after receipt lookup and the
		// version check, so an exact retry never uses a newer arrangement.
		if op.Action == "install" && op.WheelSetID != nil {
			op.Items, err = equipment.installItems(*op.WheelSetID)
			if err != nil {
				return err
			}
		}
		selected, err := equipment.selectWheels(op)
		if err != nil {
			return err
		}
		if op.Action == "create" {
			if err := equipment.createRims(ctx, tx, id, receipt, op, selected); err != nil {
				return err
			}
		}
		return applyEquipment(ctx, tx, id, receipt, op, selected)
	})
	return err
}

func (e WheelEquipment) installItems(setID pgtype.UUID) ([]wheel.Item, error) {
	var items []wheel.Item
	used := make(map[string]bool)
	for _, w := range e.Wheels {
		if !sameID(w.WheelSetID, &setID) {
			continue
		}
		position := w.LastPosition
		if position == nil {
			position = w.PreferredPosition
		}
		if position == nil || used[*position] {
			return nil, validation.Error("supply explicit items for missing or conflicting wheel positions")
		}
		used[*position] = true
		items = append(items, wheel.Item{WheelID: &w.WheelID, Position: *position})
	}
	if len(items) == 0 {
		return nil, validation.Error("wheel_set_id must identify an available set with active wheels")
	}
	return items, nil
}

// A partial swap through the individual API must never cause a subsequent
// whole-set operation to strand a wheel or overwrite an unrelated position.
func (e WheelEquipment) selectWheels(op wheel.Operation) ([]EquippedWheel, error) {
	byID := make(map[pgtype.UUID]EquippedWheel)
	current := make(map[string]bool)
	members := map[pgtype.UUID]int{}
	for _, w := range e.Wheels {
		byID[w.WheelID] = w
		if w.WheelSetID != nil {
			members[*w.WheelSetID]++
		}
		if w.Position != nil {
			current[*w.Position] = true
		}
	}
	if op.Action == "create" {
		if op.MayChangeVehicle() && len(current) != 0 {
			return nil, validation.Error("save the new set in storage and swap it onto the vehicle")
		}
		return make([]EquippedWheel, len(op.Items)), nil
	}
	selected := make([]EquippedWheel, len(op.Items))
	installed := op.Action == "remove"
	for i, item := range op.Items {
		w, ok := byID[*item.WheelID]
		if op.Action == "replace" && i == 0 {
			installed = w.Position != nil
		}
		if !ok || w.Elsewhere || (w.Position != nil) != installed {
			return nil, validation.Error("wheel_id must identify an available wheel in the selected location")
		}
		if !installed {
			if w.WheelSetID == nil || i > 0 && !sameID(selected[0].WheelSetID, w.WheelSetID) {
				return nil, validation.Error("choose stored wheels from one wheel set")
			}
			if (op.Action == "mount") != (w.TireMountingID == nil) {
				return nil, validation.Error("check the current tire mountings before continuing")
			}
			if op.Action == "replace" && op.Reading != nil {
				return nil, validation.Error("omit the odometer reading for stored wheels")
			}
		}
		if op.Action == "install" && len(current) > 0 && !current[item.Position] {
			return nil, validation.Error("match the positions currently recorded on the vehicle")
		}
		selected[i] = w
	}
	if op.Action == "install" && len(selected) != members[*selected[0].WheelSetID] {
		return nil, validation.Error("install every active wheel in the selected set")
	}
	if (op.Action == "install" && len(current) > 0 || op.Action == "remove") && len(op.Items) != len(current) {
		return nil, validation.Error("include every currently installed position")
	}
	return selected, nil
}

func applyEquipment(ctx context.Context, tx pgx.Tx, id, receipt pgtype.UUID, op wheel.Operation, selected []EquippedWheel) error {
	changeID := receipt
	onVehicle := op.MayChangeVehicle() && (op.Action != "replace" || selected[0].Position != nil)
	if op.Action == "create" && onVehicle && op.WheelSetID == nil {
		// The set uses the receipt ID. Its installation has its own identity.
		if err := tx.QueryRow(ctx, "SELECT uuidv7()").Scan(&changeID); err != nil {
			return recordError(err)
		}
	}
	var change wheel.Change
	if onVehicle {
		var err error
		change, err = startEquipmentChange(ctx, tx, id, changeID, op, selected)
		if err != nil {
			return err
		}
	}
	for i, w := range selected {
		if (op.Action == "dismount" || op.Action == "replace") && w.TireMountingID != nil {
			if err := endMounting(ctx, tx, w, op); err != nil {
				return err
			}
		}
		item := op.Items[i]
		if item.TireName != "" {
			day := op.MountedOn
			if op.Action == "replace" {
				day = op.PerformedOn
			}
			mounting, err := newMounting(ctx, tx, w.WheelID, item, day)
			if err != nil {
				return err
			}
			if onVehicle {
				change.Positions[i].TireMountingID = &mounting
			}
		}
	}
	if !onVehicle {
		return nil
	}
	return installPositions(ctx, tx, changeID, change)
}

func (e WheelEquipment) createRims(ctx context.Context, tx pgx.Tx, vehicleID, setID pgtype.UUID, op wheel.Operation, selected []EquippedWheel) error {
	if op.WheelSetID != nil {
		setID = *op.WheelSetID
	}
	if err := e.saveRimSet(ctx, tx, vehicleID, setID, op); err != nil {
		return err
	}
	for i, item := range op.Items {
		rim := item.Wheel()
		rim.WheelSetID = &setID
		selected[i].WheelSetID = &setID
		if err := tx.QueryRow(ctx, rimInsert+" RETURNING id", rimArgs(pgtype.UUID{}, rim)...).Scan(&selected[i].WheelID); err != nil {
			return recordError(err)
		}
	}
	return nil
}

func (e WheelEquipment) saveRimSet(ctx context.Context, tx pgx.Tx, vehicleID, setID pgtype.UUID, op wheel.Operation) error {
	set := wheel.Set{VehicleID: &vehicleID}
	query := wheelSetInsert
	if op.WheelSetID != nil {
		// A set with only retired rims has no active wheels but is still occupied.
		index := slices.IndexFunc(e.Sets, func(s EquippedSet) bool { return s.WheelSetID == setID && s.Empty })
		if index == -1 {
			return validation.Error("wheel_set_id must identify an empty set assigned to this vehicle")
		}
		if op.SetName == "" && op.SetDescription == nil && op.AcquiredOn == nil {
			return nil
		}
		old := e.Sets[index]
		set.Name, set.Description, set.AcquiredOn, set.Notes = old.SetName, old.Description, old.AcquiredOn, old.Notes
		query = wheelSetUpdate
	}
	if op.SetName != "" {
		set.Name = op.SetName
	}
	if op.SetDescription != nil {
		set.Description = op.SetDescription
	}
	if op.AcquiredOn != nil {
		set.AcquiredOn = op.AcquiredOn
	}
	if err := set.Validate(); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, query, wheelSetArgs(setID, set)...)
	return recordError(err)
}

func startEquipmentChange(ctx context.Context, tx pgx.Tx, id, changeID pgtype.UUID, op wheel.Operation, selected []EquippedWheel) (wheel.Change, error) {
	c := wheel.Change{Checkpoint: wheel.Checkpoint{VehicleID: id, PerformedOn: *op.PerformedOn}}
	if op.Action == "create" || op.Action == "install" {
		c.WheelSetID = selected[0].WheelSetID
	}
	for i, w := range selected {
		position := op.Items[i].Position
		if w.Position != nil {
			position = *w.Position
		}
		p := wheel.Fitment{Position: position, Remove: op.Action == "remove"}
		if !p.Remove {
			p.WheelID = &w.WheelID
			p.TireMountingID = w.TireMountingID
		}
		c.Positions = append(c.Positions, p)
	}
	if err := c.Validate(); err != nil {
		return c, err
	}
	if op.Reading != nil {
		r := vehicle.OdometerReading{VehicleID: id, ObservedOn: c.PerformedOn, Reading: *op.Reading, Unit: op.Unit}
		if err := r.Validate(); err != nil {
			return c, err
		}
		rid, err := insertReading(ctx, tx, pgtype.UUID{}, r)
		if err != nil {
			return c, err
		}
		c.OdometerReadingID = &rid
	}
	if err := saveCheckpoint(ctx, tx, changeID, wheel.Checkpoint{}, c.Checkpoint, checkpointInsert); err != nil {
		return c, err
	}
	if err := requireLatest(ctx, tx, changeID); err != nil {
		return c, err
	}
	return c, closePositions(ctx, tx, changeID, c)
}

func endMounting(ctx context.Context, tx pgx.Tx, w EquippedWheel, op wheel.Operation) error {
	m := wheel.Mounting{WheelID: w.WheelID, TireID: *w.TireID, MountedOn: w.MountedOn, DismountedOn: op.PerformedOn}
	if err := m.Validate(); err != nil {
		return err
	}
	if err := checkMounting(ctx, tx, *w.TireMountingID, m, m); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE public.tire_mountings SET dismounted_on=$2 WHERE id=$1", w.TireMountingID, op.PerformedOn); err != nil {
		return recordError(err)
	}
	if op.Retire {
		if err := checkTire(ctx, tx, *w.TireID, wheel.Tire{}, wheel.Tire{RetiredOn: op.PerformedOn}); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE public.tires SET retired_on=$2 WHERE id=$1", w.TireID, op.PerformedOn); err != nil {
			return recordError(err)
		}
	}
	return nil
}

func newMounting(ctx context.Context, tx pgx.Tx, rim pgtype.UUID, item wheel.Item, day *pgtype.Date) (pgtype.UUID, error) {
	var id pgtype.UUID
	tire := item.Tire()
	m := wheel.Mounting{WheelID: rim, MountedOn: day}
	if err := tx.QueryRow(ctx, tireInsert+" RETURNING id", tireArgs(id, tire)...).Scan(&m.TireID); err != nil {
		return id, recordError(err)
	}
	if err := checkMounting(ctx, tx, id, wheel.Mounting{}, m); err != nil {
		return id, err
	}
	err := tx.QueryRow(ctx, mountingInsert+" RETURNING id", mountingArgs(id, m)...).Scan(&id)
	return id, recordError(err)
}
