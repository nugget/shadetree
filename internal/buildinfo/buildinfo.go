// Package buildinfo identifies the running Shadetree binary: its version,
// the commit and branch it was built from, when and by whom it was built,
// where its source is published, and the Go toolchain and platform that
// built it.
//
// # Stamping
//
// Builds set the link-time variables with -ldflags -X, as the justfile, the
// Dockerfile and publishing workflows do:
//
//	go build -ldflags "-X github.com/nugget/shadetree/internal/buildinfo.Version=v0.0.1" ./cmd/shadetree
//
// Published images use the release tag or sha- followed by the full commit
// ID as Version. They set Revision to the commit, Branch to main, BuildDate
// to when the build ran, BuildUser to the runner's user@host and Source to
// the repository's web address on whichever forge published it.
// A local build from the justfile sets Version from
// scripts/describe, such as v0.0.1-3-gabc1234-dirty, and the rest from the
// checkout and the machine, taking Source from origin and leaving Branch
// empty when HEAD is detached. A
// plain go build sets none of them, so [Read] falls back to what the go
// command stamped: the module version and the VCS revision and modified
// flag.
package buildinfo

import (
	"log/slog"
	"runtime"
	"runtime/debug"
	"strings"
	"time"
)

// The link-time variables. Builds set them with -ldflags -X, and nothing
// changes them at run time. Read them through [Read], which fills the gaps a
// build leaves.
var (
	// Version is the release tag, the sha- image tag or the local version
	// from scripts/describe, such as v0.0.1-3-gabc1234-dirty.
	Version string
	// Revision is the full ID of the commit that was built.
	Revision string
	// Branch is the branch that was built, such as main.
	Branch string
	// BuildDate is when the binary was built, in RFC 3339 UTC, such as
	// 2026-11-29T23:10:00Z. It is text because -X sets only strings; [Read]
	// parses it.
	BuildDate string
	// BuildUser is who built the binary, as user@host.
	BuildUser string
	// Source is the repository's web address without credentials, such as
	// https://forge.example/owner/shadetree. It names no forge of its own,
	// so a move to another host needs no code change.
	Source string
)

// Info is the build identity printed by `shadetree version`. Empty strings
// and a zero BuildDate mean unknown and are left out of the JSON,
// except Version, which is never empty, and GoVersion and Platform, which
// are always known.
type Info struct {
	// Version is the release or sha- tag, the version scripts/describe derives from
	// git describe, or the module version the go command stamped, such as
	// v0.0.0-20261129234453-65e7547f7460. It is "dev" when the build
	// recorded none of these.
	Version string `json:"version"`
	// Revision is the full commit ID.
	Revision string `json:"revision,omitempty"`
	// Branch is the branch that was built.
	Branch string `json:"branch,omitempty"`
	// Modified reports whether the build's working tree had uncommitted
	// changes.
	Modified bool `json:"modified"`
	// BuildDate is when the binary was built, in UTC.
	BuildDate time.Time `json:"build_date,omitzero"`
	// BuildUser is who built the binary, as user@host.
	BuildUser string `json:"build_user,omitempty"`
	// Source is the repository's web address.
	Source string `json:"source,omitempty"`
	// GoVersion is the Go toolchain that built the binary, such as go1.27.4.
	GoVersion string `json:"go_version"`
	// Platform is the operating system and architecture the binary runs on,
	// such as linux/amd64.
	Platform string `json:"platform"`
}

// Read returns the running binary's identity. A link-time variable that a
// build set wins over what the go command stamped. Without either, Version
// is "dev", Revision, Branch, BuildUser and Source are empty, and BuildDate is
// zero. A BuildDate stamp that isn't RFC 3339 is unknown too, rather than
// a guess. Modified is true when the go command stamped uncommitted changes
// or the version ends in -dirty, as scripts/describe writes it.
func Read() Info {
	stamped, _ := debug.ReadBuildInfo()
	return read(stamped, Info{Version: Version, Revision: Revision, Branch: Branch, BuildDate: parseDate(BuildDate),
		BuildUser: BuildUser, Source: Source})
}

// parseDate reads a BuildDate stamp as an instant in UTC, or the zero time
// for an empty or malformed one.
func parseDate(stamp string) time.Time {
	built, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return time.Time{}
	}
	return built.UTC()
}

// read combines the link-time values in linked with stamped, the go
// command's build information, which may be nil.
func read(stamped *debug.BuildInfo, linked Info) Info {
	result := linked
	result.GoVersion = runtime.Version()
	result.Platform = runtime.GOOS + "/" + runtime.GOARCH
	if stamped != nil {
		if result.Version == "" && stamped.Main.Version != "" && stamped.Main.Version != "(devel)" {
			result.Version = stamped.Main.Version
		}
		for _, setting := range stamped.Settings {
			switch setting.Key {
			case "vcs.revision":
				if result.Revision == "" {
					result.Revision = setting.Value
				}
			case "vcs.modified":
				result.Modified = result.Modified || setting.Value == "true"
			}
		}
	}
	if result.Version == "" {
		result.Version = "dev"
	}
	result.Modified = result.Modified || strings.HasSuffix(result.Version, "-dirty")
	return result
}

// LogValue reports the identity as a group with the same keys, in the same
// order, as its JSON, leaving out the same empty fields, so a log event can
// carry it as one attribute.
func (i Info) LogValue() slog.Value {
	attrs := []slog.Attr{slog.String("version", i.Version)}
	attrs = appendKnown(attrs, "revision", i.Revision)
	attrs = appendKnown(attrs, "branch", i.Branch)
	attrs = append(attrs, slog.Bool("modified", i.Modified))
	if !i.BuildDate.IsZero() {
		// slog writes a time as time.Time.MarshalJSON does, so the event
		// still matches the JSON.
		attrs = append(attrs, slog.Time("build_date", i.BuildDate))
	}
	attrs = appendKnown(attrs, "build_user", i.BuildUser)
	attrs = appendKnown(attrs, "source", i.Source)
	attrs = append(attrs, slog.String("go_version", i.GoVersion), slog.String("platform", i.Platform))
	return slog.GroupValue(attrs...)
}

// appendKnown appends key with value unless value is empty, which means
// unknown.
func appendKnown(attrs []slog.Attr, key, value string) []slog.Attr {
	if value == "" {
		return attrs
	}
	return append(attrs, slog.String(key, value))
}
