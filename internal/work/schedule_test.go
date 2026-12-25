package work

import (
	"encoding/json"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestScheduleValidation(t *testing.T) {
	t.Parallel()
	const ids = `{"vehicle_id":"00000000-0000-0000-0000-000000000001","service_id":"00000000-0000-0000-0000-000000000002",`
	for _, tc := range []struct {
		fields string
		valid  bool
	}{
		{`"source":"owner","schedule_kind":"rolling","interval_months":1`, true},
		{`"source":"manufacturer","schedule_kind":"fixed","first_months":2,"interval_distance":10.0001,"distance_unit":"mi"`, true},
		{`"source":"owner","schedule_kind":"one_time","first_distance":1,"distance_unit":"km"`, true},
		{`"source":"owner","schedule_kind":"rolling","first_distance":50,"distance_unit":"mi"`, false},
		{`"source":"owner","schedule_kind":"one_time","first_months":1,"interval_months":3`, false},
		{`"source":"owner","schedule_kind":"one_time"`, false},
		{`"source":"owner","schedule_kind":"rolling","interval_distance":0,"distance_unit":"mi"`, false},
		{`"source":"owner","schedule_kind":"fixed","interval_distance":0.00001,"distance_unit":"km"`, false},
		{`"source":"owner","schedule_kind":"fixed","interval_distance":10000000000,"distance_unit":"km"`, false},
		{`"source":"owner","schedule_kind":"rolling","interval_distance":12`, false},
		{`"source":"owner","schedule_kind":"fixed","interval_distance":12,"distance_unit":"m"`, false},
		{`"source":"owner","schedule_kind":"fixed","interval_months":12,"distance_unit":"mi"`, false},
		{`"source":"owner","schedule_kind":"fixed","interval_months":0`, false},
		{`"source":"owner","schedule_kind":"fixed","first_months":-1,"interval_months":2`, false},
		{`"source":"owner","schedule_kind":"other","interval_months":2`, false},
		{`"source":"unknown","schedule_kind":"fixed","interval_months":2`, false},
	} {
		var rule Schedule
		if err := json.Unmarshal([]byte(ids+tc.fields+"}"), &rule); err != nil {
			t.Fatal(err)
		}
		if err := rule.Validate(); (err == nil) != tc.valid {
			t.Errorf("%s: %v", tc.fields, err)
		}
	}
}

func TestDeadlines(t *testing.T) {
	t.Parallel()
	date := func(value string) *pgtype.Date {
		var day pgtype.Date
		if err := day.Scan(value); err != nil {
			t.Fatal(err)
		}
		return &day
	}
	n := func(value string) *pgtype.Numeric {
		var d pgtype.Numeric
		if err := d.Scan(value); err != nil {
			t.Fatal(err)
		}
		return &d
	}
	i := func(v int32) *int32 { return &v }
	mi, km := "mi", "km"
	fixed := Schedule{ScheduleKind: "fixed", FirstDistance: n("30000"), IntervalDistance: n("20000"), DistanceUnit: &mi}
	rolling := Schedule{ScheduleKind: "rolling", IntervalMonths: i(12), IntervalDistance: n("5000"), DistanceUnit: &mi}
	monthly := Schedule{ScheduleKind: "fixed", IntervalMonths: i(1), AnchorOn: date("2024-01-31")}
	once := Schedule{ScheduleKind: "one_time", FirstMonths: i(1)}
	for _, tc := range []struct {
		name               string
		rule               Schedule
		base               Baseline
		status, day, meter string
		occurrence         int64
	}{
		{"no implied first oil change", rolling, Baseline{FirstInServiceOn: date("2023-01-01")}, "unknown", "", "", 0},
		{"early rolling service", rolling, Baseline{CompletedOn: date("2024-02-28"), CompletedReading: n("9200"), CompletedUnit: &mi, LatestReading: n("12000"), LatestUnit: &mi}, "upcoming", "2025-02-28", "14200.0000", 0},
		{"no clock extension", fixed, Baseline{Occurrence: i(1), CompletedReading: n("29000"), CompletedUnit: &mi, LatestReading: n("50000"), LatestUnit: &mi}, "due", "", "50000.0000", 2},
		{"sparse milestones", fixed, Baseline{Occurrence: i(3)}, "unknown", "", "90000.0000", 4},
		{"known day wins", rolling, Baseline{CompletedOn: date("2023-02-28")}, "overdue", "2024-02-28", "", 0},
		{"missing checkpoint", rolling, Baseline{CompletedOn: date("2024-01-01"), LatestReading: n("9200"), LatestUnit: &mi}, "unknown", "2025-01-01", "", 0},
		{"leap day", monthly, Baseline{}, "due", "2024-02-29", "", 1},
		{"no month drift", monthly, Baseline{Occurrence: i(1), CompletedOn: date("2024-02-20")}, "upcoming", "2024-03-31", "", 2},
		{"one time", once, Baseline{FirstInServiceOn: date("2024-01-31")}, "due", "2024-02-29", "", 1},
		{"one time satisfied", once, Baseline{Occurrence: i(1)}, "", "", "", 0},
		{"explicit first distance alone", Schedule{ScheduleKind: "rolling", FirstDistance: n("100"), IntervalMonths: i(24), DistanceUnit: &km}, Baseline{LatestReading: n("65"), LatestUnit: &mi}, "overdue", "", "100.0000", 0},
		{"miles into kilometres", Schedule{ScheduleKind: "fixed", IntervalDistance: n("1609.3440"), DistanceUnit: &km}, Baseline{LatestReading: n("1000"), LatestUnit: &mi}, "due", "", "1609.3440", 1},
		{"compare before rounding", Schedule{ScheduleKind: "rolling", IntervalDistance: n("1"), DistanceUnit: &km}, Baseline{CompletedOn: date("2024-02-01"), CompletedReading: n("1"), CompletedUnit: &mi, LatestReading: n("2.6093"), LatestUnit: &km}, "upcoming", "", "2.6093", 0},
		{"kilometre baseline", rolling, Baseline{CompletedOn: date("2024-01-01"), CompletedReading: n("1609.3440"), CompletedUnit: &km, LatestReading: n("6000.0001"), LatestUnit: &mi}, "overdue", "2025-01-01", "6000.0000", 0},
		{"no calendar origin", Schedule{ScheduleKind: "fixed", IntervalMonths: i(6), IntervalDistance: n("500"), DistanceUnit: &mi}, Baseline{LatestReading: n("500"), LatestUnit: &mi}, "due", "", "500.0000", 1},
		{"overflowing date stays unknown", monthly, Baseline{Occurrence: i(2147483647)}, "unknown", "", "", 2147483648},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.base.Today = *date("2024-02-29")
			got, err := tc.rule.Next(tc.base)
			if err != nil {
				t.Fatal(err)
			}
			if tc.status == "" {
				if got != nil {
					t.Fatalf("unexpected reminder %+v", got)
				}
				return
			}
			if got == nil {
				t.Fatal("missing reminder")
			}
			var day, meter string
			var occurrence int64
			if got.Occurrence != nil {
				occurrence = *got.Occurrence
			}
			if got.DueOn != nil {
				day = got.DueOn.Time.Format("2006-01-02")
			}
			if got.DueOdometer != nil {
				value, err := got.DueOdometer.MarshalJSON()
				if err != nil {
					t.Fatal(err)
				}
				meter = string(value)
			}
			if got.Status != tc.status || day != tc.day || meter != tc.meter || occurrence != tc.occurrence {
				t.Errorf("got %s %s %s #%d, want %s %s %s #%d", got.Status, day, meter, occurrence, tc.status, tc.day, tc.meter, tc.occurrence)
			}
		})
	}
}

func TestFirstInterval(t *testing.T) {
	t.Parallel()
	var start, today, earlier pgtype.Date
	for day, value := range map[*pgtype.Date]string{&start: "2024-01-31", &today: "2024-02-29", &earlier: "2024-01-28"} {
		if err := day.Scan(value); err != nil {
			t.Fatal(err)
		}
	}
	n := func(value string) *pgtype.Numeric {
		var d pgtype.Numeric
		if err := d.Scan(value); err != nil {
			t.Fatal(err)
		}
		return &d
	}
	mi, km := "mi", "km"
	months := int32(1)
	both := Schedule{ScheduleKind: "rolling", IntervalMonths: &months, IntervalDistance: n("1000"), DistanceUnit: &mi}
	calendar := Schedule{ScheduleKind: "rolling", IntervalMonths: &months}
	mileage := Schedule{ScheduleKind: "rolling", IntervalDistance: n("1000"), DistanceUnit: &mi}
	month := Horizon{Months: 1}
	mile := Horizon{Distance: 1, Unit: mi}
	for _, tc := range []struct {
		name        string
		rule        Schedule
		start       *pgtype.Date
		reading     *pgtype.Numeric
		ahead       Horizon
		within, gap bool
	}{
		{"both at limit", both, &start, n("1609.344"), Horizon{}, true, false},
		{"distance passed before rounding", both, &start, n("1609.3441"), month, false, false},
		{"age passed", both, &earlier, n("10"), mile, false, false},
		{"no start", both, nil, n("10"), month, false, false},
		{"no meter", both, &start, nil, mile, false, false},
		{"time alone", calendar, &start, nil, month, true, true},
		{"distance alone", mileage, nil, n("0"), mile, true, false},
		{"project to limit", both, &start, n("0"), Horizon{Distance: 1000, Unit: mi}, true, false},
		{"project past distance", both, &start, n("1609.344"), mile, true, true},
		{"project past age", both, &start, n("0"), month, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := Baseline{Today: today, FirstInServiceOn: tc.start, LatestReading: tc.reading, LatestUnit: &km}
			d, err := tc.rule.Project(b, tc.ahead)
			if err != nil {
				t.Fatal(err)
			}
			if d.Status != "unknown" || d.DueOn != nil || d.DueOdometer != nil ||
				tc.ahead != (Horizon{}) && d.ProjectedStatus != "unknown" ||
				d.WithinFirstInterval != tc.within || d.ProjectedHistoryGap != tc.gap {
				t.Fatalf("unexpected first interval comparison: %+v", d)
			}
			if tc.start == &start && (d.FirstIntervalOn == nil || !d.FirstIntervalOn.Time.Equal(today.Time)) {
				t.Fatalf("first interval moved from leap day: %+v", d)
			}
		})
	}

	anchored, explicit := both, both
	anchored.AnchorOn = &start
	explicit.FirstMonths = &months
	for _, tc := range []struct {
		name      string
		rule      Schedule
		completed *pgtype.Date
		status    string
	}{
		{"anchor", anchored, nil, "due"},
		{"explicit first limit", explicit, nil, "due"},
		{"credited visit missing meter", both, &today, "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := Baseline{Today: today, FirstInServiceOn: &start, CompletedOn: tc.completed, LatestReading: n("0"), LatestUnit: &km}
			d, err := tc.rule.Project(b, month)
			if err != nil || d.Status != tc.status || d.WithinFirstInterval || d.ProjectedHistoryGap ||
				d.FirstIntervalOn != nil || d.FirstIntervalOdometer != nil {
				t.Fatalf("unexpected first interval override: %+v, %v", d, err)
			}
		})
	}
}

func TestServiceHorizon(t *testing.T) {
	t.Parallel()
	var start pgtype.Date
	if err := start.Scan("2024-01-31"); err != nil {
		t.Fatal(err)
	}
	km, mi := "km", "mi"
	months := int32(1)
	var target, reading pgtype.Numeric
	if err := target.Scan("1.6093"); err != nil {
		t.Fatal(err)
	}
	if err := reading.Scan("0"); err != nil {
		t.Fatal(err)
	}
	rule := Schedule{ScheduleKind: "one_time", AnchorOn: &start, FirstMonths: &months, FirstDistance: &target, DistanceUnit: &km}
	for _, tc := range []struct {
		name                 string
		extra                Horizon
		missing              bool
		want, projected, day string
	}{
		{"today", Horizon{}, false, "upcoming", "", ""},
		{"leap day", Horizon{Months: 1}, false, "upcoming", "due", "2024-02-29"},
		{"unrounded mile", Horizon{Distance: 1, Unit: mi}, false, "upcoming", "overdue", "2024-01-31"},
		{"unreliable meter", Horizon{Distance: 3, Unit: mi}, true, "unknown", "unknown", "2024-01-31"},
		{"date still wins", Horizon{Months: 2}, true, "unknown", "overdue", "2024-03-31"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := Baseline{Today: start}
			if !tc.missing {
				b.LatestReading, b.LatestUnit = &reading, &km
			}
			d, err := rule.Project(b, tc.extra)
			if err != nil || d == nil {
				t.Fatalf("missing projection: %v", err)
			}
			day := ""
			projectedOn, err := tc.extra.ProjectedOn(start)
			if err != nil {
				t.Fatal(err)
			}
			if projectedOn != nil {
				day = projectedOn.Time.Format("2006-01-02")
			}
			if d.Status != tc.want || d.ProjectedStatus != tc.projected || day != tc.day || d.Occurrence == nil || *d.Occurrence != 1 ||
				d.DueOn == nil || d.DueOn.Time.Format("2006-01-02") != "2024-02-29" || reading.Int.Sign() != 0 {
				t.Fatalf("changed evidence or incorrect projection: %+v", d)
			}
		})
	}
}
