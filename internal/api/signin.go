package api

import (
	"embed"
	"html/template"
	"math"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/nugget/shadetree/internal/site"
	"github.com/nugget/shadetree/internal/store"
)

//go:embed signin/* app/*.html app/*.css app/*.js exifr/* maplibre/LICENSE.txt
var browserFiles embed.FS

//go:embed maplibre/maplibre-gl.mjs.gz
var mapLibrary string

//go:embed maplibre/maplibre-gl-worker.mjs.gz
var mapWorker string

// Only the fillup document and its dedicated worker may fetch street tiles.
var mapPolicy = strings.Replace(referencePolicy, "connect-src 'self'", "connect-src 'self' https://tiles.openfreemap.org", 1)

// Keep the public page and asset allowlist explicit. Embedding a new file
// does not make it reachable until its route is registered here.
func (s server) browserRoutes() map[string]http.HandlerFunc {
	profile := s.appPage("app/sections.html", "app/personal.html", "app/profile.html", "app/image.html")
	identity := s.appPage("app/sections.html", "app/site.html", "app/settings.html", "app/identity.html", "app/color.html", "app/image.html")
	// Literal routes such as fuel and edit take precedence over named lamps.
	vehicle := s.guestPage("app/vehicle.html", "app/vehicle-panel.html", "app/service-setup.html", "app/image.html", "app/fuel.html")
	work := s.guestPage("app/work.html")
	routes := map[string]http.HandlerFunc{
		"/{$}":                       s.guestPage("app/fleet.html"),
		"/api/v1/auth/{$}":           s.browserPage(false, "signin/index.html", "signin/form.html"),
		"/app/services":              s.guestPage("app/services.html", "app/image.html"),
		"/app/vehicle/{id}/schedule": s.guestPage("app/schedule.html"),
		"/app/vehicle/{id}":          vehicle,
		"/app/vehicle/{id}/{lamp}":   vehicle,
		"/app/vehicle/{id}/edit":     s.appPage("app/vehicle-edit.html", "app/color.html", "app/image.html"),
		"/app/vehicle/{id}/timeline": s.guestPage("app/timeline.html", "app/vehicle-panel.html"),
		"/app/vehicle/{id}/fuel":     s.guestPage("app/fuel-history.html", "app/vehicle-panel.html"),
		"/app/vehicle/{id}/fuel/new": s.appPage("app/fillup.html", "app/fuel.html"),
		"/app/work/{id}":             work,
		"/app/media/{id}":            s.guestPage("app/file.html"),
		"/app/about":                 s.appPage("app/about.html"),
		"/app/preferences":           profile,
		"/app/preferences/profile":   profile,
		"/app/settings":              identity,
		"/app/settings/identity":     identity,
		"/app/settings/accounts":     s.appPage("app/sections.html", "app/site.html", "app/accounts.html", "app/image.html"),

		"/app/vehicle/{id}/wheel-sets/{setID}/edit": s.appPage("app/wheel-set-edit.html"),

		"/api/v1/auth/auth.js":        browserAsset("signin/auth.js", "text/javascript"),
		"/app/shadetree.png":          static("image/png", string(site.Logomark.Default())),
		"/app/exifr.js":               browserAsset("exifr/lite.esm.js", "text/javascript"),
		"/app/exifr/LICENSE":          browserAsset("exifr/LICENSE", "text/plain; charset=utf-8"),
		"/app/maplibre-gl.mjs":        s.compressedScript(mapLibrary, referencePolicy),
		"/app/maplibre-gl-worker.mjs": s.compressedScript(mapWorker, mapPolicy),
		"/app/maplibre/LICENSE":       browserAsset("maplibre/LICENSE.txt", "text/plain; charset=utf-8"),
	}
	for _, section := range []string{"record", "photos", "measurements", "squawks"} {
		routes["/app/work/{id}/"+section] = work
	}
	for _, section := range []string{"appearance", "date-time", "units", "vehicles", "security"} {
		routes["/app/preferences/"+section] = s.appPage("app/sections.html", "app/personal.html", "app/"+section+".html")
	}
	for _, section := range []string{"contact", "defaults"} {
		routes["/app/settings/"+section] = s.appPage("app/sections.html", "app/site.html", "app/settings.html", "app/"+section+".html")
	}
	for _, name := range []string{"styles", "dashboard", "wheels", "services", "work", "activity", "fuel", "picker", "settings"} {
		path := "app/" + name + ".css"
		routes["/"+path] = browserAsset(path, "text/css")
	}
	for _, name := range []string{
		"forms", "format", "timestamp", "distance", "records", "session", "shell", "capture", "vehicle-upload", "vehicles", "picker", "fleet", "vehicle", "vehicle-edit", "dashboard", "vehicle-panel", "logbook", "indicators", "service-setup", "service-editor", "services", "schedule",
		"activity", "overview", "instrument", "related-services", "wheels", "wheel-set-edit", "wheel-editor", "wheel-layout", "timeline", "lamp-panel", "work", "work-header", "work-services", "start-work", "journal", "file", "reader", "media", "personal", "profile", "picture",
		"appearance", "date-time", "units", "preferences", "adaptive-text", "vehicle-order", "order", "reorder", "accounts", "about", "settings", "color", "image",
		"fuel", "fuel-history", "fillup", "fill-draft", "fill-photos", "photo-data", "fill-stop", "fill-map",
		"fill-distance", "street-map", "fill-checks", "fill-trip", "measurement", "measurement-values", "measurement-edit", "tire-pressure", "wheel-readings",
	} {
		path := "app/" + name + ".js"
		routes["/"+path] = browserAsset(path, "text/javascript")
	}
	return routes
}

func (s server) appPage(files ...string) http.HandlerFunc {
	return s.browserPage(false, appTemplates(files)...)
}

// Only pages that can render without an account may skip the sign-in form.
func (s server) guestPage(files ...string) http.HandlerFunc {
	return s.browserPage(true, appTemplates(files)...)
}

func appTemplates(files []string) []string {
	return append([]string{"app/layout.html", "app/components.html", "app/icons.html", "signin/form.html"}, files...)
}

func browserAsset(path, contentType string) http.HandlerFunc {
	data, err := browserFiles.ReadFile(path)
	if err != nil {
		panic(err)
	}
	return static(contentType, string(data))
}

// A page navigation carries no session ID. Render only public identity here.
// Each page loads its data through the same protected API as other clients.
func (s server) browserPage(guestPage bool, files ...string) http.HandlerFunc {
	policy := referencePolicy
	if slices.Contains(files, "app/fillup.html") {
		policy = mapPolicy
	}
	pageName := path.Base(files[0])
	page := template.Must(template.New(pageName).Funcs(template.FuncMap{
		"foreground":    foreground,
		"defaultAccent": func() string { return site.Settings{}.Public().AccentColor },
	}).ParseFS(browserFiles, files...))
	return s.public(func(w http.ResponseWriter, r *http.Request) {
		v, err := store.SiteIdentity(r.Context(), s.db)
		if err != nil {
			s.databaseError(w, r, "read_site_identity", err)
			return
		}
		staticHeaders(w, "text/html; charset=utf-8", policy)
		w.Header().Set("Cache-Control", "no-store")
		data := struct {
			publicIdentity
			Guests    bool
			GuestPage bool
		}{publicIdentity: publicSite(v), GuestPage: guestPage}
		if s.guests {
			data.Guests, err = store.GuestAuthorized(r.Context(), s.db)
			if err != nil {
				s.databaseError(w, r, "check_guest_access", err)
				return
			}
		}
		if err := page.Execute(w, data); err != nil {
			s.requestLogger(r.Context()).ErrorContext(r.Context(), "write browser page failed")
		}
	})
}

// Choose whichever of black and white has higher contrast against the
// validated sRGB accent, including very pale workshop colors.
func foreground(color string) string {
	rgb, err := strconv.ParseUint(color[1:], 16, 24)
	if err != nil {
		return "white"
	}
	linear := func(c uint64) float64 {
		v := float64(c&255) / 255
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	luminance := 0.2126*linear(rgb>>16) + 0.7152*linear(rgb>>8) + 0.0722*linear(rgb)
	if (luminance+0.05)/0.05 > 1.05/(luminance+0.05) {
		return "black"
	}
	return "white"
}
