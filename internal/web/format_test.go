package web

import (
	"testing"

	"github.com/nugget/shadetree/internal/fuel"
	"github.com/nugget/shadetree/internal/vehicle"
)

func TestFormatting(t *testing.T) {
	t.Parallel()
	tests := []struct{ got, want string }{
		{groupDigits("0"), "0"},
		{groupDigits("999"), "999"},
		{groupDigits("1000"), "1,000"},
		{groupDigits("45678"), "45,678"},
		{groupDigits("1234567"), "1,234,567"},
		{threePlaces(101255, 4), "10.126"},
		{threePlaces(101245, 4), "10.125"},
		{threePlaces(45617285, 4), "4,561.729"},
		{threePlaces(4, 4), "0.000"},
		{threePlaces(34595, fuel.UnitPriceScale), "3.460"},
		{threePlaces(12345, shownPlaces), "12.345"},
		{threePlaces(123456, shownPlaces+2), "1.235"},
		{money(1617474), "16,174.74"},
		{money(5), "0.05"},
		{unitsOf(vehicle.Vehicle{Fields: vehicle.Fields{DistanceUnit: "mi", VolumeUnit: "us_gal"}}).Economy, "MPG"},
		{unitsOf(vehicle.Vehicle{Fields: vehicle.Fields{DistanceUnit: "km", VolumeUnit: "l"}}).Economy, "km/L"},
		{unitsOf(vehicle.Vehicle{Fields: vehicle.Fields{DistanceUnit: "km", VolumeUnit: "l"}}).VolumeTitle, "Liters"},
	}
	for i, test := range tests {
		if test.got != test.want {
			t.Errorf("case %d = %q, want %q", i, test.got, test.want)
		}
	}
}
