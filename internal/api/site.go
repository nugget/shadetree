package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"time"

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
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("ETag", `"`+version+`"`)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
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
	version, ok := s.matchVersion(w, r)
	if !ok {
		return
	}
	var data []byte
	if r.Method == http.MethodPut {
		data, ok = s.readPNG(w, r)
		if !ok {
			return
		}
		// Small PNGs use the ordinary socket deadline. Give the access
		// recheck and write their own budget after the upload completes.
		ctx, cancel := context.WithTimeout(r.Context(), databaseTimeout)
		defer cancel()
		r = r.WithContext(ctx)
		current, err := s.access.Recheck(r, store.Admin)
		if err != nil {
			s.deny(w, r, err)
			return
		}
		actor = current
	} else if !s.emptyRequest(w, r) {
		return
	}
	if err := store.UpdateSiteAsset(r.Context(), s.db, actor.ID, asset, version, data); err != nil {
		s.recordError(w, r, "edit_site_image", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s server) readPNG(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	if r.URL.RawQuery != "" {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return nil, false
	}
	typ, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || typ != "image/png" || len(r.Header.Values("Content-Type")) != 1 || len(r.Header.Values("Content-Encoding")) != 0 {
		s.fail(r.Context(), w, http.StatusUnsupportedMediaType)
		return nil, false
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, site.MaxImageBytes))
	var large *http.MaxBytesError
	if errors.As(err, &large) {
		s.fail(r.Context(), w, http.StatusRequestEntityTooLarge)
		return nil, false
	}
	if err != nil || len(data) == 0 {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return nil, false
	}
	return data, true
}
