package lubelogger_test

import (
	"fmt"
	"os"

	"github.com/nugget/shadetree/internal/lubelogger"
)

// ExampleReport_Write prints the reconciliation table that
// `shadetree import lubelogger` shows after an import, with cost in dollars.
// The second vehicle is one whose LubeLogger fuel records are all Road Trip
// copies, which Import reports with no fills and "0.0000" gallons.
func ExampleReport_Write() {
	report := lubelogger.Report{Vehicles: []lubelogger.VehicleReport{
		{Name: "1999 Example Roadster", Fills: 2, Volume: "15.6250", CostCents: 3543, SyncedCopies: 2},
		{Name: "LubeLogger vehicle 2", Fills: 0, Volume: "0.0000", CostCents: 0, SyncedCopies: 1},
	}}
	if err := report.Write(os.Stdout); err != nil {
		fmt.Println(err)
	}
	// Output:
	// VEHICLE                FILLS  GALLONS  COST   SYNCED COPIES SKIPPED
	// 1999 Example Roadster  2      15.6250  35.43  2
	// LubeLogger vehicle 2   0      0.0000   0.00   1
	// Totals: vehicles 2, fills 2, synced copies skipped 3.
}
