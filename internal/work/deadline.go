package work

import (
	"fmt"
	"math/big"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// Baseline contains the evidence available as of Today. For rolling
// service use the latest completed visit and its outgoing or intake meter.
// For fixed work use the highest explicitly credited occurrence. A nil
// reading means no reliable meter value is available for that checkpoint.
type Baseline struct {
	Today            pgtype.Date
	FirstInServiceOn *pgtype.Date
	CompletedOn      *pgtype.Date
	Occurrence       *int32
	CompletedReading *pgtype.Numeric
	CompletedUnit    *string
	LatestReading    *pgtype.Numeric
	LatestUnit       *string
}

// Deadline gives the next applicable targets. Either limit can make a
// service due. Status is unknown if no limit has been reached and evidence
// for an applicable comparison is missing. Odometer targets use the rule's
// unit and four decimal places. Occurrence is absent on rolling rules.
// ProjectedStatus compares those same targets at [Horizon.ProjectedOn] with the
// assumed extra travel. Status always describes the original evidence.
// For rolling work without a baseline, FirstIntervalOn and
// FirstIntervalOdometer give the known limits from new. They tell the
// caller when to check the history, without establishing a due date or
// crediting work. WithinFirstInterval means no visit is expected yet.
// ProjectedHistoryGap marks a projection past that interval.
type Deadline struct {
	Status                string          `json:"status"`
	Occurrence            *int64          `json:"occurrence,omitempty"`
	DueOn                 *pgtype.Date    `json:"due_on,omitempty"`
	DueOdometer           *pgtype.Numeric `json:"due_odometer,omitempty"`
	FirstIntervalOn       *pgtype.Date    `json:"first_interval_on,omitempty"`
	FirstIntervalOdometer *pgtype.Numeric `json:"first_interval_odometer,omitempty"`
	WithinFirstInterval   bool            `json:"within_first_interval,omitempty"`
	ProjectedStatus       string          `json:"projected_status,omitempty"`
	ProjectedHistoryGap   bool            `json:"projected_history_gap,omitempty"`
}

// Horizon advances the workshop day by whole months and the last known
// odometer by whole miles or kilometres. Its zero value means today.
// Travel cannot establish a missing odometer reading.
type Horizon struct {
	Months   int
	Distance int
	Unit     string
}

// ProjectedOn advances the workshop day, clamping to the last day of a
// shorter month. Travel alone keeps the workshop day. The zero horizon
// requests no second comparison and returns nil.
func (h Horizon) ProjectedOn(today pgtype.Date) (*pgtype.Date, error) {
	if h.Months < 0 || h.Distance < 0 || (h.Distance > 0 && h.Unit != "mi" && h.Unit != "km") {
		return nil, fmt.Errorf("invalid service horizon")
	}
	if h.Months == 0 && h.Distance == 0 {
		return nil, nil
	}
	date := monthTarget(&today, int64(h.Months))
	if date == nil {
		return nil, fmt.Errorf("projected date exceeds calendar")
	}
	return date, nil
}

// Next calculates a validated schedule's next deadline. A completed
// one-time rule returns nil. An initial rolling cycle needs an explicit
// first limit or anchor. Missing service records alone cannot establish
// that the vehicle is still on its first interval.
func (s Schedule) Next(b Baseline) (*Deadline, error) {
	return s.Project(b, Horizon{})
}

// Project returns [Schedule.Next] with a second comparison for nonzero
// time or travel. Only the comparison point moves. Future work earns no
// credit and crossing a target never advances an occurrence.
func (s Schedule) Project(b Baseline, ahead Horizon) (*Deadline, error) {
	projectedOn, err := ahead.ProjectedOn(b.Today)
	if err != nil {
		return nil, err
	}
	d := &Deadline{}
	var credited int64
	if s.ScheduleKind != "rolling" {
		if b.Occurrence != nil {
			credited = int64(*b.Occurrence)
		}
		if s.ScheduleKind == "one_time" && credited > 0 {
			return nil, nil
		}
		next := credited + 1
		d.Occurrence = &next
	}
	day, distance, unknown := s.targets(b, credited)
	d.DueOn = day
	current := s.convert(b.LatestReading, b.LatestUnit)
	if distance != nil {
		d.DueOdometer = &pgtype.Numeric{}
		if err := d.DueOdometer.Scan(distance.FloatString(4)); err != nil {
			return nil, fmt.Errorf("encode odometer target: %w", err)
		}
	}
	d.Status = compareTargets(b.Today, current, day, distance, unknown)
	if s.missingRollingBaseline(b) {
		if s.IntervalMonths != nil {
			d.FirstIntervalOn = monthTarget(b.FirstInServiceOn, int64(*s.IntervalMonths))
		}
		d.FirstIntervalOdometer = s.IntervalDistance
		d.WithinFirstInterval = s.withinFirstInterval(d.FirstIntervalOn, b.Today, current)
	}
	if projectedOn != nil {
		if current != nil && ahead.Distance > 0 {
			extra := pgtype.Numeric{Int: big.NewInt(int64(ahead.Distance)), Valid: true}
			current.Add(current, s.convert(&extra, &ahead.Unit))
		}
		d.ProjectedStatus = compareTargets(*projectedOn, current, day, distance, unknown)
		d.ProjectedHistoryGap = d.WithinFirstInterval && !s.withinFirstInterval(d.FirstIntervalOn, *projectedOn, current)
	}
	return d, nil
}

func (s Schedule) missingRollingBaseline(b Baseline) bool {
	return s.ScheduleKind == "rolling" && b.CompletedOn == nil &&
		s.AnchorOn == nil && s.FirstMonths == nil && s.FirstDistance == nil
}

// A missing visit is expected only while every configured interval can
// be checked from new and none has been exceeded. Equality stays quiet.
func (s Schedule) withinFirstInterval(limit *pgtype.Date, on pgtype.Date, current *big.Rat) bool {
	if s.IntervalMonths != nil && (limit == nil || on.Time.After(limit.Time)) {
		return false
	}
	return s.IntervalDistance == nil || current != nil && current.Cmp(decimal(s.IntervalDistance)) <= 0
}

// A known limit reached on either axis overrides missing evidence on the
// other. Compare exact converted readings before rounding for display.
func compareTargets(on pgtype.Date, current *big.Rat, day *pgtype.Date, distance *big.Rat, unknown bool) string {
	state := -1
	if day != nil {
		state = on.Time.Compare(day.Time)
	}
	if distance != nil && current != nil {
		state = max(state, current.Cmp(distance))
	}
	switch {
	case state > 0:
		return "overdue"
	case state == 0:
		return "due"
	case unknown || (distance != nil && current == nil):
		return "unknown"
	}
	return "upcoming"
}

// Return the applicable day and meter target, and whether an expected
// target could not be calculated from the available history.
func (s Schedule) targets(b Baseline, credited int64) (*pgtype.Date, *big.Rat, bool) {
	if s.missingRollingBaseline(b) {
		return nil, nil, true
	}
	if s.ScheduleKind == "rolling" && b.CompletedOn != nil {
		var day *pgtype.Date
		if s.IntervalMonths != nil {
			day = monthTarget(b.CompletedOn, int64(*s.IntervalMonths))
		}
		var distance *big.Rat
		if s.IntervalDistance != nil {
			if meter := s.convert(b.CompletedReading, b.CompletedUnit); meter != nil {
				distance = meter.Add(meter, decimal(s.IntervalDistance))
			}
		}
		return day, distance, s.IntervalMonths != nil && day == nil || s.IntervalDistance != nil && distance == nil
	}
	anchor := s.AnchorOn
	if anchor == nil {
		anchor = b.FirstInServiceOn
	}
	firstMonths, firstDistance := s.FirstMonths, s.FirstDistance
	if firstMonths == nil && firstDistance == nil {
		firstMonths, firstDistance = s.IntervalMonths, s.IntervalDistance
	}

	// The highest explicit occurrence advances the original targets, even
	// when earlier records are missing. Later targets use recurring limits.
	var months int64
	var distance *big.Rat
	if firstMonths != nil {
		months = int64(*firstMonths)
	}
	if firstDistance != nil {
		distance = decimal(firstDistance)
	}
	if credited > 0 {
		if s.IntervalMonths == nil {
			months = 0
		} else {
			months += credited * int64(*s.IntervalMonths)
		}
		if s.IntervalDistance == nil {
			distance = nil
		} else {
			step := new(big.Rat).Mul(decimal(s.IntervalDistance), big.NewRat(credited, 1))
			if distance != nil {
				step.Add(step, distance)
			}
			distance = step
		}
	}
	if months == 0 {
		return nil, distance, false
	}
	day := monthTarget(anchor, months)
	return day, distance, day == nil
}

// Clamp to the last day of a short month. Fixed dates always use the
// original day, so a February deadline cannot shift a March anniversary.
func monthTarget(anchor *pgtype.Date, months int64) *pgtype.Date {
	if anchor == nil || months > 12*9999 {
		return nil
	}
	year, month, day := anchor.Time.Date()
	end := time.Date(year, month+time.Month(months)+1, 0, 0, 0, 0, 0, time.UTC)
	if end.Year() > 9999 {
		return nil
	}
	target := time.Date(end.Year(), end.Month(), min(day, end.Day()), 0, 0, 0, 0, time.UTC)
	return &pgtype.Date{Time: target, Valid: true}
}

// Compare mixed units exactly. Round only the target shown to the client.
func (s Schedule) convert(meter *pgtype.Numeric, unit *string) *big.Rat {
	if meter == nil || meter.Int == nil || unit == nil || (*unit != "mi" && *unit != "km") || s.DistanceUnit == nil {
		return nil
	}
	value := decimal(meter)
	if *unit == *s.DistanceUnit {
		return value
	}
	kmPerMile := big.NewRat(1609344, 1000000)
	if *unit == "mi" {
		return value.Mul(value, kmPerMile)
	}
	return value.Quo(value, kmPerMile)
}

func decimal(n *pgtype.Numeric) *big.Rat {
	exponent := int64(n.Exp)
	power := new(big.Int).Exp(big.NewInt(10), big.NewInt(max(exponent, -exponent)), nil)
	if exponent > 0 {
		return new(big.Rat).SetInt(power.Mul(power, n.Int))
	}
	return new(big.Rat).SetFrac(n.Int, power)
}
