package api

import (
	"net/http"
	"regexp"
	"time"

	"github.com/nugget/shadetree/internal/buildinfo"
	"github.com/nugget/shadetree/internal/store"
)

// aboutResponse identifies the running server for an administrator
// checking what is deployed. The links follow the /releases/tag and /commit
// layout that GitHub, Gitea and Forgejo share, under the stamped source
// address, so a move between those forges needs no code change.
type aboutResponse struct {
	Version   string     `json:"version"`
	Revision  string     `json:"revision,omitempty"`
	Branch    string     `json:"branch,omitempty"`
	Modified  bool       `json:"modified"`
	BuildDate *time.Time `json:"build_date,omitempty"`
	GoVersion string     `json:"go_version"`
	Platform  string     `json:"platform"`
	StartedAt time.Time  `json:"started_at"`
	// Uptime comes from the server's monotonic clock, so a browser with a
	// skewed clock still shows how long the process has run.
	UptimeSeconds int64  `json:"uptime_seconds"`
	SourceURL     string `json:"source_url,omitempty"`
	ReleaseURL    string `json:"release_url,omitempty"`
	CommitURL     string `json:"commit_url,omitempty"`
}

// releaseTag matches the tags the release workflow accepts. Builds between
// releases link to their commit and have no release notes of their own.
var releaseTag = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

func about(info buildinfo.Info, started time.Time, uptime time.Duration) aboutResponse {
	v := aboutResponse{
		Version: info.Version, Revision: info.Revision, Branch: info.Branch, Modified: info.Modified,
		GoVersion: info.GoVersion, Platform: info.Platform, SourceURL: info.Source,
		StartedAt: started.UTC(), UptimeSeconds: int64(uptime / time.Second),
	}
	if !info.BuildDate.IsZero() {
		built := info.BuildDate.UTC()
		v.BuildDate = &built
	}
	if info.Source == "" {
		return v
	}
	if releaseTag.MatchString(info.Version) && !info.Modified {
		v.ReleaseURL = info.Source + "/releases/tag/" + info.Version
	}
	if info.Revision != "" {
		v.CommitURL = info.Source + "/commit/" + info.Revision
	}
	return v
}

func (s server) about(w http.ResponseWriter, r *http.Request, _ store.Actor) {
	if !s.emptyRequest(w, r) {
		return
	}
	s.write(r.Context(), w, http.StatusOK, about(buildinfo.Read(), s.started, time.Since(s.started)))
}
