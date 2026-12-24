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

// A page navigation carries no session ID. Render only public identity here.
// Each page loads its data through the same protected API as other clients.
func (s server) browserPages(mux *routeMux) {
	mux.HandleFunc("GET /{$}", s.appPage("app/fleet.html"))
	mux.HandleFunc("GET /api/v1/auth/{$}", s.browserPage("signin/index.html", "signin/form.html"))
	mux.HandleFunc("GET /app/vehicle/{id}", s.appPage("app/vehicle.html", "app/color.html", "app/image.html", "app/fuel.html"))
	mux.HandleFunc("GET /app/vehicle/{id}/timeline", s.appPage("app/timeline.html", "app/fuel.html"))
	mux.HandleFunc("GET /app/vehicle/{id}/fuel", s.appPage("app/fuel-history.html", "app/fuel.html"))
	mux.HandleFunc("GET /app/vehicle/{id}/fuel/new", s.appPage("app/fillup.html", "app/fuel.html"))

	mux.HandleFunc("GET /app/work/{id}", s.appPage("app/work.html", "app/fuel.html"))
	mux.HandleFunc("GET /app/media/{id}", s.appPage("app/file.html"))

	profile := s.appPage("app/sections.html", "app/personal.html", "app/profile.html", "app/image.html")
	mux.HandleFunc("GET /app/preferences", profile)
	mux.HandleFunc("GET /app/preferences/profile", profile)
	for _, section := range []string{"appearance", "vehicles", "security"} {
		mux.HandleFunc("GET /app/preferences/"+section, s.appPage("app/sections.html", "app/personal.html", "app/"+section+".html"))
	}
	identity := s.appPage("app/sections.html", "app/site.html", "app/settings.html", "app/identity.html", "app/color.html", "app/image.html")
	mux.HandleFunc("GET /app/settings", identity)
	mux.HandleFunc("GET /app/settings/identity", identity)
	for _, section := range []string{"contact", "defaults"} {
		mux.HandleFunc("GET /app/settings/"+section, s.appPage("app/sections.html", "app/site.html", "app/settings.html", "app/"+section+".html"))
	}
	mux.HandleFunc("GET /app/settings/accounts", s.appPage("app/sections.html", "app/site.html", "app/accounts.html"))
	mux.HandleFunc("GET /app/accounts", s.public(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/app/settings/accounts", http.StatusPermanentRedirect)
	}))

	mux.HandleFunc("GET /api/v1/auth/auth.js", browserAsset("signin/auth.js", "text/javascript"))
	mux.HandleFunc("GET /app/exifr.js", browserAsset("exifr/lite.esm.js", "text/javascript"))
	mux.HandleFunc("GET /app/exifr/LICENSE", browserAsset("exifr/LICENSE", "text/plain; charset=utf-8"))
	mux.HandleFunc("GET /app/maplibre-gl.mjs", s.compressedScript(mapLibrary, referencePolicy))
	mux.HandleFunc("GET /app/maplibre-gl-worker.mjs", s.compressedScript(mapWorker, mapPolicy))
	mux.HandleFunc("GET /app/maplibre/LICENSE", browserAsset("maplibre/LICENSE.txt", "text/plain; charset=utf-8"))
	mux.HandleFunc("GET /app/styles.css", browserAsset("app/styles.css", "text/css"))
	mux.HandleFunc("GET /app/work.css", browserAsset("app/work.css", "text/css"))
	mux.HandleFunc("GET /app/activity.css", browserAsset("app/activity.css", "text/css"))
	mux.HandleFunc("GET /app/fuel.css", browserAsset("app/fuel.css", "text/css"))
	mux.HandleFunc("GET /app/picker.css", browserAsset("app/picker.css", "text/css"))
	mux.HandleFunc("GET /app/settings.css", browserAsset("app/settings.css", "text/css"))
	for _, name := range []string{
		"format", "session", "shell", "vehicles", "picker", "fleet", "vehicle", "activity", "overview", "timeline", "work", "file", "reader", "media", "personal", "profile",
		"appearance", "preferences", "order", "reorder", "accounts", "settings", "color", "image",
		"fuel", "fuel-history", "fillup", "fill-draft", "fill-photos", "photo-data", "fill-stop", "fill-map", "street-map", "fill-checks",
	} {
		path := "app/" + name + ".js"
		mux.HandleFunc("GET /"+path, browserAsset(path, "text/javascript"))
	}
}

func (s server) appPage(files ...string) http.HandlerFunc {
	return s.browserPage(append([]string{"app/layout.html", "signin/form.html"}, files...)...)
}

func browserAsset(path, contentType string) http.HandlerFunc {
	data, err := browserFiles.ReadFile(path)
	if err != nil {
		panic(err)
	}
	return static(contentType, string(data))
}

func (s server) browserPage(files ...string) http.HandlerFunc {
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
		if err := page.Execute(w, publicSite(v)); err != nil {
			s.log.ErrorContext(r.Context(), "write browser page failed")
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
