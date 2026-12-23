package api

import (
	_ "embed"
	"net/http"
)

//go:embed signin/index.html
var signInHTML string

//go:embed signin/auth.js
var signInJS string

// A small same-origin landing page lets an operator use a provisioning
// link before the full browser client is installed.
func (s server) signInPage(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/auth/{$}", static("text/html; charset=utf-8", signInHTML))
	mux.HandleFunc("GET /api/v1/auth/auth.js", static("text/javascript", signInJS))
}
