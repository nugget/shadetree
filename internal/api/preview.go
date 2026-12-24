package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/preview"
	"github.com/nugget/shadetree/internal/store"
)

const (
	thumbnailPattern = "GET /api/v1/media/{id}/thumbnail"
	previewPattern   = "GET /api/v1/media/{id}/preview"
	previewTimeout   = 20 * time.Second
)

func (s server) preview(w http.ResponseWriter, r *http.Request, _ store.Actor) {
	var id pgtype.UUID
	if !readID(r, &id) {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	size := preview.Detail
	if r.Pattern == thumbnailPattern {
		size = preview.Thumbnail
	}
	ctx, cancel := context.WithTimeout(r.Context(), previewTimeout)
	defer cancel()
	// Leave room to send a timeout response or the JPEG itself.
	end := transferDeadline(r.Context(), previewTimeout+5*time.Second)
	r = r.WithContext(ctx)
	if err := http.NewResponseController(w).SetWriteDeadline(end); err != nil && !errors.Is(err, http.ErrNotSupported) {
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
	if data := s.previews.Cached(digest, size); data != nil {
		s.writePreview(w, r, data)
		return
	}
	data, err := s.previews.Get(ctx, digest, size, func(ctx context.Context) ([]byte, error) {
		dbctx, stop := context.WithTimeout(ctx, databaseTimeout)
		defer stop()
		return store.Content(dbctx, s.db, id)
	})
	if errors.Is(err, preview.ErrUnavailable) {
		if ctx.Err() != context.Canceled {
			s.log.WarnContext(ctx, "renderer unavailable", "route", r.Pattern, "status", http.StatusServiceUnavailable)
			s.fail(ctx, w, http.StatusServiceUnavailable)
		}
		return
	}
	if err != nil {
		s.recordError(w, r, "preview_content", err)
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
	if img.FirstPage {
		w.Header().Set("X-Shadetree-Preview-Page", "1")
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Content-Length", strconv.Itoa(len(img.JPEG)))
	if _, err := w.Write(img.JPEG); err != nil && ctx.Err() == nil {
		s.log.ErrorContext(ctx, "write preview failed", "status", http.StatusOK)
	}
}

func (s server) visibleDigest(w http.ResponseWriter, r *http.Request, id pgtype.UUID, recheck bool) (string, bool) {
	ctx, cancel := context.WithTimeout(r.Context(), databaseTimeout)
	defer cancel()
	r = r.WithContext(ctx)
	if recheck {
		if _, err := s.access.Recheck(r, store.Viewer); err != nil {
			s.deny(w, r, err)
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
