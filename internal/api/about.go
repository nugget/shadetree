package api

import (
	"net/http"
	"regexp"
	"time"

	"github.com/nugget/shadetree/internal/buildinfo"
	"github.com/nugget/shadetree/internal/store"
)

// aboutResponse identifies the running server for members and
// administrators. The links follow the /releases/tag and /commit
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
	ReleaseTag    string `json:"release_tag,omitempty"`
	ReleaseURL    string `json:"release_url,omitempty"`
	CommitURL     string `json:"commit_url,omitempty"`
}

// Only strip suffixes produced by scripts/describe. A prerelease or Go
// pseudo-version can start with a tag that was never released.
var releaseVersion = regexp.MustCompile(`^(v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*))(-[1-9][0-9]*-g[0-9a-f]{4,64})?(-dirty)?$`)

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
	if match := releaseVersion.FindStringSubmatch(info.Version); match != nil {
		v.ReleaseTag = match[1]
		v.ReleaseURL = info.Source + "/releases/tag/" + v.ReleaseTag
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
