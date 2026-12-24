package buildinfo

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"runtime"
	"runtime/debug"
	"testing"
	"time"
)

// built is the synthetic build time the tests stamp, 2026-11-29T23:10:00Z.
var built = time.Date(2026, 11, 29, 23, 10, 0, 0, time.UTC)

func TestRead(t *testing.T) {
	t.Parallel()
	vcs := &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}, Settings: []debug.BuildSetting{
		{Key: "vcs.revision", Value: "1111111111111111111111111111111111111111"},
		{Key: "vcs.modified", Value: "true"},
	}}
	release := Info{Version: "v0.0.1", Revision: "2222222222222222222222222222222222222222", Branch: "main",
		BuildDate: built, BuildUser: "runner@build-host", Source: "https://forge.example/owner/shadetree"}
	tests := []struct {
		name    string
		stamped *debug.BuildInfo
		linked  Info
		want    Info
	}{
		{name: "nothing recorded", want: Info{Version: "dev"}},
		{name: "a development module", stamped: &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}},
			want: Info{Version: "dev"}},
		{name: "a module version", stamped: &debug.BuildInfo{Main: debug.Module{Version: "v0.0.1"}},
			want: Info{Version: "v0.0.1"}},
		{name: "a link-time version over the module version",
			stamped: &debug.BuildInfo{Main: debug.Module{Version: "v0.0.9"}}, linked: Info{Version: "v0.0.1"},
			want: Info{Version: "v0.0.1"}},
		{name: "VCS stamping", stamped: vcs,
			want: Info{Version: "dev", Revision: "1111111111111111111111111111111111111111", Modified: true}},
		{name: "a release build", linked: release, want: release},
		{name: "link-time values over VCS stamping", stamped: vcs,
			linked: Info{Version: "v0.0.2", Revision: "3333333333333333333333333333333333333333"},
			want:   Info{Version: "v0.0.2", Revision: "3333333333333333333333333333333333333333", Modified: true}},
		{name: "a dirty describe", linked: Info{Version: "v0.0.1-3-gabc1234-dirty"},
			want: Info{Version: "v0.0.1-3-gabc1234-dirty", Modified: true}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			test.want.GoVersion, test.want.Platform = runtime.Version(), runtime.GOOS+"/"+runtime.GOARCH
			got := read(test.stamped, test.linked)
			if !got.BuildDate.Equal(test.want.BuildDate) {
				t.Errorf("read() BuildDate = %v, want %v", got.BuildDate, test.want.BuildDate)
			}
			got.BuildDate, test.want.BuildDate = time.Time{}, time.Time{}
			if got != test.want {
				t.Errorf("read() = %+v\nwant %+v", got, test.want)
			}
		})
	}
}

// TestLogValueMatchesJSON checks that a log event carries the identity with
// the same keys, in the same order, as its JSON, leaving out the same empty
// fields.
func TestLogValueMatchesJSON(t *testing.T) {
	t.Parallel()
	for _, info := range []Info{
		{Version: "dev", GoVersion: "go1.27.4", Platform: "linux/amd64"},
		{Version: "v0.0.1", Revision: "abc", Branch: "main", Modified: true, BuildDate: built,
			BuildUser: "user@host", Source: "https://forge.example/owner/shadetree", GoVersion: "go1.27.4", Platform: "linux/amd64"},
	} {
		var log bytes.Buffer
		slog.New(slog.NewJSONHandler(&log, nil)).Info("starting", "build", info)
		var event struct {
			Build json.RawMessage `json:"build"`
		}
		if err := json.Unmarshal(log.Bytes(), &event); err != nil {
			t.Fatalf("parse log %q: %v", log.String(), err)
		}
		want, err := json.Marshal(info)
		if err != nil {
			t.Fatalf("marshal %+v: %v", info, err)
		}
		if string(event.Build) != string(want) {
			t.Errorf("logged build = %s\nwant %s", event.Build, want)
		}
	}
}

// TestReadLinkTimeVariables checks that Read reports the variables a build
// sets with -ldflags -X. It changes them, so it does not run in parallel.
func TestReadLinkTimeVariables(t *testing.T) {
	saved := [...]string{Version, Revision, Branch, BuildDate, BuildUser, Source}
	t.Cleanup(func() {
		Version, Revision, Branch, BuildDate, BuildUser, Source = saved[0], saved[1], saved[2], saved[3], saved[4], saved[5]
	})
	Version, Revision, Branch = "v0.0.1", "2222222222222222222222222222222222222222", "main"
	BuildDate, BuildUser = "2026-11-29T23:10:00Z", "runner@build-host"
	Source = "https://forge.example/owner/shadetree"
	got := Read()
	if got.Version != Version || got.Revision != Revision || got.Branch != Branch || !got.BuildDate.Equal(built) ||
		got.BuildDate.Location() != time.UTC || got.BuildUser != BuildUser || got.Source != Source {
		t.Fatalf("Read() = %+v, want the link-time variables", got)
	}
}

// TestParseDate checks how Read reads a BuildDate stamp: as an instant in
// UTC, or as unknown when the build stamped none or a malformed one.
func TestParseDate(t *testing.T) {
	t.Parallel()
	tests := []struct {
		stamp string
		want  time.Time
	}{
		{stamp: "2026-11-29T23:10:00Z", want: built},
		{stamp: "2026-11-29T17:10:00-06:00", want: built},
		{stamp: ""},
		{stamp: "2026-11-29"},
		{stamp: "yesterday"},
		{stamp: "2026-11-29 23:10:00"},
	}
	for _, test := range tests {
		got := parseDate(test.stamp)
		if !got.Equal(test.want) || (!got.IsZero() && got.Location() != time.UTC) {
			t.Errorf("parseDate(%q) = %v, want %v in UTC", test.stamp, got, test.want)
		}
	}
}
