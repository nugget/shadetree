package api

import (
	"net/http"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/store"
)

type accountResponse struct {
	ID         pgtype.UUID `json:"id"`
	Role       string      `json:"role"`
	PictureURL string      `json:"picture_url,omitempty"`
}

func (s server) me(w http.ResponseWriter, r *http.Request, actor store.Actor) {
	if !s.emptyRequest(w, r) {
		return
	}
	path, err := store.MyPictureURL(r.Context(), s.db, actor.ID)
	if err != nil {
		s.recordError(w, r, "read_my_picture_url", err)
		return
	}
	s.write(r.Context(), w, http.StatusOK, accountResponse{ID: actor.ID, Role: string(actor.Role), PictureURL: path})
}

func (s server) preferences(w http.ResponseWriter, r *http.Request, actor store.Actor) {
	if r.URL.RawQuery != "" || r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	prefs, version, err := store.Preferences(r.Context(), s.db, actor.ID)
	if err != nil {
		s.recordError(w, r, "read", err)
		return
	}
	w.Header().Set("ETag", `"`+version+`"`)
	s.write(r.Context(), w, http.StatusOK, prefs)
}

func (s server) updatePreferences(w http.ResponseWriter, r *http.Request, actor store.Actor) {
	version, ok := s.matchVersion(w, r)
	if !ok {
		return
	}
	var patch *account.Patch
	if !s.readJSON(w, r, &patch) {
		return
	}
	if patch == nil {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	if err := store.UpdatePreferences(r.Context(), s.db, actor.ID, version, *patch); err != nil {
		s.recordError(w, r, "edit", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
