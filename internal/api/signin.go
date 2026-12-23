package api

import (
	"embed"
	"html/template"
	"math"
	"net/http"
	"path"
	"strconv"

	"github.com/nugget/shadetree/internal/store"
)

//go:embed signin/* app/*.html app/*.css app/*.js
var browserFiles embed.FS

// A page navigation carries no session ID. Render only public identity here.
// Each page loads its data through the same protected API as other clients.
func (s server) browserPages(mux *http.ServeMux) {
	mux.HandleFunc("GET /{$}", s.browserPage("app/layout.html", "app/fleet.html", "signin/form.html"))
	mux.HandleFunc("GET /api/v1/auth/{$}", s.browserPage("signin/index.html", "signin/form.html"))
	for path, name := range map[string]string{
		"vehicle/{id}": "vehicle", "preferences": "preferences", "accounts": "accounts", "settings": "settings",
	} {
		mux.HandleFunc("GET /app/"+path, s.browserPage("app/layout.html", "app/"+name+".html"))
	}
	mux.HandleFunc("GET /api/v1/auth/auth.js", browserAsset("signin/auth.js", "text/javascript"))
	mux.HandleFunc("GET /app/styles.css", browserAsset("app/styles.css", "text/css"))
	for _, name := range []string{"session", "shell", "fleet", "vehicle", "preferences", "accounts", "settings"} {
		path := "app/" + name + ".js"
		mux.HandleFunc("GET /"+path, browserAsset(path, "text/javascript"))
	}
}

func browserAsset(path, contentType string) http.HandlerFunc {
	data, err := browserFiles.ReadFile(path)
	if err != nil {
		panic(err)
	}
	return static(contentType, string(data))
}

func (s server) browserPage(files ...string) http.HandlerFunc {
	pageName := path.Base(files[0])
	page := template.Must(template.New(pageName).Funcs(template.FuncMap{"foreground": foreground}).ParseFS(browserFiles, files...))
	return s.public(func(w http.ResponseWriter, r *http.Request) {
		v, err := store.SiteIdentity(r.Context(), s.db)
		if err != nil {
			s.databaseError(w, r, "read_site_identity", err)
			return
		}
		referenceHeaders(w, "text/html; charset=utf-8")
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
