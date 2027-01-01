package api

import "testing"

// Describe the stored decimal scale and the input bounds without converting
// the record itself through a floating point representation.
func decimalSchema(t *testing.T, name string) map[string]any {
	t.Helper()
	prop := map[string]any{"type": "number", "multipleOf": 0.0001}
	switch name {
	case "value":
		return map[string]any{"type": "number", "description": "Exact decimal in the original unit. Keep the recorded precision, including zeros."}
	case "wheel_known_km", "wheel_known_miles", "known_km", "known_miles", "recorded_total", "fuel_total", "work_total", "registration_total", "expense_total":
		prop["minimum"] = 0
	case "distance_km":
		prop["minimum"], prop["multipleOf"] = 0, 0.0000000001
		prop["description"] = "Distance between ordered readings within the installation period. Omitted when unknown."
	case "volume":
		prop["exclusiveMinimum"], prop["exclusiveMaximum"] = 0, 100000
	case "first_distance", "interval_distance", "first_interval_odometer":
		prop["exclusiveMinimum"], prop["exclusiveMaximum"] = 0, 10000000000
	case "due_odometer":
		prop["description"] = "Absolute target in distance_unit, rounded to four decimal places after conversion."
	case "front_tire_pressure", "rear_tire_pressure":
		prop["exclusiveMinimum"], prop["exclusiveMaximum"] = 0, 10000
		prop["description"] = "Manufacturer's recommended cold pressure for this axle in tire_pressure_unit. Preserve up to four decimal places. Omit when unknown."
	case "diameter_in", "width_in":
		prop["exclusiveMinimum"], prop["exclusiveMaximum"] = 0, 10000
		prop["description"] = "Rim dimension in inches. Omit when unknown."
	case "offset_mm":
		prop["exclusiveMinimum"], prop["exclusiveMaximum"] = -10000, 10000
		prop["description"] = "Signed wheel offset (ET) in millimeters. Zero is a known offset."
	case "fitted_reading", "reading", "cost", "review_odometer", "amount", "distance_owned", "starting_distance":
		prop["minimum"], prop["exclusiveMaximum"] = 0, 10000000000
		if name == "cost" {
			prop["description"] = "Total paid in major units of the recorded currency."
		}
	case "latitude", "longitude":
		limit := 90
		if name == "longitude" {
			limit = 180
		}
		prop["minimum"], prop["maximum"], prop["multipleOf"] = -limit, limit, 0.000001
		prop["description"] = "Supply both WGS 84 coordinates together."
	case "temperature_c", "elevation_m", "location_accuracy_m":
		prop["multipleOf"] = 0.01
		switch name {
		case "temperature_c":
			prop["exclusiveMinimum"], prop["exclusiveMaximum"] = -1000, 1000
		case "elevation_m":
			prop["exclusiveMinimum"], prop["exclusiveMaximum"] = -1000000, 1000000
		case "location_accuracy_m":
			prop["minimum"], prop["exclusiveMaximum"] = 0, 1000000
		}
	case "unit_price":
		prop["description"] = "Derived cost per pump unit rounded to four decimal places."
	default:
		t.Fatalf("define decimal precision for %s", name)
	}
	return prop
}
