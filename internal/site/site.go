// Package site defines the settings that make one installation of
// Shadetree its own, such as what it is called and its logo, and the rules
// that need no database. An administrator changes them in the browser and
// package store keeps them in the database, so changing one needs no
// redeploy. The struct tags below are the change history's format.
package site

import (
	"time"

	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/document"
	"github.com/nugget/shadetree/internal/files"
)

// DefaultName is what the pages call a site that has no name of its own.
const DefaultName = "Shadetree"

// MaxLogoBytes is the largest logo the settings page takes, in bytes. A
// header logo needs far less, and the form that carries it must fit the
// pages' 1 MiB request limit.
const MaxLogoBytes = 500_000

// Fields is the settings as an administrator saves them, and so the whole
// of a save: a setting left at its zero value has its default. Settings
// embeds Fields, so it must never get encoding, scanning, String, or
// LogValue methods: they would be promoted.
type Fields struct {
	// SiteName is what the site is called, in every page's title and
	// header. Empty means [DefaultName].
	SiteName string `json:"site_name"`
	// LogoSHA256 names the logo that every page's header shows, a file in
	// the file store that [LogoType] accepts, or is nil for none.
	LogoSHA256 *files.Digest `json:"logo_sha256"`
}

// Settings is the settings as stored: their Fields, and when they last
// changed, in UTC, which is zero until the first save.
type Settings struct {
	Fields
	UpdatedAt time.Time `json:"updated_at"`
}

// Normalize trims f's text and checks every rule that needs no database,
// returning the first problem as a *[check.Error]. Running it again changes
// nothing. Whether the logo is in the file store, and of a type that
// [LogoType] accepts, is for whoever stores it to check.
func (f *Fields) Normalize() error {
	if err := check.ShortText("site_name", &f.SiteName); err != nil {
		return err
	}
	if f.LogoSHA256 != nil && f.LogoSHA256.IsZero() {
		return &check.Error{Field: "logo_sha256", Problem: "must not be the zero digest"}
	}
	return nil
}

// LogoType reports whether a file of type t can be the logo: a PNG or a
// JPEG, the images that [document.Sniff] knows. A PDF can't be shown in an
// img element.
func LogoType(t document.ContentType) bool { return t == document.PNG || t == document.JPEG }
