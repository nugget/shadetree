package web_test

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/fuel"
	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/vehicle"
	"github.com/nugget/shadetree/internal/web"
)

// memoryStore is a synthetic, in-memory [web.Store] with one vehicle.
type memoryStore struct {
	vehicle vehicle.Vehicle
	fills   []fuel.Fill // in odometer order
}

// Ping always succeeds, since memory needs no database.
func (memoryStore) Ping(context.Context) error { return nil }

func (m memoryStore) Vehicles(context.Context) ([]vehicle.Vehicle, error) {
	return []vehicle.Vehicle{m.vehicle}, nil
}

func (m memoryStore) Vehicle(_ context.Context, id int64) (vehicle.Vehicle, error) {
	if id != m.vehicle.ID {
		return vehicle.Vehicle{}, store.ErrNotFound
	}
	return m.vehicle, nil
}

func (m memoryStore) Fills(_ context.Context, vehicleID int64) ([]fuel.Fill, error) {
	if vehicleID != m.vehicle.ID {
		return nil, nil
	}
	return m.fills, nil
}

// memoryAccounts knows one session, whose secret is "example-session", and
// refuses everything else.
type memoryAccounts struct{}

func (memoryAccounts) SignIn(context.Context, string, string) (account.Started, error) {
	return account.Started{}, account.ErrSignInFailed
}

func (memoryAccounts) Session(_ context.Context, secret string) (account.Principal, time.Time, error) {
	if secret != "example-session" {
		return account.Principal{}, time.Time{}, account.ErrInvalidSession
	}
	return account.Principal{UserID: 1, Username: "example"}, time.Now().Add(account.SessionLifetime), nil
}

func (memoryAccounts) EndSession(context.Context, string) error { return nil }

func (memoryAccounts) PasswordLink(context.Context, string) (string, error) {
	return "", account.ErrInvalidLink
}

func (memoryAccounts) SetPassword(context.Context, string, string) (string, error) {
	return "", account.ErrInvalidLink
}

// ExampleNew serves a vehicle's fuel log from an in-memory Store to a
// browser with a session, and sends one without a session to sign in.
// Volumes are in 10^-4 of a US gallon, so 100000 is 10 gallons; 300 miles on
// the second full fill gives 30 MPG.
func ExampleNew() {
	s := memoryStore{
		vehicle: vehicle.Vehicle{ID: 1, Fields: vehicle.Fields{Name: "Example Coupe", DistanceUnit: "mi", VolumeUnit: "us_gal"}},
		fills: []fuel.Fill{
			{ID: 1, Fields: fuel.Fields{FilledAt: time.Date(2024, 3, 1, 18, 0, 0, 0, time.UTC), Odometer: 1000, Volume: 100000}},
			{ID: 2, Fields: fuel.Fields{FilledAt: time.Date(2024, 3, 8, 18, 0, 0, 0, time.UTC), Odometer: 1300, Volume: 100000}},
		},
	}
	handler, err := web.New(s, memoryAccounts{}, web.Options{Garage: "Example Garage", Location: time.UTC},
		slog.New(slog.DiscardHandler))
	if err != nil {
		fmt.Println("New:", err)
		return
	}

	for _, secret := range []string{"", "example-session"} {
		request := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/vehicles/1", nil)
		if secret != "" {
			request.Header.Set("Cookie", "__Host-shadetree="+secret)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		body := recorder.Body.String()
		fmt.Printf("%d %q %v\n", recorder.Code, recorder.Header().Get("Location"), strings.Contains(body, "<dd>30.00 MPG</dd>"))
	}
	// Output:
	// 303 "/signin?next=%2Fvehicles%2F1" false
	// 200 "" true
}
