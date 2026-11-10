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
)

// noValue stands in for a value a fill lacks.
const noValue = "—"

type fleetPage struct {
	Garage, Title string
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
	page := fleetPage{Garage: a.opts.Garage, Title: "Fleet"}
	for _, vehicle := range vehicles {
		fills, err := a.store.Fills(ctx, vehicle.ID)
		if err != nil {
			return fleetPage{}, err
		}
		row := fleetRow{ID: vehicle.ID, Name: vehicle.Name, Fills: len(fills), LastFill: noValue, Odometer: noValue,
			Economy: overall(fills, unitsOf(vehicle))}
		if len(fills) > 0 {
			latest := slices.MaxFunc(fills, func(x, y store.Fill) int { return x.FilledAt.Compare(y.FilledAt) })
			row.LastFill = a.date(latest.FilledAt)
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

func (a *app) vehiclePage(ctx context.Context, id int64) (vehiclePage, error) {
	vehicle, err := a.store.Vehicle(ctx, id)
	if err != nil {
		return vehiclePage{}, err
	}
	fills, err := a.store.Fills(ctx, id)
	if err != nil {
		return vehiclePage{}, err
	}
	u := unitsOf(vehicle)
	economies := fuel.Compute(fuelFills(fills))
	page := vehiclePage{
		Garage: a.opts.Garage, Title: vehicle.Name, Name: vehicle.Name, Description: describe(vehicle, u),
		Units: u, Fills: len(fills), Overall: overall(fills, u),
	}
	var volume, cost int64
	for i := len(fills) - 1; i >= 0; i-- {
		fill := fills[i]
		volume += fill.Volume
		row := fillRow{
			Date:      a.date(fill.FilledAt),
			Odometer:  groupDigits(strconv.FormatInt(fill.Odometer, 10)),
			Volume:    threePlaces(fill.Volume),
			UnitPrice: noValue,
			Cost:      noValue,
			Economy:   "",
			Detail:    detail(fill),
			Notes:     strings.TrimSpace(fill.Notes),
		}
		if fill.UnitPrice != nil {
			row.UnitPrice = threePlaces(*fill.UnitPrice)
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
	page.TotalVolume = threePlaces(volume)
	page.TotalCost = money(cost)
	return page, nil
}

// units labels a vehicle's distance, volume, and economy.
type units struct {
	Distance, Volume, VolumeTitle, Economy string
}

func unitsOf(v store.Vehicle) units {
	u := units{Distance: "mi", Volume: "US gallons", VolumeTitle: "Gallons", Economy: "MPG"}
	if v.DistanceUnit == "km" {
		u.Distance = "km"
	}
	if v.VolumeUnit == "l" {
		u.Volume, u.VolumeTitle = "liters", "Liters"
	}
	switch {
	case v.DistanceUnit == "km" && v.VolumeUnit == "l":
		u.Economy = "km/L"
	case v.DistanceUnit == "km":
		u.Economy = "km/gal"
	case v.VolumeUnit == "l":
		u.Economy = "mi/L"
	}
	return u
}

func describe(v store.Vehicle, u units) string {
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

// detail summarizes a fill's grade, station, and source.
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

// threePlaces shows a value scaled by 10^4 to three places, rounded half up.
func threePlaces(v int64) string {
	text := decimal.FormatScaled((v+5)/10, 3)
	whole, fraction, _ := strings.Cut(text, ".")
	return groupDigits(whole) + "." + fraction
}

func money(cents int64) string {
	text := decimal.FormatScaled(cents, 2)
	whole, fraction, _ := strings.Cut(text, ".")
	return groupDigits(whole) + "." + fraction
}

// groupDigits separates thousands in a non-negative integer with commas.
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
