package store_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/civil"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/registration"
	"github.com/nugget/shadetree/internal/store"
)

// period is a synthetic registration period for vehicle 1, issued on the
// day it starts.
func period(starts, expires string) registration.Fields {
	return registration.Fields{VehicleID: 1, Jurisdiction: "US-TX", Plate: "EXM123", Class: "passenger",
		StartsOn: civil.MustParse(starts), IssuedOn: day(starts), ExpiresOn: day(expires),
		CostCents: ptr(int64(7450)), Details: json.RawMessage(`{"sticker": "S-1"}`)}
}

func TestRegistrationLifecycle(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := dbtest.NewPool(t)
	alice := seedWorkRecordFixtures(t, pool)
	s := store.New(pool)
	if none, err := s.Registrations(ctx, 0); err != nil || none == nil || len(none) != 0 {
		t.Fatalf("Registrations() with none = %#v, %v; want an empty slice", none, err)
	}

	first, err := s.CreateRegistration(ctx, alice, period("2025-02-01", "2026-01-31"))
	if err != nil {
		t.Fatalf("CreateRegistration() error = %v", err)
	}
	// A renewal paid in November for a period that starts in February,
	// entered with the case a person typed.
	ahead := period("2026-02-01", "2027-01-31")
	ahead.Jurisdiction, ahead.Plate, ahead.IssuedOn = "us-tx", "exm123", day("2025-11-07")
	second, err := s.CreateRegistration(ctx, alice, ahead)
	if err != nil {
		t.Fatalf("CreateRegistration(renewal) error = %v", err)
	}
	if second.Jurisdiction != "US-TX" || second.Plate != "EXM123" || second.ImportSource != nil ||
		!sameJSON(t, second.Details, []byte(`{"sticker": "S-1"}`)) || *second.IssuedOn != civil.MustParse("2025-11-07") {
		t.Fatalf("CreateRegistration() = %+v", second)
	}
	other := period("2024-06-01", "2025-05-31")
	other.VehicleID = 2
	third, err := s.CreateRegistration(ctx, 0, other)
	if err != nil {
		t.Fatalf("CreateRegistration(another vehicle) error = %v", err)
	}

	// The latest period leads, so the renewal paid ahead is current.
	for _, list := range []struct {
		vehicle int64
		want    []registration.Registration
	}{
		{0, []registration.Registration{second, first, third}},
		{1, []registration.Registration{second, first}},
		{3, []registration.Registration{}},
	} {
		got, err := s.Registrations(ctx, list.vehicle)
		if err != nil || !sameJSON(t, recordJSON(t, got), recordJSON(t, list.want)) {
			t.Errorf("Registrations(%d) = %+v, %v; want %+v", list.vehicle, got, err, list.want)
		}
	}

	// The notice for the first period was all that was kept, so its issue
	// date is unknown.
	notice := period("2025-02-01", "2026-01-31")
	notice.IssuedOn, notice.Notes = nil, "Renewal notice only"
	replaced, err := s.ReplaceRegistration(ctx, alice, first.ID, notice)
	if err != nil || replaced.IssuedOn != nil || replaced.Notes != notice.Notes || !replaced.UpdatedAt.After(first.UpdatedAt) {
		t.Fatalf("ReplaceRegistration() = %+v, %v", replaced, err)
	}
	if err := s.DeleteRegistration(ctx, alice, third.ID); err != nil {
		t.Fatalf("DeleteRegistration() error = %v", err)
	}
	if _, err := s.Registration(ctx, third.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Registration() of a deleted registration error = %v, want ErrNotFound", err)
	}
	if got, err := s.Registration(ctx, first.ID); err != nil || !sameJSON(t, recordJSON(t, got), recordJSON(t, replaced)) {
		t.Errorf("Registration() = %+v, %v; want %+v", got, err, replaced)
	}

	for _, want := range []struct {
		id      int64
		actions []string
		before  []any
		after   []any
	}{
		{first.ID, []string{"registration_created", "registration_updated"}, []any{nil, first}, []any{first, replaced}},
		{third.ID, []string{"registration_created", "registration_deleted"}, []any{nil, third}, []any{third, nil}},
	} {
		got := events(t, pool, "registrations", want.id)
		if len(got) != len(want.actions) {
			t.Fatalf("events of registration %d = %+v, want %v", want.id, got, want.actions)
		}
		for i, e := range got {
			if e.Action != want.actions[i] || !sameSide(t, e.Data["before"], want.before[i]) ||
				!sameSide(t, e.Data["after"], want.after[i]) {
				t.Errorf("event %d of registration %d = %s %s", i, want.id, e.Action, e.Data)
			}
		}
	}
}

func TestRegistrationRefusals(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := dbtest.NewPool(t)
	alice := seedWorkRecordFixtures(t, pool)
	s := store.New(pool)
	for _, test := range []struct {
		name    string
		vehicle int64
		field   string
	}{
		{"a missing vehicle", 99, "vehicle_id"},
		{"a deleted vehicle", 3, "vehicle_id"},
	} {
		f := period("2025-02-01", "2026-01-31")
		f.VehicleID = test.vehicle
		var invalid *check.Error
		if _, err := s.CreateRegistration(ctx, alice, f); !errors.As(err, &invalid) || invalid.Field != test.field {
			t.Errorf("CreateRegistration() for %s error = %v, want a check.Error for %s", test.name, err, test.field)
		}
	}
	bad := period("2025-02-01", "2026-01-31")
	bad.Details = json.RawMessage(`{"note": "\u0000"}`)
	var invalid *check.Error
	if _, err := s.CreateRegistration(ctx, alice, bad); !errors.As(err, &invalid) || invalid.Field != "details" {
		t.Errorf("CreateRegistration() with a NUL in details error = %v, want a check.Error for details", err)
	}

	// An imported registration changes only through its importer.
	var imported int64
	if err := pool.QueryRow(ctx, `INSERT INTO registrations (vehicle_id, jurisdiction, starts_on, import_source)
		VALUES (1, 'US-TX', '2020-01-01', 'example:registrations:1') RETURNING id`).Scan(&imported); err != nil {
		t.Fatalf("seed imported registration: %v", err)
	}
	if _, err := s.ReplaceRegistration(ctx, alice, imported, period("2020-01-01", "2020-12-31")); !errors.Is(err,
		store.ErrReadOnly) {
		t.Errorf("ReplaceRegistration() of an imported registration error = %v, want ErrReadOnly", err)
	}
	if err := s.DeleteRegistration(ctx, alice, imported); !errors.Is(err, store.ErrReadOnly) {
		t.Errorf("DeleteRegistration() of an imported registration error = %v, want ErrReadOnly", err)
	}
	for _, missing := range []error{
		s.DeleteRegistration(ctx, alice, imported+1),
		func() error {
			_, err := s.ReplaceRegistration(ctx, alice, imported+1, period("2020-01-01", "2020-12-31"))
			return err
		}(),
	} {
		if !errors.Is(missing, store.ErrNotFound) {
			t.Errorf("a write to a missing registration error = %v, want ErrNotFound", missing)
		}
	}
	got, err := s.Registrations(ctx, 1)
	if err != nil || len(got) != 1 || got[0].ID != imported || !reflect.DeepEqual(got[0].StartsOn,
		civil.MustParse("2020-01-01")) {
		t.Errorf("Registrations() after refusals = %+v, %v; want the imported one alone", got, err)
	}
}
