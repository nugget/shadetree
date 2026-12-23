package wheel

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestChange(t *testing.T) {
	t.Parallel()
	day := pgtype.Date{Time: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Valid: true}
	vehicle := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	rim := pgtype.UUID{Bytes: [16]byte{2}, Valid: true}
	in := Fitment{Position: "right_rear_outer", WheelID: &rim}
	out := Fitment{Position: "axle_2", Remove: true}
	stamp := day.Time.Add(25 * time.Hour)
	for _, tc := range []struct {
		name      string
		positions []Fitment
		service   *pgtype.UUID
		instant   *time.Time
		valid     bool
	}{
		{"install and remove", []Fitment{in, out}, nil, nil, true},
		{"empty", nil, nil, nil, false},
		{"name", []Fitment{{Position: "Left Front", Remove: true}}, nil, nil, false},
		{"repeat position", []Fitment{out, out}, nil, nil, false},
		{"repeat wheel", []Fitment{in, {Position: "left_front", WheelID: &rim}}, nil, nil, false},
		{"ambiguous", []Fitment{{Position: "left_front", WheelID: &rim, Remove: true}}, nil, nil, false},
		{"no wheel", []Fitment{{Position: "left_front"}}, nil, nil, false},
		{"missing visit", []Fitment{in}, &rim, nil, false},
		{"wrong day", []Fitment{in}, nil, &stamp, false},
	} {
		c := Change{Checkpoint{VehicleID: vehicle, PerformedOn: day, PerformedAt: tc.instant, ServiceID: tc.service}, tc.positions}
		if err := c.Validate(); (err == nil) != tc.valid {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}

func TestEquipment(t *testing.T) {
	t.Parallel()
	day := pgtype.Date{Time: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Valid: true}
	later := pgtype.Date{Time: day.Time.AddDate(0, 0, 1), Valid: true}
	infinity := pgtype.Date{InfinityModifier: pgtype.Infinity, Valid: true}
	rim := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	tire := pgtype.UUID{Bytes: [16]byte{2}, Valid: true}
	for _, tc := range []struct {
		record interface{ Validate() error }
		valid  bool
	}{
		{Set{Name: " "}, false},
		{Wheel{Name: "A"}, true},
		{Tire{Name: "B", RetiredOn: &infinity}, false},
		{Mounting{}, false},
		{Mounting{WheelID: rim, TireID: tire}, true},
		{Mounting{WheelID: rim, TireID: tire, MountedOn: &infinity}, false},
		{Mounting{WheelID: rim, TireID: tire, MountedOn: &later, DismountedOn: &day}, false},
		{Mounting{WheelID: rim, TireID: tire, MountedOn: &day, DismountedOn: &day}, true},
	} {
		if err := tc.record.Validate(); (err == nil) != tc.valid {
			t.Errorf("%T valid=%v: %v", tc.record, tc.valid, err)
		}
	}
}
