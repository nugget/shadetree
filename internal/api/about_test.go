package api

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/buildinfo"
)

func TestAboutLinks(t *testing.T) {
	t.Parallel()
	const source = "https://forge.example.test/owner/shadetree"
	const commit = "0123456789abcdef0123456789abcdef01234567"
	for _, tc := range []struct {
		name        string
		info        buildinfo.Info
		tag, commit string
	}{
		{name: "release", info: buildinfo.Info{Version: "v1.2.3", Revision: commit, Source: source},
			tag: "v1.2.3", commit: source + "/commit/" + commit},
		{name: "between releases", info: buildinfo.Info{Version: "v1.2.3-4-g0123456", Branch: "main", Revision: commit, Source: source},
			tag: "v1.2.3", commit: source + "/commit/" + commit},
		{name: "dirty checkout", info: buildinfo.Info{Version: "v1.2.3-4-g0123456-dirty", Modified: true, Revision: commit, Source: source},
			tag: "v1.2.3", commit: source + "/commit/" + commit},
		{name: "modified release tree", info: buildinfo.Info{Version: "v1.2.3", Revision: commit, Modified: true, Source: source},
			tag: "v1.2.3", commit: source + "/commit/" + commit},
		{name: "dirty tag", info: buildinfo.Info{Version: "v0.10.0-dirty", Modified: true, Source: source}, tag: "v0.10.0"},
		{name: "longer hash", info: buildinfo.Info{Version: "v10.0.12-143-g0123456789ab", Source: source}, tag: "v10.0.12"},
		{name: "before the first tag", info: buildinfo.Info{Version: "0123456", Revision: commit, Source: source},
			commit: source + "/commit/" + commit},
		{name: "prerelease", info: buildinfo.Info{Version: "v1.2.3-rc.1", Source: source}},
		{name: "pseudo-version", info: buildinfo.Info{Version: "v1.2.4-0.20261224000000-0123456789ab", Source: source}},
		{name: "invalid hash", info: buildinfo.Info{Version: "v1.2.3-4-g012345z", Source: source}},
		{name: "trailing path", info: buildinfo.Info{Version: "v1.2.3-4-g0123456/other", Source: source}},
		{name: "leading zero", info: buildinfo.Info{Version: "v1.02.3", Source: source}},
		{name: "no source", info: buildinfo.Info{Version: "v1.2.3", Revision: commit}},
		{name: "plain build", info: buildinfo.Info{Version: "dev"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := about(tc.info, time.Time{}, 0)
			if got.Version != tc.info.Version || got.Branch != tc.info.Branch || got.Revision != tc.info.Revision {
				t.Errorf("build = %q on %q at %q, want %q on %q at %q", got.Version, got.Branch, got.Revision,
					tc.info.Version, tc.info.Branch, tc.info.Revision)
			}
			var release string
			if tc.tag != "" {
				release = source + "/releases/tag/" + tc.tag
			}
			if got.ReleaseTag != tc.tag || got.ReleaseURL != release {
				t.Errorf("release = %q at %q, want %q at %q", got.ReleaseTag, got.ReleaseURL, tc.tag, release)
			}
			if got.CommitURL != tc.commit || got.SourceURL != tc.info.Source {
				t.Errorf("links = %q %q, want %q %q", got.CommitURL, got.SourceURL, tc.commit, tc.info.Source)
			}
		})
	}
}

func TestAboutTimes(t *testing.T) {
	t.Parallel()
	zone := time.FixedZone("source", -6*3600)
	built := time.Date(2026, 6, 16, 9, 0, 0, 0, zone)
	started := time.Date(2026, 6, 17, 3, 30, 0, 0, zone)
	got := about(buildinfo.Info{Version: "dev", BuildDate: built}, started, 90*time.Minute+999*time.Millisecond)
	if got.BuildDate == nil || !got.BuildDate.Equal(built) || got.BuildDate.Location() != time.UTC ||
		!got.StartedAt.Equal(started) || got.StartedAt.Location() != time.UTC || got.UptimeSeconds != 5400 {
		t.Fatalf("about times = %v %v %d", got.BuildDate, got.StartedAt, got.UptimeSeconds)
	}
	if about(buildinfo.Info{Version: "dev"}, started, 0).BuildDate != nil {
		t.Fatal("an unknown build date must be omitted")
	}
}

func TestAboutRoute(t *testing.T) {
	t.Parallel()
	before := time.Now()
	h, _, member, admin := adminFixture(t)
	request(t, h, 400, "GET", "/api/v1/about?detail=1", member, "", "")
	request(t, h, 200, "GET", "/api/v1/about", admin, "", "")
	rec := request(t, h, 200, "GET", "/api/v1/about", member, "", "")
	var got aboutResponse
	dec := json.NewDecoder(rec.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&got); err != nil {
		t.Fatal(err)
	}
	info := buildinfo.Read()
	if got.Version != info.Version || got.GoVersion != info.GoVersion || got.Platform != info.Platform ||
		got.StartedAt.Before(before.Truncate(time.Microsecond)) || got.StartedAt.After(time.Now()) || got.UptimeSeconds < 0 {
		t.Fatalf("about = %+v, want the running build %+v", got, info)
	}
}
