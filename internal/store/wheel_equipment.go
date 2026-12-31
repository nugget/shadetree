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

// EquippedWheel describes one physical rim. InstalledOn starts its current
// position and tire pairing. FittedSince and FittedChangeID identify the
// start of its uninterrupted use on this vehicle, including rotations and
// tire replacements. FittedReading omits synthetic readings. LastPosition
// suggests a place for a stored rim.
//
// KnownMiles and KnownKM follow the tire. WheelKnownMiles and WheelKnownKM
// follow the rim across vehicles, even without a recorded tire. Nil totals
// mean no measured distance. WheelIncomplete also flags unmeasured periods
// when some distance is known.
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
	WheelKnownMiles   *pgtype.Numeric `json:"wheel_known_miles,omitempty"`
	WheelKnownKM      *pgtype.Numeric `json:"wheel_known_km,omitempty"`
	WheelIncomplete   bool            `json:"wheel_incomplete"`
	FittedSince       *pgtype.Date    `json:"fitted_since,omitempty"`
	FittedReading     *pgtype.Numeric `json:"fitted_reading,omitempty"`
	FittedUnit        *string         `json:"fitted_unit,omitempty"`
	FittedChangeID    *pgtype.UUID    `json:"fitted_change_id,omitempty"`
}

// Use one snapshot for the version, including wheels elsewhere in a split
// set. Never fill in an unknown historical installation from a later pairing.
// A shared change links consecutive periods, even at different positions.
// UNION visits each period once and stops on a cycle. Separate changes on
// the same day still break continuity.
const equipmentQuery = `WITH RECURSIVE current_wheels AS (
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
), wheel_distance AS (
 SELECT d.wheel_id,sum(d.distance_km) AS km,bool_or(d.distance_km IS NULL) AS incomplete
 FROM public.wheel_installation_distances d JOIN relevant w ON w.id=d.wheel_id
 GROUP BY d.wheel_id
), consecutive AS (
 SELECT wheel_id,installed_change_id,removed_change_id FROM current_wheels WHERE vehicle_id=$1
 UNION
 SELECT p.wheel_id,p.installed_change_id,p.removed_change_id
 FROM consecutive i JOIN public.wheel_installations p
 ON p.wheel_id=i.wheel_id AND p.removed_change_id=i.installed_change_id
 WHERE p.vehicle_id=$1 AND p.deleted IS NULL
), fitted AS (
 SELECT i.wheel_id,c.id,c.performed_on,c.odometer_reading_id
 FROM consecutive i JOIN public.wheel_changes c ON c.id=i.installed_change_id AND c.deleted IS NULL
 WHERE NOT EXISTS (SELECT FROM consecutive p WHERE p.wheel_id=i.wheel_id AND p.removed_change_id=i.installed_change_id)
)
SELECT w.id, w.name,w.size_designation,w.serial_number,w.wheel_set_id,w.set_name,
 coalesce(i.vehicle_id<>v.id,false),CASE WHEN i.vehicle_id=v.id THEN i.position END,
 previous.position,c.id,c.performed_on,o.reading,o.unit,m.id,m.mounted_on,t.id,t.name,t.make,t.model,t.size_designation,t.tin,
 d.known_miles,d.known_km,coalesce(d.incomplete,true),
 round(r.km/1.609344,4),round(r.km,4),coalesce(r.incomplete,true),
 f.performed_on,first_meter.reading,first_meter.unit,f.id,
 w.diameter_in,w.width_in,w.offset_mm,w.preferred_position,
 s.id,coalesce(s.name,''),s.description,s.acquired_on,coalesce(s.notes,''),coalesce(s.empty,false)
FROM public.vehicles v LEFT JOIN (relevant w FULL JOIN assigned s ON s.id=w.wheel_set_id) ON true
LEFT JOIN current_wheels i ON i.wheel_id=w.id
LEFT JOIN public.wheel_changes c ON c.id=i.installed_change_id AND i.vehicle_id=v.id AND c.deleted IS NULL
LEFT JOIN public.odometer_readings o ON o.id=c.odometer_reading_id AND o.deleted IS NULL
LEFT JOIN wheel_distance r ON r.wheel_id=w.id
LEFT JOIN fitted f ON f.wheel_id=w.id
LEFT JOIN public.odometer_readings first_meter ON first_meter.id=f.odometer_reading_id
 AND first_meter.deleted IS NULL AND first_meter.origin IS DISTINCT FROM 'synthetic'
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
			&e.WheelKnownMiles, &e.WheelKnownKM, &e.WheelIncomplete,
			&e.FittedSince, &e.FittedReading, &e.FittedUnit, &e.FittedChangeID,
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
