package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/preview"
	"github.com/nugget/shadetree/internal/requestlog"
	"github.com/nugget/shadetree/internal/store"
)

const (
	thumbnailPattern = "GET /api/v1/media/{id}/thumbnail"
	previewPattern   = "GET /api/v1/media/{id}/preview"
	previewTimeout   = 20 * time.Second
)

func previewView(r *http.Request) (preview.View, bool) {
	if r.Pattern == thumbnailPattern {
		return preview.View{Size: preview.Thumbnail, Page: 1}, r.URL.RawQuery == ""
	}
	view := preview.View{Size: preview.Detail, Page: 1}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return view, false
	}
	for key, values := range query {
		if len(values) != 1 {
			return view, false
		}
		switch key {
		case "page":
			page, ok := preview.ParsePage(values[0])
			if !ok {
				return view, false
			}
			view.Page = page
		case "size":
			switch values[0] {
			case strconv.Itoa(preview.Zoom):
				view.Size = preview.Zoom
			case strconv.Itoa(preview.Detail):
			default:
				return view, false
			}
		default:
			return view, false
		}
	}
	return view, true
}

func (s server) preview(w http.ResponseWriter, r *http.Request, _ store.Actor) {
	var id pgtype.UUID
	view, ok := previewView(r)
	if !ok || !parseID(r.PathValue("id"), &id) || r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	ctx, cancel := requestlog.WithTimeout(r.Context(), previewTimeout)
	defer cancel()
	// Leave room to send a timeout response or the JPEG itself.
	end := transferDeadline(r.Context(), previewTimeout+5*time.Second)
	r = r.WithContext(ctx)
	if err := http.NewResponseController(w).SetWriteDeadline(end); err != nil && !errors.Is(err, http.ErrNotSupported) {
		s.requestLogger(ctx).ErrorContext(ctx, "set preview deadline failed", "status", http.StatusInternalServerError)
		s.fail(ctx, w, http.StatusInternalServerError)
		return
	}

	// An ID identifies an original, not a cache entry. Withdrawn copies
	// cannot use a rendition cached for identical bytes under another ID.
	digest, ok := s.visibleDigest(w, r, id, false)
	if !ok {
		return
	}
	if s.previews == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if data := s.previews.Cached(digest, view); data != nil {
		s.writePreview(w, r, data)
		return
	}
	// Get may wait for another render or find the image cached. Start the
	// database timer only when loading and keep it for failure reporting.
	loadCtx := ctx
	var stopLoad context.CancelFunc
	data, err := s.previews.Get(ctx, digest, view, func(ctx context.Context) ([]byte, error) {
		loadCtx, stopLoad = requestlog.WithTimeout(ctx, databaseTimeout)
		return store.Content(loadCtx, s.db, id)
	})
	if stopLoad != nil {
		defer stopLoad()
	}
	if errors.Is(err, preview.ErrUnavailable) {
		if !s.handleCancellation(ctx, w, "render_preview") {
			cause := "renderer_unavailable"
			if ctx.Err() == context.DeadlineExceeded {
				cause = "deadline_exceeded"
			}
			s.requestLogger(ctx).WarnContext(ctx, "renderer unavailable", "operation", "render_preview",
				"cause", cause, "status", http.StatusServiceUnavailable)
			s.fail(ctx, w, http.StatusServiceUnavailable)
		}
		return
	}
	if err != nil {
		s.recordError(w, r.WithContext(loadCtx), "preview_content", err)
		return
	}
	// Rendering or waiting for the worker may outlast a login or withdrawal.
	if _, ok := s.visibleDigest(w, r, id, true); !ok {
		return
	}
	if data == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.writePreview(w, r, data)
}

func (s server) writePreview(w http.ResponseWriter, r *http.Request, img *preview.Image) {
	ctx := r.Context()
	if img.Page != 0 {
		w.Header().Set(preview.PageHeader, strconv.Itoa(img.Page))
	}
	if img.Pages != 0 {
		w.Header().Set(preview.PagesHeader, strconv.Itoa(img.Pages))
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Content-Length", strconv.Itoa(len(img.JPEG)))
	if _, err := w.Write(img.JPEG); err != nil && ctx.Err() == nil {
		s.requestLogger(ctx).ErrorContext(ctx, "write preview failed", "status", http.StatusOK)
	}
}

func (s server) visibleDigest(w http.ResponseWriter, r *http.Request, id pgtype.UUID, recheck bool) (string, bool) {
	ctx, cancel := requestlog.WithTimeout(r.Context(), databaseTimeout)
	defer cancel()
	r = r.WithContext(ctx)
	if recheck {
		if _, err := s.access.Recheck(r, store.Viewer); err != nil {
			s.denyAccess(w, r, "recheck_access", err)
			return "", false
		}
	}
	digest, err := store.MediaDigest(ctx, s.db, id)
	if err != nil {
		s.recordError(w, r, "preview_metadata", err)
		return "", false
	}
	return digest, true
}
