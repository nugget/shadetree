package vehicles_test

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/api/httpjson"
	"github.com/nugget/shadetree/internal/api/vehicles"
	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/civil"
	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/vehicle"
)

func ptr[T any](v T) *T { return &v }

// errAny is a store failure that is not an outage.
var errAny = errors.New("unexpected failure")

// stubStore answers with its vehicles, or fails every call with err. A
// method that finds no vehicle with the requested ID returns
// store.ErrNotFound, and a create returns the first vehicle.
type stubStore struct {
	vehicles []vehicle.Vehicle
	err      error
	calls    *[]storeCall
}

// storeCall is one method call that stubStore saw, other than Vehicles.
type storeCall struct {
	Method  string
	Actor   int64
	ID      int64
	Vehicle vehicle.Fields
}

func (s stubStore) Vehicles(context.Context) ([]vehicle.Vehicle, error) { return s.vehicles, s.err }

func (s stubStore) Vehicle(_ context.Context, id int64) (vehicle.Vehicle, error) {
	s.note(storeCall{Method: "Vehicle", ID: id})
	return s.find(id)
}

func (s stubStore) CreateVehicle(_ context.Context, actor int64, in vehicle.Fields) (vehicle.Vehicle, error) {
	s.note(storeCall{Method: "CreateVehicle", Actor: actor, Vehicle: in})
	if s.err != nil || len(s.vehicles) == 0 {
		return vehicle.Vehicle{}, cmp.Or(s.err, errors.New("stubStore has no vehicle to return"))
	}
	return s.vehicles[0], nil
}

func (s stubStore) ReplaceVehicle(_ context.Context, actor, id int64, in vehicle.Fields) (vehicle.Vehicle, error) {
	s.note(storeCall{Method: "ReplaceVehicle", Actor: actor, ID: id, Vehicle: in})
	return s.find(id)
}

func (s stubStore) DeleteVehicle(_ context.Context, actor, id int64) error {
	s.note(storeCall{Method: "DeleteVehicle", Actor: actor, ID: id})
	_, err := s.find(id)
	return err
}

func (s stubStore) find(id int64) (vehicle.Vehicle, error) {
	if s.err != nil {
		return vehicle.Vehicle{}, s.err
	}
	for _, v := range s.vehicles {
		if v.ID == id {
			return v, nil
		}
	}
	return vehicle.Vehicle{}, store.ErrNotFound
}

func (s stubStore) note(c storeCall) {
	if s.calls != nil {
		*s.calls = append(*s.calls, c)
	}
}

// serve sends one request to the vehicle routes as user 7, as the server
// would after authenticating it, and returns the response and the routes'
// log.
func serve(t *testing.T, s vehicles.Store, method, path, body string, headers ...string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	var log bytes.Buffer
	mux := http.NewServeMux()
	for pattern, route := range vehicles.Routes(s, httpjson.NewResponder(slog.New(slog.NewJSONHandler(&log, nil)))) {
		mux.HandleFunc(pattern, route)
	}
	ctx := account.NewContext(t.Context(), account.Principal{UserID: 7})
	r := httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(body))
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Add(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w, log.String()
}

// day is a date written into a fixture.
func day(text string) *civil.Date { return ptr(civil.MustParse(text)) }

// exampleVehicle is the synthetic vehicle the stub store holds. The store
// hands back times in UTC, so the fixture's are too.
var exampleVehicle = vehicle.Vehicle{ID: 3, Fields: vehicle.Fields{Name: "Example Coupe", ModelYear: ptr(2006),
	Make: "Example", Model: "Coupe", VIN: "EXAMPLEVIN0000001", Plate: "EXM123", DistanceUnit: "mi",
	VolumeUnit: "us_gal", InServiceOn: day("2005-09-01"), AcquiredOn: day("2022-11-14"),
	AcquiredOdometer: ptr(int64(61234)), Details: json.RawMessage(`{"paint": "red"}`), Notes: "n"},
	CreatedAt: time.Date(2026, 1, 2, 9, 4, 5, 0, time.UTC), UpdatedAt: time.Date(2026, 1, 3, 3, 4, 5, 0, time.UTC)}

// exampleVehicleJSON is exampleVehicle as the routes write it.
const exampleVehicleJSON = `{"id":3,"name":"Example Coupe","model_year":2006,"make":"Example","model":"Coupe",` +
	`"vin":"EXAMPLEVIN0000001","plate":"EXM123","distance_unit":"mi","volume_unit":"us_gal",` +
	`"in_service_on":"2005-09-01","acquired_on":"2022-11-14","acquired_odometer":61234,"retired_on":null,` +
	`"details":{"paint":"red"},"notes":"n","import_source":null,"created_at":"2026-01-02T09:04:05Z",` +
	`"updated_at":"2026-01-03T03:04:05Z"}`

func TestVehicleRoutes(t *testing.T) {
	t.Parallel()
	withJSON := []string{"Content-Type", "application/json"}
	vehicles := []vehicle.Vehicle{exampleVehicle}
	tests := []struct {
		name       string
		err        error
		vehicles   []vehicle.Vehicle
		method     string
		path       string
		body       string
		headers    []string
		wantStatus int
		wantBody   string
		wantCalls  []storeCall
	}{
		{name: "list", vehicles: vehicles, method: http.MethodGet, path: "/api/v1/vehicles",
			wantStatus: http.StatusOK, wantBody: `{"vehicles":[` + exampleVehicleJSON + `]}`},
		{name: "list unavailable", err: fmt.Errorf("list vehicles: %w", context.DeadlineExceeded), method: http.MethodGet,
			path: "/api/v1/vehicles", wantStatus: http.StatusServiceUnavailable, wantBody: `{"error":"unavailable"}`},
		{name: "get", vehicles: vehicles, method: http.MethodGet, path: "/api/v1/vehicles/3",
			wantStatus: http.StatusOK, wantBody: exampleVehicleJSON, wantCalls: []storeCall{{Method: "Vehicle", ID: 3}}},
		{name: "get unknown", vehicles: vehicles, method: http.MethodGet, path: "/api/v1/vehicles/4",
			wantStatus: http.StatusNotFound, wantBody: `{"error":"not_found"}`},
		{name: "get a malformed ID", vehicles: vehicles, method: http.MethodGet, path: "/api/v1/vehicles/three",
			wantStatus: http.StatusNotFound, wantBody: `{"error":"not_found"}`},
		{name: "create", vehicles: vehicles, method: http.MethodPost, path: "/api/v1/vehicles", headers: withJSON,
			body: `{"name": "Example Coupe", "model_year": 2006, "make": "Example", "model": "Coupe",
				"vin": "EXAMPLEVIN0000001", "plate": "EXM123", "distance_unit": "mi", "volume_unit": "us_gal",
				"in_service_on": "2005-09-01", "acquired_on": "2022-11-14", "acquired_odometer": 61234,
				"retired_on": "2026-05-01", "details": {"paint": "red"}, "notes": "n"}`,
			wantStatus: http.StatusCreated, wantBody: exampleVehicleJSON,
			wantCalls: []storeCall{{Method: "CreateVehicle", Actor: 7, Vehicle: vehicle.Fields{Name: "Example Coupe",
				ModelYear: ptr(2006), Make: "Example", Model: "Coupe", VIN: "EXAMPLEVIN0000001", Plate: "EXM123",
				DistanceUnit: "mi", VolumeUnit: "us_gal", InServiceOn: day("2005-09-01"), AcquiredOn: day("2022-11-14"),
				AcquiredOdometer: ptr(int64(61234)), RetiredOn: day("2026-05-01"),
				Details: json.RawMessage(`{"paint": "red"}`), Notes: "n"}}}},
		{name: "create with nulls", vehicles: vehicles, method: http.MethodPost, path: "/api/v1/vehicles",
			headers: withJSON, body: `{"name": "Example Coupe", "model_year": null, "in_service_on": null,
				"acquired_odometer": null, "details": null, "distance_unit": "mi", "volume_unit": "us_gal"}`,
			wantStatus: http.StatusCreated,
			// The body's null details reach the store as they were sent;
			// vehicle.Fields.Normalize makes them {}.
			wantCalls: []storeCall{{Method: "CreateVehicle", Actor: 7, Vehicle: vehicle.Fields{Name: "Example Coupe",
				DistanceUnit: "mi", VolumeUnit: "us_gal", Details: json.RawMessage("null")}}}},
		{name: "create refused by the store", err: &check.Error{Field: "vin", Problem: "another vehicle has it"},
			method: http.MethodPost, path: "/api/v1/vehicles", headers: withJSON, body: `{"vin": "EXAMPLEVIN0000001"}`,
			wantStatus: http.StatusBadRequest, wantBody: `{"error":"invalid_request","detail":"vin: another vehicle has it"}`},
		{name: "fractional model year", method: http.MethodPost, path: "/api/v1/vehicles", headers: withJSON,
			body: `{"model_year": 2006.5}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"model_year: must be an integer"}`},
		{name: "unknown key", method: http.MethodPost, path: "/api/v1/vehicles", headers: withJSON,
			body: `{"name": "Example Coupe", "colour": "red"}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"body: unknown field \"colour\""}`},
		{name: "an empty date", method: http.MethodPost, path: "/api/v1/vehicles", headers: withJSON,
			body: `{"name": "Example Coupe", "in_service_on": ""}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"in_service_on: must be a date as YYYY-MM-DD"}`},
		{name: "a number for a date", method: http.MethodPost, path: "/api/v1/vehicles", headers: withJSON,
			body: `{"acquired_on": 20221114}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"acquired_on: must be a date as YYYY-MM-DD"}`},
		{name: "an impossible date", method: http.MethodPost, path: "/api/v1/vehicles", headers: withJSON,
			body: `{"retired_on": "2023-02-29"}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"retired_on: must be a date as YYYY-MM-DD"}`},
		{name: "an id in the body", method: http.MethodPost, path: "/api/v1/vehicles", headers: withJSON,
			body: `{"id": 9, "name": "Example Coupe"}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"body: unknown field \"id\""}`},
		{name: "a repeated key", method: http.MethodPost, path: "/api/v1/vehicles", headers: withJSON,
			body: `{"vin": "EXAMPLEVIN0000001", "vin": "EXAMPLEVIN0000002"}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"vin: is repeated"}`},
		{name: "no content type", method: http.MethodPost, path: "/api/v1/vehicles", body: `{}`,
			wantStatus: http.StatusUnsupportedMediaType, wantBody: `{"error":"unsupported_media_type"}`},
		{name: "replace", vehicles: vehicles, method: http.MethodPut, path: "/api/v1/vehicles/3", headers: withJSON,
			body: `{"name": "Example Coupe", "distance_unit": "km", "volume_unit": "l"}`, wantStatus: http.StatusOK,
			wantBody: exampleVehicleJSON, wantCalls: []storeCall{{Method: "ReplaceVehicle", Actor: 7, ID: 3,
				Vehicle: vehicle.Fields{Name: "Example Coupe", DistanceUnit: "km", VolumeUnit: "l"}}}},
		{name: "replace unknown", vehicles: vehicles, method: http.MethodPut, path: "/api/v1/vehicles/4", headers: withJSON,
			body: `{"name": "Example Coupe"}`, wantStatus: http.StatusNotFound, wantBody: `{"error":"not_found"}`},
		{name: "replace imported", err: store.ErrReadOnly, method: http.MethodPut, path: "/api/v1/vehicles/3",
			headers: withJSON, body: `{"name": "Example Coupe"}`, wantStatus: http.StatusConflict,
			wantBody: `{"error":"read_only","detail":"imported records change only through their importer"}`},
		{name: "delete", vehicles: vehicles, method: http.MethodDelete, path: "/api/v1/vehicles/3",
			wantStatus: http.StatusNoContent, wantCalls: []storeCall{{Method: "DeleteVehicle", Actor: 7, ID: 3}}},
		{name: "delete unknown", vehicles: vehicles, method: http.MethodDelete, path: "/api/v1/vehicles/4",
			wantStatus: http.StatusNotFound, wantBody: `{"error":"not_found"}`},
		{name: "delete imported", err: store.ErrReadOnly, method: http.MethodDelete, path: "/api/v1/vehicles/3",
			wantStatus: http.StatusConflict},
		{name: "delete faults", err: fmt.Errorf("delete vehicle 3: %w", errAny), method: http.MethodDelete,
			path: "/api/v1/vehicles/3", wantStatus: http.StatusInternalServerError,
			wantBody: `{"error":"internal_error"}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var calls []storeCall
			s := stubStore{vehicles: test.vehicles, err: test.err, calls: &calls}
			w, log := serve(t, s, test.method, test.path, test.body, test.headers...)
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
