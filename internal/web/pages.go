package web

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nugget/shadetree/internal/decimal"
	"github.com/nugget/shadetree/internal/fuel"
	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/vehicle"
)

// noValue stands in for a value that is unknown or cannot be computed.
const noValue = "—"

// fleetPage is the fleet template's data. Like the other page types, it
// holds values already formatted for display, so the templates only place
// them and never format numbers, dates, or units.
type fleetPage struct {
	Garage, Title string
	Count         string
	Vehicles      []fleetRow
}

type fleetRow struct {
	ID       int64
	Name     string
	Fills    int
	LastFill string
	Odometer string
	Economy  string
}

func (a *app) fleetPage(ctx context.Context) (fleetPage, error) {
	vehicles, err := a.store.Vehicles(ctx)
	if err != nil {
		return fleetPage{}, err
	}
	page := fleetPage{Garage: a.opts.Garage, Title: "Fleet", Count: vehicleCount(len(vehicles))}
	for _, v := range vehicles {
		fills, err := a.store.Fills(ctx, v.ID)
		if err != nil {
			return fleetPage{}, err
		}
		row := fleetRow{ID: v.ID, Name: v.Name, Fills: len(fills), LastFill: noValue, Odometer: noValue,
			Economy: overall(fills, unitsOf(v))}
		if len(fills) > 0 {
			latest := slices.MaxFunc(fills, func(x, y store.Fill) int { return x.FilledAt.Compare(y.FilledAt) })
			row.LastFill = a.date(latest.FilledAt)
			// Fills come in odometer order, so the last is the highest
			// reading even when it is not the latest by time.
			row.Odometer = groupDigits(strconv.FormatInt(fills[len(fills)-1].Odometer, 10))
		}
		page.Vehicles = append(page.Vehicles, row)
	}
	return page, nil
}

type vehiclePage struct {
	Garage, Title string
	Name          string
	Description   string
	Units         units
	Fills         int
	TotalVolume   string
	TotalCost     string
	Overall       string
	Rows          []fillRow
}

type fillRow struct {
	Date      string
	Odometer  string
	Volume    string
	UnitPrice string
	Cost      string
	Economy   string
	Flags     []string
	Detail    string
	Notes     string
}

// vehiclePage builds a found vehicle's page. The caller looks the vehicle up
// itself, so that only that lookup's [store.ErrNotFound] means a 404.
func (a *app) vehiclePage(ctx context.Context, v vehicle.Vehicle) (vehiclePage, error) {
	fills, err := a.store.Fills(ctx, v.ID)
	if err != nil {
		return vehiclePage{}, err
	}
	u := unitsOf(v)
	economies := fuel.Compute(fuelFills(fills))
	page := vehiclePage{
		Garage: a.opts.Garage, Title: v.Name, Name: v.Name, Description: describe(v, u),
		Units: u, Fills: len(fills), Overall: overall(fills, u),
	}
	var volume, cost int64
	// Walk backward to list the highest odometer reading first; economies
	// shares the fills' odometer-order index.
	for i := len(fills) - 1; i >= 0; i-- {
		fill := fills[i]
		volume += fill.Volume
		row := fillRow{
			Date:      a.date(fill.FilledAt),
			Odometer:  groupDigits(strconv.FormatInt(fill.Odometer, 10)),
			Volume:    threePlaces(fill.Volume, fuel.VolumeScale),
			UnitPrice: noValue,
			Cost:      noValue,
			Economy:   "",
			Detail:    detail(fill),
			Notes:     strings.TrimSpace(fill.Notes),
		}
		if fill.UnitPrice != nil {
			row.UnitPrice = threePlaces(*fill.UnitPrice, unitPriceScale)
		}
		if fill.CostCents != nil {
			cost += *fill.CostCents
			row.Cost = money(*fill.CostCents)
		}
		if economies[i].Valid {
			row.Economy = fmt.Sprintf("%.2f", economies[i].Value)
		}
		if fill.Partial {
			row.Flags = append(row.Flags, "Partial")
		}
		if fill.FollowsMissedFill {
			row.Flags = append(row.Flags, "After a missed fill")
		}
		page.Rows = append(page.Rows, row)
	}
	page.TotalVolume = threePlaces(volume, fuel.VolumeScale)
	page.TotalCost = money(cost)
	return page, nil
}

// vehicleCount is the fleet's lede: the number of vehicles, with the noun
// singular for exactly one.
func vehicleCount(n int) string {
	if n == 1 {
		return "1 vehicle"
	}
	return strconv.Itoa(n) + " vehicles"
}

// units labels a vehicle's distance, volume, and economy. Distance and Volume
// are lowercase for prose; VolumeTitle and Economy head columns and stats.
type units struct {
	Distance, Volume, VolumeTitle, Economy string
}

// unitsOf maps a vehicle's stored units to labels. Any value other than
// kilometers or liters reads as miles or US gallons. Shadetree's writers
// store no others, but the schema does not check, and a page should still
// render a row an importer or psql wrote.
func unitsOf(v vehicle.Vehicle) units {
	u := units{Distance: "mi", Volume: "US gallons", VolumeTitle: "Gallons", Economy: "MPG"}
	if v.DistanceUnit == vehicle.Kilometers {
		u.Distance = "km"
	}
	if v.VolumeUnit == vehicle.Liters {
		u.Volume, u.VolumeTitle = "liters", "Liters"
	}
	switch {
	case v.DistanceUnit == vehicle.Kilometers && v.VolumeUnit == vehicle.Liters:
		u.Economy = "km/L"
	case v.DistanceUnit == vehicle.Kilometers:
		u.Economy = "km/gal"
	case v.VolumeUnit == vehicle.Liters:
		u.Economy = "mi/L"
	}
	return u
}

// describe returns the vehicle page's lede: the model year, make, and model
// that are known, then the units its fuel log is recorded in.
func describe(v vehicle.Vehicle, u units) string {
	var parts []string
	if v.ModelYear != nil {
		parts = append(parts, strconv.Itoa(*v.ModelYear))
	}
	for _, part := range []string{v.Make, v.Model} {
		if part != "" {
			parts = append(parts, part)
		}
	}
	unitText := "Distances in " + u.Distance + ", fuel in " + u.Volume
	if len(parts) == 0 {
		return unitText
	}
	return strings.Join(parts, " ") + ". " + unitText
}

// overall formats a vehicle's economy across all its fills, or noValue when
// no full fill has a baseline. fills must be in odometer order.
func overall(fills []store.Fill, u units) string {
	converted := fuelFills(fills)
	value, ok := fuel.Overall(converted, fuel.Compute(converted))
	if !ok {
		return noValue
	}
	return fmt.Sprintf("%.2f %s", value, u.Economy)
}

func fuelFills(fills []store.Fill) []fuel.Fill {
	converted := make([]fuel.Fill, len(fills))
	for i, f := range fills {
		converted[i] = fuel.Fill{Odometer: f.Odometer, Volume: f.Volume, Partial: f.Partial, FollowsMissedFill: f.FollowsMissedFill}
	}
	return converted
}

// detail summarizes a fill's grade, station, and source. It names only the
// importer from import_source, not the source's record key, and names no
// source when import_source is empty or has an unrecognized prefix.
func detail(f store.Fill) string {
	var parts []string
	for _, part := range []string{strings.TrimSpace(f.FuelGrade), strings.TrimSpace(f.Station)} {
		if part != "" {
			parts = append(parts, part)
		}
	}
	switch {
	case strings.HasPrefix(f.ImportSource, "roadtrip:"):
		parts = append(parts, "from Road Trip")
	case strings.HasPrefix(f.ImportSource, "lubelogger:"):
		parts = append(parts, "from LubeLogger")
	}
	return strings.Join(parts, " · ")
}

// date shows a time in the garage timezone, without the time of day when
// it is midnight, as for sources that record only a date.
func (a *app) date(t time.Time) string {
	local := t.In(a.opts.Location)
	if local.Hour() == 0 && local.Minute() == 0 {
		return local.Format("2006-01-02")
	}
	return local.Format("2006-01-02 15:04")
}

// shownPlaces is the number of decimal places shown for volumes and unit
// prices.
const shownPlaces = 3

// unitPriceScale is the number of decimal places [store.Fill.UnitPrice]
// keeps, as its documentation states; the store does not export its own
// constant for it.
const unitPriceScale = 4

// These fail to compile if a scale falls below shownPlaces, since
// threePlaces would have digits to add rather than drop.
const (
	_ = uint(fuel.VolumeScale - shownPlaces)
	_ = uint(unitPriceScale - shownPlaces)
)

// threePlaces shows v, an integer in units of 10^-scale, to three places,
// rounded half up, with thousands separated. Volumes pass
// [fuel.VolumeScale] and unit prices [unitPriceScale]; scale must be at least
// shownPlaces. v must be non-negative, as Shadetree's writers ensure for
// volumes and unit prices (the schema does not check); the integer rounding is
// wrong for negatives.
func threePlaces(v int64, scale int) string {
	divisor := int64(1)
	for range scale - shownPlaces {
		divisor *= 10
	}
	text := decimal.FormatScaled((v+divisor/2)/divisor, shownPlaces)
	whole, fraction, _ := strings.Cut(text, ".")
	return groupDigits(whole) + "." + fraction
}

// money shows non-negative integer cents as a decimal amount with two places
// and thousands separated, without a currency symbol.
func money(cents int64) string {
	text := decimal.FormatScaled(cents, 2)
	whole, fraction, _ := strings.Cut(text, ".")
	return groupDigits(whole) + "." + fraction
}

// groupDigits separates thousands in the decimal digits of a non-negative
// integer with commas. A sign would be grouped as a digit.
func groupDigits(digits string) string {
	if len(digits) <= 3 {
		return digits
	}
	var b strings.Builder
	lead := len(digits) % 3
	if lead > 0 {
		b.WriteString(digits[:lead])
	}
	for i := lead; i < len(digits); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(digits[i : i+3])
	}
	return b.String()
}
