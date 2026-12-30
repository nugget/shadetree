package store

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// WheelEquipment lists active rims fitted here or belonging to an associated
// set, in wheel ID order. Sets includes every owned set assigned to this
// vehicle, even before its layout is known.
type WheelEquipment struct {
	Wheels []EquippedWheel `json:"wheels"`
	Sets   []EquippedSet   `json:"sets"`
}

// EquippedSet describes an owned set. Empty means no retained rims, even
// retired ones. Its layout can be supplied in one create operation.
type EquippedSet struct {
	WheelSetID  pgtype.UUID  `json:"wheel_set_id"`
	SetName     string       `json:"set_name"`
	Description *string      `json:"description,omitempty"`
	AcquiredOn  *pgtype.Date `json:"acquired_on,omitempty"`
	Notes       string       `json:"notes,omitempty"`
	Empty       bool         `json:"empty"`
}

// EquippedWheel describes one physical rim. Position and InstalledOn apply
// only to this vehicle. LastPosition is a suggestion for a stored wheel.
// Mileage follows the tire across all recorded installations.
type EquippedWheel struct {
	WheelID           pgtype.UUID     `json:"wheel_id"`
	WheelName         string          `json:"wheel_name"`
	WheelSize         *string         `json:"wheel_size,omitempty"`
	DiameterIn        *pgtype.Numeric `json:"diameter_in,omitempty"`
	WidthIn           *pgtype.Numeric `json:"width_in,omitempty"`
	OffsetMM          *pgtype.Numeric `json:"offset_mm,omitempty"`
	PreferredPosition *string         `json:"preferred_position,omitempty"`
	SerialNumber      *string         `json:"serial_number,omitempty"`
	WheelSetID        *pgtype.UUID    `json:"wheel_set_id,omitempty"`
	SetName           *string         `json:"set_name,omitempty"`
	Elsewhere         bool            `json:"elsewhere"`
	Position          *string         `json:"position,omitempty"`
	LastPosition      *string         `json:"last_position,omitempty"`
	InstalledChangeID *pgtype.UUID    `json:"installed_change_id,omitempty"`
	InstalledOn       *pgtype.Date    `json:"installed_on,omitempty"`
	Reading           *pgtype.Numeric `json:"reading,omitempty"`
	Unit              *string         `json:"unit,omitempty"`
	TireMountingID    *pgtype.UUID    `json:"tire_mounting_id,omitempty"`
	MountedOn         *pgtype.Date    `json:"mounted_on,omitempty"`
	TireID            *pgtype.UUID    `json:"tire_id,omitempty"`
	TireName          *string         `json:"tire_name,omitempty"`
	Make              *string         `json:"make,omitempty"`
	Model             *string         `json:"model,omitempty"`
	TireSize          *string         `json:"tire_size,omitempty"`
	TIN               *string         `json:"tin,omitempty"`
	KnownMiles        *pgtype.Numeric `json:"known_miles,omitempty"`
	KnownKM           *pgtype.Numeric `json:"known_km,omitempty"`
	Incomplete        bool            `json:"incomplete"`
}

// Use one snapshot for the version, including wheels elsewhere in a split
// set. Never fill in an unknown historical installation from a later pairing.
const equipmentQuery = `WITH current_wheels AS (
 SELECT * FROM public.wheel_installations WHERE removed_change_id IS NULL AND deleted IS NULL
), assigned AS (
 SELECT g.*, NOT EXISTS(SELECT FROM public.wheels w WHERE w.wheel_set_id=g.id AND w.deleted IS NULL) AS empty
 FROM public.wheel_sets g WHERE vehicle_id=$1 AND deleted IS NULL AND disposed_on IS NULL
), relevant AS (
 SELECT w.*,g.name AS set_name FROM public.wheels w
 LEFT JOIN public.wheel_sets g ON g.id=w.wheel_set_id AND g.deleted IS NULL
 WHERE w.deleted IS NULL AND w.retired_on IS NULL AND g.disposed_on IS NULL AND (
 g.vehicle_id=$1 OR w.id IN (SELECT wheel_id FROM current_wheels WHERE vehicle_id=$1)
 OR g.id IN (SELECT r.wheel_set_id FROM current_wheels i JOIN public.wheels r ON r.id=i.wheel_id WHERE i.vehicle_id=$1))
)
SELECT w.id, w.name,w.size_designation,w.serial_number,w.wheel_set_id,w.set_name,
 coalesce(i.vehicle_id<>v.id,false),CASE WHEN i.vehicle_id=v.id THEN i.position END,
 previous.position,c.id,c.performed_on,o.reading,o.unit,m.id,m.mounted_on,t.id,t.name,t.make,t.model,t.size_designation,t.tin,
 d.known_miles,d.known_km,coalesce(d.incomplete,true),
 w.diameter_in,w.width_in,w.offset_mm,w.preferred_position,
 s.id,coalesce(s.name,''),s.description,s.acquired_on,coalesce(s.notes,''),coalesce(s.empty,false)
FROM public.vehicles v LEFT JOIN (relevant w FULL JOIN assigned s ON s.id=w.wheel_set_id) ON true
LEFT JOIN current_wheels i ON i.wheel_id=w.id
LEFT JOIN public.wheel_changes c ON c.id=i.installed_change_id AND i.vehicle_id=v.id AND c.deleted IS NULL
LEFT JOIN public.odometer_readings o ON o.id=c.odometer_reading_id AND o.deleted IS NULL
LEFT JOIN public.tire_mountings m ON m.wheel_id=w.id AND m.deleted IS NULL AND m.dismounted_on IS NULL
 AND (i.id IS NULL OR i.tire_mounting_id=m.id)
LEFT JOIN public.tires t ON t.id=m.tire_id AND t.deleted IS NULL
LEFT JOIN public.tire_mileage d ON d.tire_id=t.id
LEFT JOIN LATERAL (
 SELECT p.position FROM public.wheel_installations p JOIN public.wheel_changes a ON a.id=p.installed_change_id
 WHERE p.wheel_id=w.id AND p.vehicle_id=v.id AND p.deleted IS NULL AND a.deleted IS NULL
 ORDER BY a.performed_on DESC,a.added DESC,a.id DESC LIMIT 1
) previous ON i.id IS NULL
WHERE v.id=$1 AND v.deleted IS NULL ORDER BY w.id,s.id`

type equipmentReader interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

// VehicleEquipment returns the vehicle's equipment and the version required
// by [ChangeEquipment]. Missing or withdrawn vehicles return [ErrRecordNotFound].
func VehicleEquipment(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (WheelEquipment, string, error) {
	return readEquipment(ctx, db, id)
}

func readEquipment(ctx context.Context, db equipmentReader, id pgtype.UUID) (WheelEquipment, string, error) {
	rows, err := db.Query(ctx, equipmentQuery, numericText(), id)
	if err != nil {
		return WheelEquipment{}, "", recordError(err)
	}
	defer rows.Close()
	var result WheelEquipment
	seen := make(map[pgtype.UUID]bool)
	for rows.Next() {
		var e EquippedWheel
		var s EquippedSet
		var name *string
		if err := rows.Scan(&e.WheelID, &name, &e.WheelSize, &e.SerialNumber, &e.WheelSetID, &e.SetName, &e.Elsewhere, &e.Position, &e.LastPosition,
			&e.InstalledChangeID, &e.InstalledOn, &e.Reading, &e.Unit, &e.TireMountingID, &e.MountedOn, &e.TireID, &e.TireName, &e.Make, &e.Model,
			&e.TireSize, &e.TIN, &e.KnownMiles, &e.KnownKM, &e.Incomplete,
			&e.DiameterIn, &e.WidthIn, &e.OffsetMM, &e.PreferredPosition,
			&s.WheelSetID, &s.SetName, &s.Description, &s.AcquiredOn, &s.Notes, &s.Empty); err != nil {
			return WheelEquipment{}, "", recordError(err)
		}
		if result.Wheels == nil {
			result = WheelEquipment{Wheels: []EquippedWheel{}, Sets: []EquippedSet{}}
		}
		if s.WheelSetID.Valid && !seen[s.WheelSetID] {
			seen[s.WheelSetID] = true
			result.Sets = append(result.Sets, s)
		}
		if name != nil {
			e.WheelName = *name
			result.Wheels = append(result.Wheels, e)
		}
	}
	if err := rows.Err(); err != nil {
		return WheelEquipment{}, "", recordError(err)
	}
	if result.Wheels == nil {
		return WheelEquipment{}, "", ErrRecordNotFound
	}
	version, err := recordVersion(id, result)
	return result, version, err
}
