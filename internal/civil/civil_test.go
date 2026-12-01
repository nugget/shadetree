package civil_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/civil"
)

func TestParse(t *testing.T) {
	t.Parallel()
	tests := []struct {
		text string
		ok   bool
	}{
		{"2024-02-29", true}, {"0001-01-01", true}, {"9999-12-31", true}, {"1900-01-01", true},
		{"2023-02-29", false}, {"2024-2-13", false}, {"2024-02-30", false}, {"0000-01-01", false},
		{"10000-01-01", false}, {" 2024-02-13", false}, {"2024-02-13 ", false}, {"2024-02-13T00:00:00", false},
		{"", false}, {"20240213", false}, {"2024/02/13", false},
	}
	for _, test := range tests {
		d, err := civil.Parse(test.text)
		if (err == nil) != test.ok {
			t.Errorf("Parse(%q) = %v, %v; want ok %t", test.text, d, err, test.ok)
			continue
		}
		if test.ok && d.String() != test.text {
			t.Errorf("Parse(%q).String() = %q", test.text, d)
		}
		var invalid *check.Error
		if !test.ok && (!errors.As(err, &invalid) || invalid.Field != "" || invalid.Problem != "must be a date as YYYY-MM-DD") {
			t.Errorf("Parse(%q) error = %#v, want a *check.Error with no field", test.text, err)
		}
	}
}

func TestJSON(t *testing.T) {
	t.Parallel()
	got, err := json.Marshal(civil.MustParse("2024-02-13"))
	if err != nil || string(got) != `"2024-02-13"` {
		t.Fatalf("Marshal() = %s, %v", got, err)
	}
	if _, err := json.Marshal(civil.Date{}); err == nil {
		t.Fatal("Marshal(zero Date) succeeded, want an error")
	}
	if got, err := json.Marshal((*civil.Date)(nil)); err != nil || string(got) != "null" {
		t.Fatalf("Marshal(nil *Date) = %s, %v; want null", got, err)
	}
	// Escapes are decoded before the text is read: \u002d is a hyphen.
	var d civil.Date
	if err := json.Unmarshal([]byte(`"2024\u002d02-13"`), &d); err != nil || d != civil.MustParse("2024-02-13") {
		t.Fatalf("Unmarshal(escaped) = %v, %v", d, err)
	}
	var p *civil.Date
	if err := json.Unmarshal([]byte(`null`), &p); err != nil || p != nil {
		t.Fatalf("Unmarshal(null into *Date) = %v, %v; want nil", p, err)
	}
	var z civil.Date
	if err := json.Unmarshal([]byte(`null`), &z); err != nil || !z.IsZero() {
		t.Fatalf("Unmarshal(null into Date) = %v, %v; want the zero Date", z, err)
	}
	for _, raw := range []string{`""`, `20240213`, `true`, `"2023-02-29"`, `{}`, `"secret-2024"`} {
		var d civil.Date
		err := json.Unmarshal([]byte(raw), &d)
		var invalid *check.Error
		if !errors.As(err, &invalid) || invalid.Problem != "must be a date as YYYY-MM-DD" {
			t.Errorf("Unmarshal(%s) error = %v, want the date problem", raw, err)
		}
	}
}

func TestScanValue(t *testing.T) {
	t.Parallel()
	var d civil.Date
	// A time in any zone gives its own calendar day.
	if err := d.Scan(time.Date(2024, 2, 13, 0, 0, 0, 0, time.FixedZone("UTC-6", -6*60*60))); err != nil || d.String() != "2024-02-13" {
		t.Fatalf("Scan() = %v, %v", d, err)
	}
	for _, src := range []any{nil, "infinity", "-infinity", time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC), int64(7)} {
		var d civil.Date
		if err := d.Scan(src); err == nil {
			t.Errorf("Scan(%v) succeeded, want an error", src)
		}
	}
	v, err := civil.MustParse("2024-02-13").Value()
	if want := time.Date(2024, 2, 13, 0, 0, 0, 0, time.UTC); err != nil || v != want {
		t.Fatalf("Value() = %v, %v; want %v", v, err, want)
	}
	if _, err := (civil.Date{}).Value(); err == nil {
		t.Fatal("Value() of the zero Date succeeded, want an error")
	}
}

func TestCompare(t *testing.T) {
	t.Parallel()
	a, b := civil.MustParse("2024-01-31"), civil.MustParse("2024-02-01")
	if a.Compare(b) != -1 || b.Compare(a) != 1 || a.Compare(a) != 0 || !a.Before(b) || b.Before(a) {
		t.Fatal("Compare() and Before() disagree with the calendar")
	}
	if civil.MustParse("2023-12-31").Compare(a) != -1 {
		t.Fatal("Compare() ignores the year")
	}
}

func TestCheck(t *testing.T) {
	t.Parallel()
	recorded, early := civil.MustParse("1900-01-01"), civil.MustParse("1899-12-31")
	tests := []struct {
		name string
		date *civil.Date
		want string // the problem, or "" when the date passes
	}{
		{name: "unrecorded", date: nil},
		{name: "1900", date: &recorded},
		{name: "before 1900", date: &early, want: "must be a date as YYYY-MM-DD from 1900 on"},
		{name: "the zero Date", date: &civil.Date{}, want: "must be a date as YYYY-MM-DD"},
	}
	for _, test := range tests {
		err := civil.Check("acquired_on", test.date)
		var invalid *check.Error
		switch {
		case test.want == "" && err != nil:
			t.Errorf("Check(%s) error = %v, want none", test.name, err)
		case test.want != "" && (!errors.As(err, &invalid) || invalid.Field != "acquired_on" || invalid.Problem != test.want):
			t.Errorf("Check(%s) error = %v, want acquired_on: %s", test.name, err, test.want)
		}
	}
}

func ExampleParse() {
	d, err := civil.Parse("2024-02-29")
	fmt.Println(d, d.Year(), d.Month(), d.Day(), err)
	_, err = civil.Parse("2023-02-29")
	fmt.Println(err)
	// Output:
	// 2024-02-29 2024 February 29 <nil>
	// must be a date as YYYY-MM-DD
}
