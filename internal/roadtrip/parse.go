// Package roadtrip imports fuel history from Road Trip MPG CSV exports, one
// file per vehicle, and checks Shadetree's MPG against Road Trip's own.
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

// Export is one vehicle's Road Trip CSV export.
type Export struct {
	// Vehicle is the vehicle's name in Road Trip, trimmed.
	Vehicle string
	// Fills are the FUEL RECORDS rows in file order.
	Fills []Fill
}

// Fill is one Road Trip fuel record in Shadetree's units: miles and US
// gallons.
type Fill struct {
	// Number is the record's position among the export's fuel records,
	// from 1.
	Number   int
	FilledAt time.Time
	Odometer int64
	// Rounded reports that Road Trip's odometer reading had a fraction,
	// which Odometer rounds half up.
	Rounded bool
	// Volume is in units of 10^-fuel.VolumeScale gallons.
	Volume int64
	// UnitPrice is in units of 10^-4 of the currency, or nil when Road
	// Trip has none.
	UnitPrice *int64
	// CostCents is nil when Road Trip has no total price.
	CostCents         *int64
	Partial           bool
	FollowsMissedFill bool
	FuelGrade         string
	Station           string
	Notes             string
	// MPG is Road Trip's own figure, or nil when it has none.
	MPG *float64
}

// signature starts the first line of every Road Trip CSV export.
const signature = "ROAD TRIP CSV"

// sections are the headings that start each part of an export.
var sections = map[string]bool{
	"FUEL RECORDS": true, "MAINTENANCE RECORDS": true, "ROAD TRIPS": true,
	"VEHICLE": true, "TIRE LOG": true, "VALUATIONS": true,
}

// Fuel record columns that Shadetree reads.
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

var fuelColumns = []string{
	colOdometer, colDate, colAmount, colUnits, colUnitPrice, colTotal,
	colPartial, colMPG, colNote, colOctane, colLocation, colReset,
}

// Road Trip writes dates as naive local times, sometimes without a time.
var dateLayouts = []string{"2006-1-2 15:04", "2006-1-2"}

// Parse reads one export. Naive dates are read in loc, the garage timezone,
// and a date without a time as midnight. Errors name the fuel record by its
// number, never its location or note.
func Parse(r io.Reader, loc *time.Location) (Export, error) {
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
	if fill.Volume, err = decimal.ParseScaled(field(colAmount), fuel.VolumeScale); err != nil {
		return Fill{}, fmt.Errorf("%s: %w", colAmount, err)
	}
	if fill.Volume == 0 {
		return Fill{}, fmt.Errorf("%s is not positive", colAmount)
	}
	if fill.UnitPrice, err = optionalScaled(field(colUnitPrice), 4); err != nil {
		return Fill{}, fmt.Errorf("%s: %w", colUnitPrice, err)
	}
	if fill.CostCents, err = optionalScaled(field(colTotal), 2); err != nil {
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

// parseOdometer rounds a reading half up to a whole mile and reports
// whether it had a fraction.
func parseOdometer(text string) (miles int64, rounded bool, err error) {
	exact, err := decimal.ParseScaled(text, fuel.VolumeScale)
	if err != nil {
		return 0, false, fmt.Errorf("%s: %w", colOdometer, err)
	}
	miles, err = decimal.ParseScaled(text, 0)
	if err != nil {
		return 0, false, fmt.Errorf("%s: %w", colOdometer, err)
	}
	return miles, exact%10_000 != 0, nil
}

// optionalScaled is decimal.ParseScaled for a value Road Trip may leave
// blank.
func optionalScaled(text string, scale int) (*int64, error) {
	if text == "" {
		return nil, nil
	}
	value, err := decimal.ParseScaled(text, scale)
	if err != nil {
		return nil, err
	}
	return &value, nil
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

// index maps each named column to its position in header.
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
