package account

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/validation"
)

// Profile is the complete set of administrator-editable account fields.
// Supply an explicit role. An empty display name uses the username on
// work records. Neither name identifies a credential.
type Profile struct {
	Username    string `json:"username"`
	DisplayName string `json:"display_name,omitempty"`
	Role        string `json:"role"`
}

// User is the administrator's view of a local account. A nil Disabled
// means enabled. Only an outstanding, unexpired link is shown. A passkey
// remains registered while the account is disabled. PictureURL is a protected
// path, omitted when the picture is unset or the account is disabled.
type User struct {
	ID pgtype.UUID `json:"id"`
	Profile
	Disabled    *time.Time   `json:"disabled,omitempty"`
	HasPasskey  bool         `json:"has_passkey"`
	PendingLink *PendingLink `json:"pending_link,omitempty"`
	PictureURL  string       `json:"picture_url,omitempty"`
}

// PendingLink identifies a pending invitation or recovery without exposing
// the URL, secret or digest. IssuedBy is absent for CLI-issued links.
type PendingLink struct {
	ID       pgtype.UUID  `json:"id"`
	Recovery bool         `json:"recovery"`
	Expires  time.Time    `json:"expires"`
	IssuedBy *pgtype.UUID `json:"issued_by,omitempty"`
}

// ValidUsername checks a login name for both HTTP and CLI use.
func ValidUsername(name string) bool {
	return name != "" && !strings.HasPrefix(name, "-") && printable(name)
}

func printable(name string) bool {
	return utf8.ValidString(name) && strings.TrimSpace(name) == name && strings.IndexFunc(name, unicode.IsControl) < 0
}

// Validate checks an API profile before storage. Keep the UTF-8 username
// within PostgreSQL's unique index budget.
func (p Profile) Validate() error {
	if !ValidUsername(p.Username) || utf8.RuneCountInString(p.Username) > 256 {
		return validation.Error("username requires 1 to 256 characters without a leading dash, control characters or surrounding spaces")
	}
	if !printable(p.DisplayName) || utf8.RuneCountInString(p.DisplayName) > 256 {
		return validation.Error("display_name accepts up to 256 characters without control characters or surrounding spaces")
	}
	switch p.Role {
	case "admin", "member", "viewer":
		return nil
	default:
		return validation.Error("role must be viewer, member or admin")
	}
}
