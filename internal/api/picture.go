package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/requestlog"
	"github.com/nugget/shadetree/internal/site"
	"github.com/nugget/shadetree/internal/store"
)

const pictureUploadPattern = "PUT /api/v1/users/{id}/picture"

func (s server) picture(w http.ResponseWriter, r *http.Request, _ store.Actor) {
	var id pgtype.UUID
	if !readID(r, &id) {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	data, version, err := store.ProfilePicture(r.Context(), s.db, id)
	if err != nil {
		s.recordError(w, r, "read_profile_picture", err)
		return
	}
	if data == nil {
		w.Header().Del("Content-Type")
		w.Header().Set("ETag", `"`+version+`"`)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	servePNG(w, r, data, version)
}

func (s server) editPicture(w http.ResponseWriter, r *http.Request, actor store.Actor) {
	var id pgtype.UUID
	if !parseID(r.PathValue("id"), &id) {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	// Check ownership before reading the body or testing a precondition.
	// The upload must pass the same role check again after transfer.
	minimum := store.Viewer
	if id != actor.ID {
		minimum = store.Admin
		if !actor.Role.Allows(minimum) {
			s.fail(r.Context(), w, http.StatusForbidden)
			return
		}
	}
	s.editPNG(w, r, actor, minimum, "edit_profile_picture", func(ctx context.Context, version string, data []byte) error {
		return store.UpdateProfilePicture(ctx, s.db, actor.ID, id, version, data)
	})
}

// Keep the caller's cache policy. Only public artwork permits storage.
func servePNG(w http.ResponseWriter, r *http.Request, data []byte, version string) {
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("ETag", `"`+version+`"`)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}

func (s server) editPNG(w http.ResponseWriter, r *http.Request, actor store.Actor, minimum store.Role,
	operation string, save func(context.Context, string, []byte) error,
) {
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
		ctx, cancel := requestlog.WithTimeout(r.Context(), databaseTimeout)
		defer cancel()
		r = r.WithContext(ctx)
		current, err := s.access.Recheck(r, minimum)
		if err != nil {
			s.denyAccess(w, r, "recheck_access", err)
			return
		}
		if current.ID != actor.ID {
			s.unauthorized(w, r)
			return
		}
	} else if !s.emptyRequest(w, r) {
		return
	}
	if err := save(r.Context(), version, data); err != nil {
		s.recordError(w, r, operation, err)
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
	data, err := io.ReadAll(limitedBody(w, r.Body, site.MaxImageBytes))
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
