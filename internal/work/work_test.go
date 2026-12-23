package work

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestVisit(t *testing.T) {
	t.Parallel()
	const vehicle = `{"vehicle_id":"00000000-0000-0000-0000-000000000001","summary":"Check",`
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"open", `"provider_kind":"in_house"`, true},
		{"incomplete invoice", `"provider_kind":"external","cost":0,"expected":false`, true},
		{"exact shares", `"provider_kind":"external","cost":0.3,"splits":[{"amount":0.1},{"amount":0.2000}]`, true},
		{"free visit", `"provider_kind":"external","cost":0,"splits":[{"amount":0,"work_kind":"modification"}]`, true},
		{"unknown total", `"provider_kind":"external","splits":[{"amount":0}]`, false},
		{"missing amount", `"provider_kind":"external","cost":0,"splits":[{}]`, false},
		{"negative share", `"provider_kind":"external","cost":10,"splits":[{"amount":11},{"amount":-1}]`, false},
		{"wrong sum", `"provider_kind":"external","cost":9999999999.9999,"splits":[{"amount":9999999999.9998}]`, false},
		{"too precise", `"provider_kind":"external","cost":1,"splits":[{"amount":0.99999},{"amount":0.00001}]`, false},
		{"mixed share", `"provider_kind":"external","cost":1,"splits":[{"amount":1,"work_kind":"mixed"}]`, false},
		{"reverse dates", `"provider_kind":"unknown","completed_on":"2027-01-01","started_on":"2027-01-02"`, false},
		{"unknown provider", `"provider_kind":"unknown"`, true},
		{"invalid provider", `"provider_kind":"dealer"`, false},
		{"classification", `"provider_kind":"external","work_kind":"other"`, false},
		{"third party crew", `"provider_kind":"external","technicians":["00000000-0000-0000-0000-000000000002"]`, false},
		{"in house shop", `"provider_kind":"in_house","workshop_id":"00000000-0000-0000-0000-000000000002"`, false},
		{"missing service", `"provider_kind":"unknown","services":[{}]`, false},
		{"duplicate", `"provider_kind":"in_house","technicians":["00000000-0000-0000-0000-000000000002","00000000-0000-0000-0000-000000000002"]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var r Record
			if err := json.Unmarshal([]byte(vehicle+tc.body+"}"), &r); err != nil {
				t.Fatal(err)
			}
			if err := r.Validate(); (err == nil) != tc.valid {
				t.Fatalf("unexpected validation result: %v", err)
			}
		})
	}
}

func TestRequest(t *testing.T) {
	t.Parallel()
	const base = `{"vehicle_id":"00000000-0000-0000-0000-000000000001","summary":"Concern",`
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"defaults", `"notes":"check"`, true},
		{"warning", `"origin":"vehicle","review_odometer":12000.5000,"review_unit":"km"`, true},
		{"missing unit", `"review_odometer":0`, false},
		{"precision", `"review_odometer":0.00001,"review_unit":"mi"`, false},
		{"source", `"origin":"email"`, false},
		{"grounded", `"impact":"grounded","restriction":"Check"`, true},
		{"ambiguous hold", `"impact":"Grounded","restriction":"Check"`, false},
		{"missing limits", `"impact":"restricted"`, false},
		{"unknown day", `"observed_at":"2027-01-02T00:01:00Z"`, false},
		{"wrong day", `"observed_on":"2027-01-02","observed_at":"2027-01-02T00:01:00Z","time_zone":"-06:00"`, false},
		{"infinite", `"due_on":"infinity"`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var r Request
			if err := json.Unmarshal([]byte(base+tc.body+"}"), &r); err != nil {
				t.Fatal(err)
			}
			if err := r.Validate(); (err == nil) != tc.valid {
				t.Fatalf("unexpected validation result: %v", err)
			}
		})
	}
}

func TestHold(t *testing.T) {
	t.Parallel()
	s := Squawk{Request: Request{Impact: "grounded", Restriction: "Example"}, Status: "reported"}
	actor := pgtype.UUID{Valid: true}
	at := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, d := range []Decision{
		{Kind: "reopening"}, {Kind: "unknown"}, {Kind: "closure"}, {Kind: "progress", Status: "closed"},
		{Kind: "observation", Impact: "advisory"}, {Kind: "release", Disposition: "repaired"},
		{Kind: "restriction", Impact: "restricted", Restriction: "Reduced"}, {Kind: "reassignment"},
	} {
		d.Notes = "Reason"
		if _, err := s.Apply(d, actor, at); err == nil {
			t.Errorf("accepted %+v", d)
		}
	}
	for _, tc := range []struct {
		d      Decision
		status string
		held   bool
	}{
		{Decision{Kind: "progress", Status: "monitoring"}, "monitoring", true},
		{Decision{Kind: "closure", Disposition: "repaired"}, "closed", true},
		{Decision{Kind: "release"}, "closed", false},
		{Decision{Kind: "reopening"}, "reported", false},
		{Decision{Kind: "restriction", Impact: "restricted", Restriction: "Limits"}, "reported", true},
	} {
		tc.d.Notes = "Reason"
		next, err := s.Apply(tc.d, actor, at)
		if err != nil || next.Status != tc.status || next.Held() != tc.held {
			t.Fatalf("unexpected %s result: %v", tc.d.Kind, err)
		}
		s = next
	}
	if s.ClosedBy != nil || s.Disposition != nil || s.ReleasedBy != nil || s.Released != nil {
		t.Fatal("stale decision stamps")
	}
}
