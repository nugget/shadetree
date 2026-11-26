package lubelogger

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/nugget/shadetree/internal/decimal"
	"github.com/nugget/shadetree/internal/fuel"
)

// Vehicle is a LubeLogger vehicle converted to Shadetree's vehicles columns.
// [Import] records every LubeLogger vehicle with odometers in miles and fuel in
// US gallons. String fields have surrounding space trimmed and are "" when
// LubeLogger has no value.
//
// VIN and Plate identify a real vehicle; keep them out of logs and errors.
type Vehicle struct {
	// SourceID is the vehicle's ID in LubeLogger's app.vehicles table.
	SourceID int64
	// Name is the model year, make, and model joined by spaces, leaving out
	// any that are empty, or "LubeLogger vehicle <SourceID>" when all are.
	Name string
	// ModelYear is nil when LubeLogger has no year, which it stores as 0 or
	// omits; otherwise it is between 1886 and 2100.
	ModelYear *int
	Make      string
	Model     string
	// VIN is the value of the vehicle's first extra field named "VIN", in any
	// case; LubeLogger has no VIN column of its own.
	VIN string
	// Plate is LubeLogger's license plate.
	Plate string
}

// Fill is a directly entered LubeLogger fuel record converted to Shadetree's
// fuel_logs columns. LubeLogger keeps no time of day, fuel grade, or unit
// price, so a Fill has none.
type Fill struct {
	// SourceID is the record's ID in LubeLogger's app.gasrecords table.
	SourceID int64
	// VehicleSourceID is the [Vehicle.SourceID] of the record's vehicle.
	VehicleSourceID int64
	// FilledAt is the start of the record's day in the garage timezone:
	// midnight, or where the clocks skip midnight that day, the first instant
	// of the day instead. LubeLogger stores midnight, and Read refuses a
	// record whose stored time is anything else.
	FilledAt time.Time
	// Odometer is the mileage in whole miles, rounded half up.
	Odometer int64
	// Volume is a positive exact decimal in US gallons with exactly four
	// places, such as "10.1250", rounded half up.
	Volume string
	// CostCents is the fill's total cost in cents, rounded half up and never
	// negative. A cost of 0 is imported as 0, not as an unknown cost.
	CostCents int64
	// Partial is true when the record is not marked as a fill to full.
	Partial bool
	// FollowsMissedFill is LubeLogger's missed fuel-up flag: at least one
	// fill between the previous recorded fill and this one went unrecorded.
	FollowsMissedFill bool
	// Station is the trimmed value of the record's first extra field named
	// "Location", in any case.
	Station string
	// Notes are LubeLogger's notes, unchanged.
	Notes string
}

// sourceVehicle holds the fields Shadetree reads from app.vehicles.data.
// Field names match LubeLogger's JSON keys.
type sourceVehicle struct {
	Year         json.Number
	Make         string
	Model        string
	LicensePlate string
	IsElectric   bool
	UseHours     bool
	ExtraFields  []extraField
}

// sourceFill holds the fields Shadetree reads from app.gasrecords.data.
// Field names match LubeLogger's JSON keys. Numbers are [json.Number] so their
// decimal text reaches [decimal.ParseScaled] exactly, without float rounding,
// and a missing or null number is "", which ParseScaled rejects.
type sourceFill struct {
	Date         string
	Mileage      json.Number
	Gallons      json.Number
	Cost         json.Number
	IsFillToFull bool
	MissedFuelUp bool
	Notes        string
	ExtraFields  []extraField
}

// extraField is one of the user-defined name and value pairs LubeLogger keeps
// in a record's ExtraFields, where Shadetree finds a vehicle's VIN and a
// fill's station.
type extraField struct {
	Name  string
	Value string
}

// sourceDateLayout is how LubeLogger stores a record's date: a local date at
// midnight, with no zone.
const sourceDateLayout = "2006-01-02T15:04:05"

// syncSuffix matches the text roadtrip-lubelogger-sync appends to each Road
// Trip fill it copies into LubeLogger: "\n%0.2f gallons @ $%0.2f from %s",
// after which it trims the whole note, so a copy with no Road Trip note or
// station starts with the gallons or ends at "from". It matches only that
// exact format, so a note typed by hand is less likely to be taken for a copy.
var syncSuffix = regexp.MustCompile(`(?:^|\n)[0-9]+\.[0-9]{2} gallons @ \$[0-9]+\.[0-9]{2} from(?: [^\n]*)?$`)

// parseVehicle converts one app.vehicles row. Errors name the LubeLogger ID,
// never the VIN or plate.
func parseVehicle(id int64, data []byte) (Vehicle, error) {
	var src sourceVehicle
	if err := json.Unmarshal(data, &src); err != nil {
		return Vehicle{}, fmt.Errorf("LubeLogger vehicle %d: decode: %w", id, err)
	}
	if src.IsElectric {
		return Vehicle{}, fmt.Errorf("LubeLogger vehicle %d is electric; Shadetree records fuel in gallons or liters", id)
	}
	if src.UseHours {
		return Vehicle{}, fmt.Errorf("LubeLogger vehicle %d records engine hours; Shadetree records odometers in miles or kilometers", id)
	}
	vehicle := Vehicle{
		SourceID: id,
		Make:     strings.TrimSpace(src.Make),
		Model:    strings.TrimSpace(src.Model),
		VIN:      strings.TrimSpace(extraValue(src.ExtraFields, "VIN")),
		Plate:    strings.TrimSpace(src.LicensePlate),
	}
	nameParts := []string{}
	if src.Year != "" {
		year, err := strconv.Atoi(src.Year.String())
		if err != nil {
			return Vehicle{}, fmt.Errorf("LubeLogger vehicle %d: Year %q is not a whole number", id, src.Year)
		}
		// LubeLogger stores 0 when no year was entered.
		if year != 0 {
			if year < 1886 || year > 2100 {
				return Vehicle{}, fmt.Errorf("LubeLogger vehicle %d: Year %d is outside 1886 to 2100", id, year)
			}
			vehicle.ModelYear = &year
			nameParts = append(nameParts, strconv.Itoa(year))
		}
	}
	for _, part := range []string{vehicle.Make, vehicle.Model} {
		if part != "" {
			nameParts = append(nameParts, part)
		}
	}
	vehicle.Name = strings.Join(nameParts, " ")
	if vehicle.Name == "" {
		vehicle.Name = fmt.Sprintf("LubeLogger vehicle %d", id)
	}
	return vehicle, nil
}

// parseFill converts one app.gasrecords row. It reports synced as true, and
// returns no fill, for a copy made by the Road Trip sync tool. The record's
// date must be midnight and is read in loc. Odometer and cost are rounded
// half up to a whole unit and a whole cent, and volume to four places.
func parseFill(id, vehicleID int64, data []byte, loc *time.Location) (fill Fill, synced bool, err error) {
	var src sourceFill
	if err := json.Unmarshal(data, &src); err != nil {
		return Fill{}, false, fmt.Errorf("LubeLogger fuel record %d: decode: %w", id, err)
	}
	if syncSuffix.MatchString(src.Notes) {
		return Fill{}, true, nil
	}
	filledAt, err := parseLocalDate(src.Date, loc)
	if err != nil {
		return Fill{}, false, fmt.Errorf("LubeLogger fuel record %d: Date: %w", id, err)
	}
	odometer, err := decimal.ParseScaled(src.Mileage.String(), 0)
	if err != nil {
		return Fill{}, false, fmt.Errorf("LubeLogger fuel record %d: Mileage: %w", id, err)
	}
	volume, err := decimal.ParseScaled(src.Gallons.String(), fuel.VolumeScale)
	if err != nil {
		return Fill{}, false, fmt.Errorf("LubeLogger fuel record %d: Gallons: %w", id, err)
	}
	if volume == 0 {
		return Fill{}, false, fmt.Errorf("LubeLogger fuel record %d: Gallons %q is not positive", id, src.Gallons)
	}
	cost, err := decimal.ParseScaled(src.Cost.String(), 2)
	if err != nil {
		return Fill{}, false, fmt.Errorf("LubeLogger fuel record %d: Cost: %w", id, err)
	}
	return Fill{
		SourceID:          id,
		VehicleSourceID:   vehicleID,
		FilledAt:          filledAt,
		Odometer:          odometer,
		Volume:            decimal.FormatScaled(volume, fuel.VolumeScale),
		CostCents:         cost,
		Partial:           !src.IsFillToFull,
		FollowsMissedFill: src.MissedFuelUp,
		Station:           strings.TrimSpace(extraValue(src.ExtraFields, "Location")),
		Notes:             src.Notes,
	}, false, nil
}

// parseLocalDate reads one of LubeLogger's naive midnight timestamps in loc.
// Where the zone's clocks skip midnight that day, time.ParseInLocation lands
// on the previous evening, so the day's first instant is used instead. Any
// other time of day is an error rather than being kept or dropped:
// LubeLogger records only dates, so a time means the data is not what this
// importer expects.
func parseLocalDate(text string, loc *time.Location) (time.Time, error) {
	wall, err := time.Parse(sourceDateLayout, text)
	if err != nil {
		return time.Time{}, err
	}
	if !wall.Equal(time.Date(wall.Year(), wall.Month(), wall.Day(), 0, 0, 0, 0, time.UTC)) {
		return time.Time{}, fmt.Errorf("%q is not midnight; LubeLogger stores dates with no time of day", text)
	}
	local, err := time.ParseInLocation(sourceDateLayout, text, loc)
	if err != nil {
		return time.Time{}, err
	}
	year, month, day := local.Date()
	if time.Date(year, month, day, 0, 0, 0, 0, time.UTC).Before(time.Date(wall.Year(), wall.Month(), wall.Day(), 0, 0, 0, 0, time.UTC)) {
		// The parsed instant is in the zone period that ends at the skip.
		_, end := local.ZoneBounds()
		return end, nil
	}
	return local, nil
}

// extraValue returns the value of the first extra field with the given name,
// ignoring case, or "" when there is none.
func extraValue(fields []extraField, name string) string {
	for _, field := range fields {
		if strings.EqualFold(field.Name, name) {
			return field.Value
		}
	}
	return ""
}
