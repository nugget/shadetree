package validation

import (
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// ObservationTime checks an optional instant against a known local calendar
// day. The source zone takes precedence over the timestamp's wire offset.
// A zone can be known even when the time of day is missing.
func ObservationTime(day pgtype.Date, at *time.Time, zone *string) error {
	var loc *time.Location
	if zone != nil {
		loc = sourceLocation(*zone)
		if loc == nil {
			return Error("time_zone must be an IANA name or a UTC offset such as -08:00")
		}
	}
	if at == nil {
		return nil
	}
	if at.Nanosecond()%1000 != 0 {
		return Error("observation time exceeds microsecond precision")
	}
	local := *at
	if loc != nil {
		local = at.In(loc)
	}
	if local.Format(time.DateOnly) != day.Time.Format(time.DateOnly) {
		return Error("the timestamp must fall on the recorded local date in its source time zone")
	}
	return nil
}

// IANATimeZone reports whether name identifies a portable time zone.
// Numeric observation offsets and host-local aliases are not site defaults.
func IANATimeZone(name string) bool {
	return !strings.HasPrefix(name, "+") && !strings.HasPrefix(name, "-") && sourceLocation(name) != nil
}

func sourceLocation(name string) *time.Location {
	// Local and localtime depend on the server running the archive.
	if name == "" || name == "Local" || name == "localtime" || name == "posixrules" ||
		strings.HasPrefix(name, "posix/") || strings.HasPrefix(name, "right/") {
		return nil
	}
	if name[0] == '+' || name[0] == '-' {
		const layout = "-07:00"
		offset, err := time.Parse(layout, name)
		if err != nil || offset.Format(layout) != name {
			return nil
		}
		_, seconds := offset.Zone()
		if seconds < -14*3600 || seconds > 14*3600 {
			return nil
		}
		return time.FixedZone(name, seconds)
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil
	}
	return loc
}
