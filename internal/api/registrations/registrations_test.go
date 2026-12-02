package registrations_test

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/api/httpjson"
	"github.com/nugget/shadetree/internal/api/registrations"
	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/civil"
	"github.com/nugget/shadetree/internal/registration"
	"github.com/nugget/shadetree/internal/store"
)

// storeCall is one method call that stubStore saw.
type storeCall struct {
	Method string
	Actor  int64
	// ID is the registration's ID, or the vehicle's for Registrations.
	ID    int64
	Input registration.Fields
}

// stubStore answers with its registrations, or fails every call with err.
// A method that finds no registration with the requested ID returns
// store.ErrNotFound, and a create returns the first registration.
type stubStore struct {
	registrations []registration.Registration
	err           error
	calls         *[]storeCall
}

func (s stubStore) Registrations(_ context.Context, vehicleID int64) ([]registration.Registration, error) {
	s.note(storeCall{Method: "Registrations", ID: vehicleID})
	return s.registrations, s.err
}

func (s stubStore) Registration(_ context.Context, id int64) (registration.Registration, error) {
	s.note(storeCall{Method: "Registration", ID: id})
	return s.find(id)
}

func (s stubStore) CreateRegistration(_ context.Context, actor int64, f registration.Fields) (
	registration.Registration, error) {
	s.note(storeCall{Method: "CreateRegistration", Actor: actor, Input: f})
	if s.err != nil || len(s.registrations) == 0 {
		return registration.Registration{}, cmp.Or(s.err, errors.New("stubStore has no registration to return"))
	}
	return s.registrations[0], nil
}

func (s stubStore) ReplaceRegistration(_ context.Context, actor, id int64, f registration.Fields) (
	registration.Registration, error) {
	s.note(storeCall{Method: "ReplaceRegistration", Actor: actor, ID: id, Input: f})
	return s.find(id)
}

func (s stubStore) DeleteRegistration(_ context.Context, actor, id int64) error {
	s.note(storeCall{Method: "DeleteRegistration", Actor: actor, ID: id})
	_, err := s.find(id)
	return err
}

func (s stubStore) find(id int64) (registration.Registration, error) {
	if s.err != nil {
		return registration.Registration{}, s.err
	}
	for _, r := range s.registrations {
		if r.ID == id {
			return r, nil
		}
	}
	return registration.Registration{}, store.ErrNotFound
}

func (s stubStore) note(c storeCall) {
	if s.calls != nil {
		*s.calls = append(*s.calls, c)
	}
}

func day(text string) *civil.Date { d := civil.MustParse(text); return &d }

// exampleRegistration is the synthetic registration the stub store holds,
// a renewal paid ahead of its period.
var exampleRegistration = registration.Registration{ID: 5, Fields: registration.Fields{VehicleID: 1,
	Jurisdiction: "US-TX", Plate: "EXM123", Class: "passenger", StartsOn: civil.MustParse("2026-02-01"),
	IssuedOn: day("2025-11-07"), ExpiresOn: day("2027-01-31"), Details: json.RawMessage(`{}`)},
	CreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), UpdatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}

// exampleJSON is exampleRegistration as the routes write it.
const exampleJSON = `{"id":5,"vehicle_id":1,"jurisdiction":"US-TX","plate":"EXM123","class":"passenger",` +
	`"starts_on":"2026-02-01","issued_on":"2025-11-07","expires_on":"2027-01-31","cost_cents":null,"details":{},` +
	`"notes":"","import_source":null,"created_at":"2026-01-02T03:04:05Z","updated_at":"2026-01-02T03:04:05Z"}`

func TestRegistrationRoutes(t *testing.T) {
	t.Parallel()
	asJSON := []string{"Content-Type", "application/json"}
	tests := []struct {
		name, method, path, body string
		err                      error
		status                   int
		// want is the whole body, or empty to check only the status.
		want string
		// calls is what the store must have been asked, when not nil.
		calls []storeCall
	}{
		{name: "list", method: http.MethodGet, path: "/api/v1/registrations", status: http.StatusOK,
			want: `{"registrations":[` + exampleJSON + `]}`, calls: []storeCall{{Method: "Registrations"}}},
		{name: "list one vehicle's", method: http.MethodGet, path: "/api/v1/registrations?vehicle_id=3",
			status: http.StatusOK, calls: []storeCall{{Method: "Registrations", ID: 3}}},
		{name: "list with a bad vehicle", method: http.MethodGet, path: "/api/v1/registrations?vehicle_id=x",
			status: http.StatusBadRequest,
			want:   `{"error":"invalid_request","detail":"vehicle_id: must be a positive integer"}`, calls: []storeCall{}},
		{name: "get", method: http.MethodGet, path: "/api/v1/registrations/5", status: http.StatusOK, want: exampleJSON},
		{name: "get unknown", method: http.MethodGet, path: "/api/v1/registrations/6", status: http.StatusNotFound,
			want: `{"error":"not_found"}`},
		{name: "create", method: http.MethodPost, path: "/api/v1/registrations",
			body: `{"vehicle_id": 1, "jurisdiction": "US-TX", "starts_on": "2026-02-01", "issued_on": "2025-11-07",
				"expires_on": "2027-01-31"}`,
			status: http.StatusCreated, want: exampleJSON,
			calls: []storeCall{{Method: "CreateRegistration", Actor: 7, Input: registration.Fields{VehicleID: 1,
				Jurisdiction: "US-TX", StartsOn: civil.MustParse("2026-02-01"), IssuedOn: day("2025-11-07"),
				ExpiresOn: day("2027-01-31")}}}},
		{name: "create refused by the store", err: &check.Error{Field: "starts_on", Problem: "is required"},
			method: http.MethodPost, path: "/api/v1/registrations", body: `{"vehicle_id": 1}`,
			status: http.StatusBadRequest, want: `{"error":"invalid_request","detail":"starts_on: is required"}`},
		{name: "a date in another form", method: http.MethodPost, path: "/api/v1/registrations",
			body: `{"vehicle_id": 1, "starts_on": "02/01/2026"}`, status: http.StatusBadRequest,
			want: `{"error":"invalid_request","detail":"starts_on: must be a date as YYYY-MM-DD"}`, calls: []storeCall{}},
		{name: "replace", method: http.MethodPut, path: "/api/v1/registrations/5",
			body: `{"vehicle_id": 1, "jurisdiction": "US-TX", "starts_on": "2026-02-01"}`, status: http.StatusOK,
			calls: []storeCall{{Method: "ReplaceRegistration", Actor: 7, ID: 5, Input: registration.Fields{VehicleID: 1,
				Jurisdiction: "US-TX", StartsOn: civil.MustParse("2026-02-01")}}}},
		{name: "replace imported", err: store.ErrReadOnly, method: http.MethodPut, path: "/api/v1/registrations/5",
			body: `{"vehicle_id": 1}`, status: http.StatusConflict,
			want: `{"error":"read_only","detail":"imported records change only through their importer"}`},
		{name: "delete", method: http.MethodDelete, path: "/api/v1/registrations/5", status: http.StatusNoContent,
			calls: []storeCall{{Method: "DeleteRegistration", Actor: 7, ID: 5}}},
		{name: "delete unknown", method: http.MethodDelete, path: "/api/v1/registrations/6",
			status: http.StatusNotFound},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			calls := []storeCall{}
			s := stubStore{registrations: []registration.Registration{exampleRegistration}, err: test.err, calls: &calls}
			mux := http.NewServeMux()
			for pattern, route := range registrations.Routes(s, httpjson.NewResponder(slog.New(slog.DiscardHandler))) {
				mux.HandleFunc(pattern, route)
			}
			ctx := account.NewContext(t.Context(), account.Principal{UserID: 7})
			r := httptest.NewRequestWithContext(ctx, test.method, test.path, strings.NewReader(test.body))
			r.Header.Set(asJSON[0], asJSON[1])
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			got := strings.TrimSpace(w.Body.String())
			if w.Code != test.status || (test.want != "" && got != test.want) {
				t.Fatalf("%s %s = %d %s, want %d %s", test.method, test.path, w.Code, got, test.status, test.want)
			}
			if test.status == http.StatusCreated && w.Header().Get("Location") != "/api/v1/registrations/5" {
				t.Errorf("Location = %q, want /api/v1/registrations/5", w.Header().Get("Location"))
			}
			if test.calls != nil && !reflect.DeepEqual(calls, test.calls) {
				t.Errorf("store calls = %+v\nwant %+v", calls, test.calls)
			}
		})
	}
}
