package api

import (
	_ "embed"
	"html/template"
	"math"
	"net/http"
	"strconv"

	"github.com/nugget/shadetree/internal/store"
)

//go:embed signin/index.html
var signInHTML string

//go:embed signin/auth.js
var signInJS string

func (s server) signInPage(mux *http.ServeMux) {
	page := template.Must(template.New("sign-in").Funcs(template.FuncMap{"foreground": foreground}).Parse(signInHTML))
	mux.HandleFunc("GET /api/v1/auth/{$}", s.public(func(w http.ResponseWriter, r *http.Request) {
		v, err := store.SiteIdentity(r.Context(), s.db)
		if err != nil {
			s.databaseError(w, r, "read_site_identity", err)
			return
		}
		referenceHeaders(w, "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if err := page.Execute(w, publicSite(v)); err != nil {
			s.log.ErrorContext(r.Context(), "write sign-in page failed")
		}
	}))
	mux.HandleFunc("GET /api/v1/auth/auth.js", static("text/javascript", signInJS))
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
