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
		p["description"] = "Release tag, sha- followed by the commit for an image built from main, a git describe name for a local build, or dev when the build recorded none."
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
	case "source_url", "release_url", "commit_url":
		p["format"] = "uri"
	}
}
