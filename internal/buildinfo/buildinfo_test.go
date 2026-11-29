package buildinfo

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"runtime"
	"runtime/debug"
	"testing"
)

func TestRead(t *testing.T) {
	t.Parallel()
	vcs := &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}, Settings: []debug.BuildSetting{
		{Key: "vcs.revision", Value: "1111111111111111111111111111111111111111"},
		{Key: "vcs.modified", Value: "true"},
	}}
	release := Info{Version: "v0.0.1", Revision: "2222222222222222222222222222222222222222", Branch: "main",
		BuildDate: "2026-11-29T23:10:00Z", BuildUser: "runner@build-host"}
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
			if got := read(test.stamped, test.linked); got != test.want {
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
		{Version: "v0.0.1", Revision: "abc", Branch: "main", Modified: true, BuildDate: "2026-11-29T23:10:00Z",
			BuildUser: "user@host", GoVersion: "go1.27.4", Platform: "linux/amd64"},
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
