// Package site defines the workshop identity shared by one installation.
// Keep contact details and operating defaults out of public responses.
package site

import (
	"encoding/hex"
	"net/mail"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nugget/shadetree/internal/validation"
)

// Settings holds the saved values visible to authenticated clients. Nil
// means unspecified. A zero warning period means the renewal day itself.
// TimeZone sets the workshop calendar. A nil zone uses UTC.
// The website is display information and never determines a sign-in origin.
type Settings struct {
	Name                    *string `json:"name,omitempty"`
	ShortName               *string `json:"short_name,omitempty"`
	AccentColor             *string `json:"accent_color,omitempty"`
	AddressLine1            *string `json:"address_line_1,omitempty"`
	AddressLine2            *string `json:"address_line_2,omitempty"`
	City                    *string `json:"city,omitempty"`
	Region                  *string `json:"region,omitempty"`
	PostalCode              *string `json:"postal_code,omitempty"`
	Country                 *string `json:"country,omitempty"`
	Phone                   *string `json:"phone,omitempty"`
	Email                   *string `json:"email,omitempty"`
	URL                     *string `json:"url,omitempty"`
	TimeZone                *string `json:"time_zone,omitempty"`
	RegistrationWarningDays *int32  `json:"registration_warning_days,omitempty"`
}

// DefaultName identifies an installation whose operator has not named it.
const DefaultName = "Shadetree"

// Identity contains only values appropriate for display before sign-in.
type Identity struct {
	Name        string `json:"name"`
	ShortName   string `json:"short_name"`
	AccentColor string `json:"accent_color"`
}

// Public resolves installation defaults. An absent short name follows
// subsequent renames until the administrator sets it explicitly.
func (s Settings) Public() Identity {
	v := Identity{Name: DefaultName, AccentColor: "#1f4a38"}
	if s.Name != nil && strings.TrimSpace(*s.Name) != "" {
		v.Name = *s.Name
	}
	v.ShortName = v.Name
	if s.ShortName != nil {
		v.ShortName = *s.ShortName
	}
	if s.AccentColor != nil && validColor(*s.AccentColor) {
		v.AccentColor = strings.ToLower(*s.AccentColor)
	}
	return v
}

func validColor(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	_, err := hex.DecodeString(s[1:])
	return err == nil
}

// Validate checks the complete settings after applying an edit. It
// accepts international postal and telephone formats as printable text.
func (s Settings) Validate() error {
	for _, v := range []*string{s.Name, s.ShortName, s.AddressLine1, s.AddressLine2, s.City, s.Region, s.PostalCode, s.Country, s.Phone, s.Email, s.TimeZone} {
		if v == nil {
			continue
		}
		if *v == "" || strings.TrimSpace(*v) != *v || !utf8.ValidString(*v) || strings.IndexFunc(*v, unicode.IsControl) >= 0 {
			return validation.Error("site fields must contain text without control characters or surrounding spaces")
		}
		if utf8.RuneCountInString(*v) > 256 {
			return validation.Error("site fields other than the website may contain up to 256 characters")
		}
	}
	if s.AccentColor != nil && !validColor(*s.AccentColor) {
		return validation.Error("accent color must be #RRGGBB")
	}
	if s.Email != nil {
		a, err := mail.ParseAddress(*s.Email)
		if err != nil || a.Address != *s.Email {
			return validation.Error("email must be a single email address")
		}
	}
	if s.URL != nil {
		u, err := url.Parse(*s.URL)
		if err != nil || len(*s.URL) > 2048 || !utf8.ValidString(*s.URL) || strings.IndexFunc(*s.URL, unicode.IsSpace) >= 0 ||
			strings.IndexFunc(*s.URL, unicode.IsControl) >= 0 || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
			return validation.Error("url must be an HTTP or HTTPS website without credentials, up to 2048 bytes")
		}
	}
	if s.TimeZone != nil && !validation.IANATimeZone(*s.TimeZone) {
		return validation.Error("time_zone must be an IANA time zone name")
	}
	if s.RegistrationWarningDays != nil && *s.RegistrationWarningDays < 0 {
		return validation.Error("registration_warning_days cannot be negative")
	}
	return nil
}
