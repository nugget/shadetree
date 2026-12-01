// Package roadtrip imports fuel history from Road Trip MPG CSV exports, one
// file per vehicle, and checks Shadetree's computed MPG against Road Trip's
// own.
//
// An import has three steps. [Parse] reads one vehicle's export into an
// [Export], and [ReadMapping] reads the operator's vehicle mapping file into a
// [Mapping]; neither touches the database, so a caller can read every file
// before connecting. [Import] then replaces all of Shadetree's Road Trip fuel
// with the exports' fills in one transaction and returns a [Report], which
// [Report.Write] prints for reconciling against Road Trip.
//
// # Units and columns
//
// Only vehicles that Road Trip records in MPG, with fills in US gallons, are
// accepted; Shadetree never converts between unit systems. Parse reads the
// VEHICLE section's Name and Units and these FUEL RECORDS columns: Odometer
// (mi), Date, Fill Amount, Fill Units, Price per Unit, Total Price, Partial
// Fill, MPG, Note, Octane, Location, and Reset, found by name in any order.
// Every other column, including Latitude, Longitude, and Currency Code, is
// ignored, as are the MAINTENANCE RECORDS, ROAD TRIPS, TIRE LOG, and
// VALUATIONS sections. Parse knows no other sections and refuses an export
// with any other heading, rather than read that section's rows as part of the
// one before it.
//
// # Import sources
//
// Each imported fill's import_source is
// roadtrip:fuel:<Road Trip vehicle name>:<record number>. A vehicle known only
// to Road Trip is upserted with import_source roadtrip:vehicles:<Road Trip
// vehicle name>; fuel for a vehicle mapped to LubeLogger goes to the existing
// vehicle with import_source lubelogger:vehicles:<LubeLogger ID>, which the
// LubeLogger import creates.
package roadtrip

import (
	"bufio"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/nugget/shadetree/internal/decimal"
	"github.com/nugget/shadetree/internal/fuel"
)

// Export is one vehicle's Road Trip CSV export, as returned by [Parse].
type Export struct {
	// Vehicle is the vehicle's name in Road Trip, with surrounding
	// whitespace trimmed. It is never empty, and it is the key that a
	// [Mapping] and the import_source of each imported fill use.
	Vehicle string
	// Fills are the FUEL RECORDS rows in file order. Parse returns an empty,
	// non-nil slice for a FUEL RECORDS section that has a header but no
	// rows.
	Fills []Fill
}

// Fill is one Road Trip fuel record in Shadetree's units: whole miles and US
// gallons. Money is in the export's currency, which is not read or checked.
type Fill struct {
	// Number is the record's position among the export's fuel records,
	// from 1. It names the record in errors and in import_source; because it
	// is a position, it shifts when an earlier record is removed in Road
	// Trip.
	Number int
	// FilledAt is Road Trip's naive date and time read in the location
	// given to [Parse]; a date without a time is midnight.
	FilledAt time.Time
	// Odometer is the reading in whole miles, rounded half up.
	Odometer int64
	// Rounded reports that Road Trip's odometer reading had a nonzero
	// fraction at four decimal places. [Import] does not check MPG on any
	// calculation that uses such a fill.
	Rounded bool
	// Volume is in US gallons, rounded half up to its four places, and
	// always positive.
	Volume fuel.Volume
	// UnitPrice is the price per US gallon, rounded half up to its four
	// places, or nil when Road Trip has none.
	UnitPrice *fuel.UnitPrice
	// CostCents is the total price in cents, rounded half up, or nil when
	// Road Trip has none.
	CostCents *int64
	// Partial reports a partial fill: Road Trip's Partial Fill column holds
	// "Partial".
	Partial bool
	// FollowsMissedFill reports that Road Trip's Reset column holds
	// "Reset", so the fill starts a new MPG calculation.
	FollowsMissedFill bool
	// FuelGrade is Road Trip's Octane column, trimmed.
	FuelGrade string
	// Station is Road Trip's Location column text, trimmed. Road Trip's
	// Latitude and Longitude are not read.
	Station string
	// Notes is Road Trip's Note column, untrimmed, with line breaks kept.
	Notes string
	// MPG is Road Trip's own figure, or nil when it has none.
	MPG *float64
}

// signature starts the first line of every Road Trip CSV export, after an
// optional UTF-8 byte order mark.
const signature = "ROAD TRIP CSV"

// sections are the headings that start each part of an export. Each is a
// one-field record; rows before the first heading, such as the version line,
// belong to no section and are dropped.
var sections = map[string]bool{
	"FUEL RECORDS": true, "MAINTENANCE RECORDS": true, "ROAD TRIPS": true,
	"VEHICLE": true, "TIRE LOG": true, "VALUATIONS": true,
}

// headingLike reports whether a one-field record has the shape of a section
// heading: an uppercase ASCII letter, then only uppercase ASCII letters,
// digits, and spaces. Road Trip writes every data row with all of its
// section's columns, and every section has more than one, so a lone field of
// this shape that is not a known heading is a section Parse does not know.
// Its rows cannot be told from the section before it, so Parse refuses the
// export instead of guessing; a false match fails loudly rather than
// dropping or misreading fills.
func headingLike(field string) bool {
	if field == "" || field[0] < 'A' || field[0] > 'Z' {
		return false
	}
	for _, c := range []byte(field) {
		if (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != ' ' {
			return false
		}
	}
	return true
}

// Fuel record columns that Shadetree reads, by their Road Trip header names.
const (
	colOdometer  = "Odometer (mi)"
	colDate      = "Date"
	colAmount    = "Fill Amount"
	colUnits     = "Fill Units"
	colUnitPrice = "Price per Unit"
	colTotal     = "Total Price"
	colPartial   = "Partial Fill"
	colMPG       = "MPG"
	colNote      = "Note"
	colOctane    = "Octane"
	colLocation  = "Location"
	colReset     = "Reset"
)

// fuelColumns are the columns a FUEL RECORDS header must contain.
var fuelColumns = []string{
	colOdometer, colDate, colAmount, colUnits, colUnitPrice, colTotal,
	colPartial, colMPG, colNote, colOctane, colLocation, colReset,
}

// Road Trip writes dates as naive local times, sometimes without a time.
var dateLayouts = []string{"2006-1-2 15:04", "2006-1-2"}

// Parse reads one vehicle's Road Trip CSV export from r. Naive dates are
// read in loc, the garage timezone, and a date without a time as midnight. A
// nil loc is refused before r is read. Parse only reads; the caller owns and closes r.
//
// Parse refuses the whole export, returning a zero [Export], when:
//   - the first line is not Road Trip's signature or the CSV is malformed;
//   - a section heading appears twice, or a one-field row shaped like a
//     heading (uppercase letters, digits, and spaces, starting with a letter)
//     is not one of the sections Parse knows;
//   - the VEHICLE section has no row, lacks its Name or Units column, has a
//     row shorter than its header, names no vehicle, or records anything but
//     MPG;
//   - the FUEL RECORDS header is missing or lacks a column Parse reads; or
//   - a fuel record is shorter than the header, is not in US gallons (Gal),
//     rounds to no fuel, or has a date, number, or Partial Fill or Reset
//     marker that Parse cannot read.
//
// A missing FUEL RECORDS header is an error rather than a vehicle with no
// fuel, because [Import] would apply that by deleting the vehicle's Road Trip
// fuel.
//
// Errors carry context, read errors are wrapped, and there are no sentinel
// errors. Those about a fill name the vehicle and the fuel record's
// [Fill.Number], and, where a value is at fault, its column; they may quote
// that value, but never the record's Location or Note.
func Parse(r io.Reader, loc *time.Location) (Export, error) {
	if loc == nil {
		return Export{}, errors.New("read Road Trip export: garage timezone is nil")
	}
	parts, err := readSections(r)
	if err != nil {
		return Export{}, err
	}
	name, err := vehicleName(parts["VEHICLE"])
	if err != nil {
		return Export{}, err
	}
	fills, err := parseFills(parts["FUEL RECORDS"], loc)
	if err != nil {
		return Export{}, fmt.Errorf("vehicle %q: %w", name, err)
	}
	return Export{Vehicle: name, Fills: fills}, nil
}

// readSections splits an export into its sections' records, each starting
// with its header row. The first line is not CSV: its quote is unbalanced.
func readSections(r io.Reader) (map[string][][]string, error) {
	buffered := bufio.NewReader(r)
	first, err := buffered.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("read Road Trip export: %w", err)
	}
	if !strings.HasPrefix(strings.TrimPrefix(first, "\uFEFF"), signature) {
		return nil, errors.New("not a Road Trip CSV export")
	}
	reader := csv.NewReader(buffered)
	reader.FieldsPerRecord = -1
	parts := map[string][][]string{}
	current := ""
	for {
		record, err := reader.Read()
		if errors.Is(err, io.EOF) {
			return parts, nil
		}
		if err != nil {
			return nil, fmt.Errorf("read Road Trip export: %w", err)
		}
		if len(record) == 1 && !sections[record[0]] && headingLike(record[0]) {
			return nil, fmt.Errorf("export has an unknown %q section", record[0])
		}
		if len(record) == 1 && sections[record[0]] {
			current = record[0]
			if _, ok := parts[current]; ok {
				return nil, fmt.Errorf("export has two %s sections", current)
			}
			parts[current] = [][]string{}
			continue
		}
		if current != "" {
			parts[current] = append(parts[current], record)
		}
	}
}

// vehicleName reads the VEHICLE section and requires Road Trip's MPG units.
func vehicleName(records [][]string) (string, error) {
	if len(records) < 2 {
		return "", errors.New("export has no VEHICLE row")
	}
	columns, err := index(records[0], "Name", "Units")
	if err != nil {
		return "", fmt.Errorf("VEHICLE section: %w", err)
	}
	row := records[1]
	if len(row) < len(records[0]) {
		return "", errors.New("VEHICLE section: row is shorter than its header")
	}
	name := strings.TrimSpace(row[columns["Name"]])
	if name == "" {
		return "", errors.New("VEHICLE section: the vehicle has no name")
	}
	if units := row[columns["Units"]]; units != "MPG" {
		return "", fmt.Errorf("vehicle %q records %q; Shadetree imports only MPG", name, units)
	}
	return name, nil
}

// parseFills reads the FUEL RECORDS section. It requires the section's
// header, so a file that lacks it is refused rather than read as a vehicle
// with no fuel, which an import would apply by deleting the vehicle's fills.
// Columns are found by name, so their order and any extra columns do not
// matter.
func parseFills(records [][]string, loc *time.Location) ([]Fill, error) {
	if len(records) == 0 {
		return nil, errors.New("export has no FUEL RECORDS header")
	}
	columns, err := index(records[0], fuelColumns...)
	if err != nil {
		return nil, fmt.Errorf("FUEL RECORDS section: %w", err)
	}
	fills := make([]Fill, 0, len(records)-1)
	for i, row := range records[1:] {
		if len(row) < len(records[0]) {
			return nil, fmt.Errorf("fuel record %d is shorter than its header", i+1)
		}
		field := func(name string) string { return row[columns[name]] }
		fill, err := parseFill(i+1, field, loc)
		if err != nil {
			return nil, fmt.Errorf("fuel record %d: %w", i+1, err)
		}
		fills = append(fills, fill)
	}
	return fills, nil
}

func parseFill(number int, field func(string) string, loc *time.Location) (Fill, error) {
	fill := Fill{
		Number:    number,
		FuelGrade: strings.TrimSpace(field(colOctane)),
		Station:   strings.TrimSpace(field(colLocation)),
		Notes:     field(colNote),
	}
	var err error
	if fill.FilledAt, err = parseDate(field(colDate), loc); err != nil {
		return Fill{}, err
	}
	if fill.Odometer, fill.Rounded, err = parseOdometer(field(colOdometer)); err != nil {
		return Fill{}, err
	}
	if units := field(colUnits); units != "Gal" {
		return Fill{}, fmt.Errorf("%s is %q; Shadetree imports only US gallons (Gal)", colUnits, units)
	}
	volume, err := decimal.ParseScaled(field(colAmount), fuel.VolumeScale)
	if err != nil {
		return Fill{}, fmt.Errorf("%s: %w", colAmount, err)
	}
	if fill.Volume = fuel.Volume(volume); fill.Volume == 0 {
		return Fill{}, fmt.Errorf("%s is not positive", colAmount)
	}
	if fill.UnitPrice, err = optionalScaled[fuel.UnitPrice](field(colUnitPrice), fuel.UnitPriceScale); err != nil {
		return Fill{}, fmt.Errorf("%s: %w", colUnitPrice, err)
	}
	if fill.CostCents, err = optionalScaled[int64](field(colTotal), 2); err != nil {
		return Fill{}, fmt.Errorf("%s: %w", colTotal, err)
	}
	if fill.Partial, err = flag(field(colPartial), "Partial"); err != nil {
		return Fill{}, fmt.Errorf("%s: %w", colPartial, err)
	}
	if fill.FollowsMissedFill, err = flag(field(colReset), "Reset"); err != nil {
		return Fill{}, fmt.Errorf("%s: %w", colReset, err)
	}
	if text := field(colMPG); text != "" {
		mpg, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return Fill{}, fmt.Errorf("%s %q is not a number", colMPG, text)
		}
		fill.MPG = &mpg
	}
	return fill, nil
}

func parseDate(text string, loc *time.Location) (time.Time, error) {
	for _, layout := range dateLayouts {
		if t, err := time.ParseInLocation(layout, text, loc); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("%s %q is not a Road Trip date", colDate, text)
}

// odometerScale is the number of decimal places at which parseOdometer looks
// for a fraction of a mile, and odometerUnit is 10^odometerScale, one mile at
// that scale; Go has no exponent operator for constants, so it is written
// out. Four places cover what Road Trip writes. The scale is the odometer's
// own and does not follow fuel.VolumeScale.
const (
	odometerScale = 4
	odometerUnit  = 10_000
)

// parseOdometer rounds a reading half up to a whole mile and reports
// whether it had a fraction. The fraction is detected at odometerScale
// decimal places, so trailing zeros such as "1000.0" are not a fraction.
func parseOdometer(text string) (miles int64, rounded bool, err error) {
	exact, err := decimal.ParseScaled(text, odometerScale)
	if err != nil {
		return 0, false, fmt.Errorf("%s: %w", colOdometer, err)
	}
	miles, err = decimal.ParseScaled(text, 0)
	if err != nil {
		return 0, false, fmt.Errorf("%s: %w", colOdometer, err)
	}
	return miles, exact%odometerUnit != 0, nil
}

// optionalScaled is decimal.ParseScaled for a value Road Trip may leave
// blank, returned as T.
func optionalScaled[T ~int64](text string, scale int) (*T, error) {
	if text == "" {
		return nil, nil
	}
	value, err := decimal.ParseScaled(text, scale)
	if err != nil {
		return nil, err
	}
	scaled := T(value)
	return &scaled, nil
}

// flag reads one of Road Trip's marker columns, which hold either nothing
// or a single word.
func flag(text, word string) (bool, error) {
	switch text {
	case "":
		return false, nil
	case word:
		return true, nil
	default:
		return false, fmt.Errorf("%q is neither empty nor %q", text, word)
	}
}

// index maps each named column to its position in header. A name that
// appears twice maps to its first position.
func index(header []string, names ...string) (map[string]int, error) {
	positions := make(map[string]int, len(header))
	for i, name := range header {
		if _, ok := positions[name]; !ok {
			positions[name] = i
		}
	}
	columns := make(map[string]int, len(names))
	for _, name := range names {
		position, ok := positions[name]
		if !ok {
			return nil, fmt.Errorf("no %q column", name)
		}
		columns[name] = position
	}
	return columns, nil
}
