package api

import "reflect"

// The shared instant description concerns recorded observations, which
// does not fit a build or process time.
func describeAboutField(typ reflect.Type, name string, p map[string]any) {
	if typ != reflect.TypeFor[aboutResponse]() {
		return
	}
	switch name {
	case "version":
		p["description"] = "Release tag or git describe name such as v1.2.3-4-g0123456. Unstamped builds report the Go module version or dev if unknown."
	case "revision":
		p["description"] = "Full ID of the commit that was built."
	case "modified":
		p["description"] = "True when the build's working tree had uncommitted changes."
	case "build_date":
		p["description"] = "When the binary was built, in UTC."
	case "started_at":
		p["description"] = "When this server process started serving, in UTC."
	case "uptime_seconds":
		p["minimum"] = 0
		p["description"] = "Whole seconds since started_at by the server's clock."
	case "release_tag":
		p["description"] = "Exact or nearest release tag identified by the build version. Omitted with release_url when the tag or source address is unknown."
	case "release_url":
		p["format"] = "uri"
		p["description"] = "Release notes for release_tag. A build may include changes since that release."
	case "source_url", "commit_url":
		p["format"] = "uri"
	}
}
