package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/store"
)

// exampleVehicle is the synthetic vehicle the stub store holds.
var exampleVehicle = store.Vehicle{ID: 3, Name: "Example Coupe", ModelYear: ptr(2006), Make: "Example", Model: "Coupe",
	VIN: "EXAMPLEVIN0000001", Plate: "EXM123", DistanceUnit: "mi", VolumeUnit: "us_gal", InServiceOn: "2005-09-01",
	AcquiredOn: "2022-11-14", AcquiredOdometer: ptr(int64(61234)), Details: json.RawMessage(`{"paint": "red"}`),
	Notes: "n", CreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("UTC-6", -6*60*60)),
	UpdatedAt: time.Date(2026, 1, 3, 3, 4, 5, 0, time.UTC)}

// exampleVehicleJSON is exampleVehicle as the routes write it, with times in
// UTC.
const exampleVehicleJSON = `{"id":3,"name":"Example Coupe","model_year":2006,"make":"Example","model":"Coupe",` +
	`"vin":"EXAMPLEVIN0000001","plate":"EXM123","distance_unit":"mi","volume_unit":"us_gal",` +
	`"in_service_on":"2005-09-01","acquired_on":"2022-11-14","acquired_odometer":61234,"retired_on":null,` +
	`"details":{"paint":"red"},"notes":"n","import_source":null,"created_at":"2026-01-02T09:04:05Z",` +
	`"updated_at":"2026-01-03T03:04:05Z"}`

func TestVehicleRoutes(t *testing.T) {
	t.Parallel()
	auth := []string{"Authorization", "Bearer " + goodToken}
	withJSON := append(append([]string{}, auth...), "Content-Type", "application/json")
	vehicles := []store.Vehicle{exampleVehicle}
	tests := []struct {
		name       string
		err        error
		vehicles   []store.Vehicle
		method     string
		path       string
		body       string
		headers    []string
		wantStatus int
		wantBody   string
		wantCalls  []storeCall
	}{
		{name: "list", vehicles: vehicles, method: http.MethodGet, path: "/api/v1/vehicles", headers: auth,
			wantStatus: http.StatusOK, wantBody: `{"vehicles":[` + exampleVehicleJSON + `]}`},
		{name: "list unavailable", err: fmt.Errorf("list vehicles: %w", context.DeadlineExceeded), method: http.MethodGet,
			path: "/api/v1/vehicles", headers: auth, wantStatus: http.StatusServiceUnavailable, wantBody: `{"error":"unavailable"}`},
		{name: "get", vehicles: vehicles, method: http.MethodGet, path: "/api/v1/vehicles/3", headers: auth,
			wantStatus: http.StatusOK, wantBody: exampleVehicleJSON, wantCalls: []storeCall{{Method: "Vehicle", ID: 3}}},
		{name: "get unknown", vehicles: vehicles, method: http.MethodGet, path: "/api/v1/vehicles/4", headers: auth,
			wantStatus: http.StatusNotFound, wantBody: `{"error":"not_found"}`},
		{name: "get a malformed ID", vehicles: vehicles, method: http.MethodGet, path: "/api/v1/vehicles/three",
			headers: auth, wantStatus: http.StatusNotFound, wantBody: `{"error":"not_found"}`},
		{name: "create", vehicles: vehicles, method: http.MethodPost, path: "/api/v1/vehicles", headers: withJSON,
			body: `{"name": "Example Coupe", "model_year": 2006, "make": "Example", "model": "Coupe",
				"vin": "EXAMPLEVIN0000001", "plate": "EXM123", "distance_unit": "mi", "volume_unit": "us_gal",
				"in_service_on": "2005-09-01", "acquired_on": "2022-11-14", "acquired_odometer": 61234,
				"retired_on": "2026-05-01", "details": {"paint": "red"}, "notes": "n"}`,
			wantStatus: http.StatusCreated, wantBody: exampleVehicleJSON,
			wantCalls: []storeCall{{Method: "CreateVehicle", Actor: 7, Vehicle: store.VehicleInput{Name: "Example Coupe",
				ModelYear: ptr(2006), Make: "Example", Model: "Coupe", VIN: "EXAMPLEVIN0000001", Plate: "EXM123",
				DistanceUnit: "mi", VolumeUnit: "us_gal", InServiceOn: "2005-09-01", AcquiredOn: "2022-11-14",
				AcquiredOdometer: ptr(int64(61234)), RetiredOn: "2026-05-01",
				Details: json.RawMessage(`{"paint": "red"}`), Notes: "n"}}}},
		{name: "create with nulls", vehicles: vehicles, method: http.MethodPost, path: "/api/v1/vehicles",
			headers: withJSON, body: `{"name": "Example Coupe", "model_year": null, "in_service_on": null,
				"acquired_odometer": null, "details": null, "distance_unit": "mi", "volume_unit": "us_gal"}`,
			wantStatus: http.StatusCreated,
			wantCalls: []storeCall{{Method: "CreateVehicle", Actor: 7, Vehicle: store.VehicleInput{Name: "Example Coupe",
				DistanceUnit: "mi", VolumeUnit: "us_gal"}}}},
		{name: "create refused by the store", err: &store.ValidationError{Field: "vin", Problem: "another vehicle has it"},
			method: http.MethodPost, path: "/api/v1/vehicles", headers: withJSON, body: `{"vin": "EXAMPLEVIN0000001"}`,
			wantStatus: http.StatusBadRequest, wantBody: `{"error":"invalid_request","detail":"vin: another vehicle has it"}`},
		{name: "fractional model year", method: http.MethodPost, path: "/api/v1/vehicles", headers: withJSON,
			body: `{"model_year": 2006.5}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"model_year: must be an integer"}`},
		{name: "unknown key", method: http.MethodPost, path: "/api/v1/vehicles", headers: withJSON,
			body: `{"name": "Example Coupe", "colour": "red"}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"body: unknown field \"colour\""}`},
		{name: "no content type", method: http.MethodPost, path: "/api/v1/vehicles", headers: auth, body: `{}`,
			wantStatus: http.StatusUnsupportedMediaType, wantBody: `{"error":"unsupported_media_type"}`},
		{name: "replace", vehicles: vehicles, method: http.MethodPut, path: "/api/v1/vehicles/3", headers: withJSON,
			body: `{"name": "Example Coupe", "distance_unit": "km", "volume_unit": "l"}`, wantStatus: http.StatusOK,
			wantBody: exampleVehicleJSON, wantCalls: []storeCall{{Method: "ReplaceVehicle", Actor: 7, ID: 3,
				Vehicle: store.VehicleInput{Name: "Example Coupe", DistanceUnit: "km", VolumeUnit: "l"}}}},
		{name: "replace unknown", vehicles: vehicles, method: http.MethodPut, path: "/api/v1/vehicles/4", headers: withJSON,
			body: `{"name": "Example Coupe"}`, wantStatus: http.StatusNotFound, wantBody: `{"error":"not_found"}`},
		{name: "replace imported", err: store.ErrReadOnly, method: http.MethodPut, path: "/api/v1/vehicles/3",
			headers: withJSON, body: `{"name": "Example Coupe"}`, wantStatus: http.StatusConflict,
			wantBody: `{"error":"read_only","detail":"imported records change only through their importer"}`},
		{name: "delete", vehicles: vehicles, method: http.MethodDelete, path: "/api/v1/vehicles/3", headers: auth,
			wantStatus: http.StatusNoContent, wantCalls: []storeCall{{Method: "DeleteVehicle", Actor: 7, ID: 3}}},
		{name: "delete unknown", vehicles: vehicles, method: http.MethodDelete, path: "/api/v1/vehicles/4", headers: auth,
			wantStatus: http.StatusNotFound, wantBody: `{"error":"not_found"}`},
		{name: "delete imported", err: store.ErrReadOnly, method: http.MethodDelete, path: "/api/v1/vehicles/3",
			headers: auth, wantStatus: http.StatusConflict},
		{name: "delete faults", err: fmt.Errorf("delete vehicle 3: %w", errAny), method: http.MethodDelete,
			path: "/api/v1/vehicles/3", headers: auth, wantStatus: http.StatusInternalServerError,
			wantBody: `{"error":"internal_error"}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var calls []storeCall
			s := stubStore{vehicles: test.vehicles, err: test.err, calls: &calls}
			w, log := callWithBody(t, stubAuth{}, s, test.method, test.path, test.body, test.headers...)
			if w.Code != test.wantStatus {
				t.Fatalf("%s %s = %d, want %d; body %s", test.method, test.path, w.Code, test.wantStatus, w.Body.String())
			}
			if got := strings.TrimSpace(w.Body.String()); test.wantBody != "" && got != test.wantBody {
				t.Errorf("body = %s\nwant %s", got, test.wantBody)
			}
			if test.wantStatus == http.StatusNoContent && w.Body.Len() != 0 {
				t.Errorf("204 response has a body: %q", w.Body.String())
			}
			if test.wantStatus == http.StatusCreated && w.Header().Get("Location") != "/api/v1/vehicles/3" {
				t.Errorf("Location = %q, want /api/v1/vehicles/3", w.Header().Get("Location"))
			}
			if test.wantCalls != nil && !reflect.DeepEqual(calls, test.wantCalls) {
				t.Errorf("store calls = %+v\nwant %+v", calls, test.wantCalls)
			}
			// Neither the VIN nor the plate reaches the log.
			if strings.Contains(log, "EXAMPLEVIN") || strings.Contains(log, "EXM123") {
				t.Errorf("log holds vehicle details:\n%s", log)
			}
		})
	}
}
