package roadtrip_test

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/nugget/shadetree/internal/roadtrip"
)

// A minimal synthetic export: Road Trip's signature line, the FUEL RECORDS
// columns that Parse reads, and the VEHICLE section. Real exports have more
// columns and sections, which Parse ignores.
const exampleExport = `ROAD TRIP CSV ",."
FUEL RECORDS
Odometer (mi),Date,Fill Amount,Fill Units,Price per Unit,Total Price,Partial Fill,MPG,Note,Octane,Location,Reset
1000,2024-3-1 8:00,10.1255,Gal,3.459,35.02,,,First fill,91 Octane,Example Station,Reset
1300.5,2024-3-8,10,Gal,,,Partial,30.1,,,,

VEHICLE
Name,Units
Test Roadster,MPG
`

func ExampleParse() {
	garage := time.FixedZone("garage", -6*60*60)
	export, err := roadtrip.Parse(strings.NewReader(exampleExport), garage)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(export.Vehicle)
	for _, fill := range export.Fills {
		fmt.Printf("#%d %s odometer=%d rounded=%t volume=%d partial=%t missed=%t",
			fill.Number, fill.FilledAt.Format(time.RFC3339), fill.Odometer, fill.Rounded,
			fill.Volume, fill.Partial, fill.FollowsMissedFill)
		if fill.CostCents != nil {
			fmt.Printf(" cost=%d", *fill.CostCents)
		}
		if fill.MPG != nil {
			fmt.Printf(" roadtrip_mpg=%g", *fill.MPG)
		}
		fmt.Println()
	}
	// Output:
	// Test Roadster
	// #1 2024-03-01T08:00:00-06:00 odometer=1000 rounded=false volume=101255 partial=false missed=true cost=3502
	// #2 2024-03-08T00:00:00-06:00 odometer=1301 rounded=true volume=100000 partial=true missed=false roadtrip_mpg=30.1
}

func ExampleReadMapping() {
	mapping, err := roadtrip.ReadMapping(strings.NewReader(
		`{"Test Roadster": 1, " Old Hatch ": "roadtrip-only"}`))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(mapping["Test Roadster"], mapping["Old Hatch"])

	_, err = roadtrip.ReadMapping(strings.NewReader(`{"Test Roadster": "skip"}`))
	fmt.Println(err)
	// Output:
	// 1 0
	// vehicle mapping: "Test Roadster" must map to a LubeLogger vehicle ID or "roadtrip-only"
}

func ExampleReport_Write() {
	roadTrip := 31.0
	report := roadtrip.Report{Vehicles: []roadtrip.VehicleReport{
		{RoadTrip: "Old Hatch", Vehicle: "Old Hatch", Fills: 2, Volume: "18.0000", MPGChecked: 1},
		{RoadTrip: "Test Roadster", Vehicle: "1999 Example Roadster", Fills: 8, Volume: "59.0000",
			CostCents: 6510, MPGChecked: 3, MPGDifferent: []roadtrip.Difference{
				{Fill: 7, Odometer: 2500, RoadTrip: &roadTrip, Shadetree: 29.9},
			}},
	}}
	if err := report.Write(os.Stdout); err != nil {
		fmt.Println(err)
	}
	// Output:
	// ROAD TRIP VEHICLE  SHADETREE VEHICLE      FILLS  GALLONS  COST   MPG CHECKED  MPG DIFFERENT
	// Old Hatch          Old Hatch              2      18.0000  0.00   1            0
	// Test Roadster      1999 Example Roadster  8      59.0000  65.10  3            1
	// Totals: vehicles 2, fills 10, MPG checked 4, MPG different 1.
	// MPG differs: Test Roadster fuel record 7 at 2500 mi: Road Trip 31, Shadetree 29.9000
}
