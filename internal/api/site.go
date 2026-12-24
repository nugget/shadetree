package api

import (
	"context"
	"net/http"

	"github.com/nugget/shadetree/internal/site"
	"github.com/nugget/shadetree/internal/store"
)

// The same public surface is available to browsers before sign-in and to
// native clients before they have credentials. No public archive lookup.
func (s server) publicRoutes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/v1/site":                s.identity,
		"GET /api/v1/site/assets/{asset}": s.asset,
	}
}

func (s server) public(next http.HandlerFunc) http.HandlerFunc {
	return apiHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.emptyRequest(w, r) {
			next(w, r)
		}
	}))
}

type publicIdentity struct {
	site.Identity
	LogoURL     string `json:"logo_url"`
	LogomarkURL string `json:"logomark_url"`
	FaviconURL  string `json:"favicon_url"`
	AppIconURL  string `json:"app_icon_url"`
}

func publicSite(v site.Identity) publicIdentity {
	const base = "/api/v1/site/assets/"
	return publicIdentity{v, base + "logo", base + "logomark", base + "favicon", base + "app-icon"}
}

func (s server) identity(w http.ResponseWriter, r *http.Request) {
	v, err := store.SiteIdentity(r.Context(), s.db)
	if err != nil {
		s.databaseError(w, r, "read_site_identity", err)
		return
	}
	s.write(r.Context(), w, http.StatusOK, publicSite(v))
}

func (s server) asset(w http.ResponseWriter, r *http.Request) {
	data, version, err := store.SiteAsset(r.Context(), s.db, site.Asset(r.PathValue("asset")))
	if err != nil {
		s.recordError(w, r, "read_site_image", err)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	servePNG(w, r, data, version)
}

func (s server) settings(w http.ResponseWriter, r *http.Request, _ store.Actor) {
	if !s.emptyRequest(w, r) {
		return
	}
	v, version, err := store.SiteSettings(r.Context(), s.db)
	if err != nil {
		s.databaseError(w, r, "read_site_settings", err)
		return
	}
	w.Header().Set("ETag", `"`+version+`"`)
	s.write(r.Context(), w, http.StatusOK, v)
}

func (s server) editSettings(w http.ResponseWriter, r *http.Request, actor store.Actor) {
	version, ok := s.matchVersion(w, r)
	if !ok {
		return
	}
	// Decode onto the version the client read. Absent keys retain their
	// values and explicit nulls clear them. Recheck under the write lock.
	v, current, err := store.SiteSettings(r.Context(), s.db)
	if err != nil {
		s.databaseError(w, r, "read_site_settings", err)
		return
	}
	if current != version {
		s.fail(r.Context(), w, http.StatusPreconditionFailed)
		return
	}
	edited := &v
	if !s.readJSON(w, r, &edited) {
		return
	}
	if edited == nil {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	if err := store.UpdateSiteSettings(r.Context(), s.db, actor.ID, version, *edited); err != nil {
		s.recordError(w, r, "edit_site_settings", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

const siteUploadPattern = "PUT /api/v1/site/assets/{asset}"

func (s server) editAsset(w http.ResponseWriter, r *http.Request, actor store.Actor) {
	asset := site.Asset(r.PathValue("asset"))
	if asset.Default() == nil {
		s.fail(r.Context(), w, http.StatusNotFound)
		return
	}
	s.editPNG(w, r, actor, store.Admin, "edit_site_image", func(ctx context.Context, version string, data []byte) error {
		return store.UpdateSiteAsset(ctx, s.db, actor.ID, asset, version, data)
	})
}
