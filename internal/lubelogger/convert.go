package lubelogger

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Vehicle is a LubeLogger vehicle in Shadetree's columns. LubeLogger vehicles
// are imported with odometers in miles and fuel in US gallons.
type Vehicle struct {
	SourceID  int64
	Name      string
	ModelYear *int
	Make      string
	Model     string
	VIN       string
	Plate     string
}

// Fill is a directly entered LubeLogger fuel record in Shadetree's columns.
// LubeLogger keeps no time of day, fuel grade, or unit price.
type Fill struct {
	SourceID        int64
	VehicleSourceID int64
	FilledAt        time.Time
	Odometer        int64
	// Volume is an exact decimal with four places, in US gallons.
	Volume            string
	CostCents         int64
	Partial           bool
	FollowsMissedFill bool
	Station           string
	Notes             string
}

// sourceVehicle holds the fields Shadetree reads from app.vehicles.data.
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

type extraField struct {
	Name  string
	Value string
}

// sourceDateLayout is how LubeLogger stores a record's date: a local date at
// midnight, with no zone.
const sourceDateLayout = "2006-01-02T15:04:05"

// volumeScale is the number of decimal places fuel_logs.volume keeps.
const volumeScale = 4

// syncSuffix matches the text roadtrip-lubelogger-sync appends to each Road
// Trip fill it copies into LubeLogger: "\n%0.2f gallons @ $%0.2f from %s",
// after which it trims the whole note, so a copy with no Road Trip note or
// station starts with the gallons or ends at "from". It matches only that
// exact format, so a note typed by hand is less likely to be taken for a copy.
var syncSuffix = regexp.MustCompile(`(?:^|\n)[0-9]+\.[0-9]{2} gallons @ \$[0-9]+\.[0-9]{2} from(?: [^\n]*)?$`)

// decimalText is the plain decimal notation LubeLogger's JSON numbers use.
var decimalText = regexp.MustCompile(`^([0-9]+)(?:\.([0-9]+))?$`)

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
// date is read as midnight in loc. Odometer and cost are rounded half up to a
// whole unit and a whole cent, and volume to four places.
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
	odometer, err := scaledHalfUp(src.Mileage.String(), 0)
	if err != nil {
		return Fill{}, false, fmt.Errorf("LubeLogger fuel record %d: Mileage: %w", id, err)
	}
	volume, err := scaledHalfUp(src.Gallons.String(), volumeScale)
	if err != nil {
		return Fill{}, false, fmt.Errorf("LubeLogger fuel record %d: Gallons: %w", id, err)
	}
	if volume == 0 {
		return Fill{}, false, fmt.Errorf("LubeLogger fuel record %d: Gallons %q is not positive", id, src.Gallons)
	}
	cost, err := scaledHalfUp(src.Cost.String(), 2)
	if err != nil {
		return Fill{}, false, fmt.Errorf("LubeLogger fuel record %d: Cost: %w", id, err)
	}
	return Fill{
		SourceID:          id,
		VehicleSourceID:   vehicleID,
		FilledAt:          filledAt,
		Odometer:          odometer,
		Volume:            fmt.Sprintf("%d.%04d", volume/10_000, volume%10_000),
		CostCents:         cost,
		Partial:           !src.IsFillToFull,
		FollowsMissedFill: src.MissedFuelUp,
		Station:           strings.TrimSpace(extraValue(src.ExtraFields, "Location")),
		Notes:             src.Notes,
	}, false, nil
}

// parseLocalDate reads one of LubeLogger's naive midnight timestamps in loc.
// Where the zone's clocks skip midnight that day, time.ParseInLocation lands
// on the previous evening, so the day's first instant is used instead.
func parseLocalDate(text string, loc *time.Location) (time.Time, error) {
	local, err := time.ParseInLocation(sourceDateLayout, text, loc)
	if err != nil {
		return time.Time{}, err
	}
	wall, err := time.Parse(sourceDateLayout, text)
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

// scaledHalfUp returns the non-negative decimal text multiplied by 10^scale
// and rounded half up to an integer, without floating point.
func scaledHalfUp(text string, scale int) (int64, error) {
	match := decimalText.FindStringSubmatch(text)
	if match == nil {
		return 0, fmt.Errorf("%q is not a non-negative decimal number", text)
	}
	whole, fraction := match[1], match[2]
	roundUp := false
	if len(fraction) > scale {
		roundUp = fraction[scale] >= '5'
		fraction = fraction[:scale]
	} else {
		fraction += strings.Repeat("0", scale-len(fraction))
	}
	value, err := strconv.ParseInt(whole+fraction, 10, 64)
	if errors.Is(err, strconv.ErrRange) || (roundUp && value == math.MaxInt64) {
		return 0, fmt.Errorf("%q is too large", text)
	}
	if err != nil {
		return 0, fmt.Errorf("parse %q: %w", text, err)
	}
	if roundUp {
		value++
	}
	return value, nil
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
