package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/auth"
	"github.com/nugget/shadetree/internal/store"
)

func (s server) emptyRequest(w http.ResponseWriter, r *http.Request) bool {
	if r.ContentLength != 0 || len(r.TransferEncoding) != 0 || r.URL.RawQuery != "" {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return false
	}
	return true
}

func (s server) currentSession(w http.ResponseWriter, r *http.Request) {
	if s.emptyRequest(w, r) {
		s.write(r.Context(), w, http.StatusOK, sessionReceipt{auth.Current(r).ID})
	}
}

type sessionList struct {
	Sessions []store.Session `json:"sessions"`
}

func (s server) sessions(w http.ResponseWriter, r *http.Request) {
	if !s.emptyRequest(w, r) {
		return
	}
	list, err := store.Sessions(r.Context(), s.db, auth.Current(r))
	if err != nil {
		s.recordError(w, r, "sessions", err)
		return
	}
	s.write(r.Context(), w, http.StatusOK, sessionList{list})
}

func (s server) signOut(w http.ResponseWriter, r *http.Request) {
	if !s.emptyRequest(w, r) {
		return
	}
	l := auth.Current(r)
	var id pgtype.UUID
	switch {
	case r.Method == http.MethodPost:
		id = l.ID
	case r.Pattern == "DELETE /api/v1/me/sessions/others": // Leave the target null.
	case !parseID(r.PathValue("id"), &id):
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	if err := store.SignOut(r.Context(), s.db, l, id); err != nil {
		s.recordError(w, r, "sign_out", err)
		return
	}
	if id == l.ID {
		setBrowserCookie(w, auth.SessionCookie, "", time.Time{})
	}
	w.WriteHeader(http.StatusNoContent)
}

type passkeyList struct {
	Passkeys []store.Passkey `json:"passkeys"`
}

func (s server) passkeys(w http.ResponseWriter, r *http.Request) {
	if !s.emptyRequest(w, r) {
		return
	}
	list, err := store.Passkeys(r.Context(), s.db, auth.Current(r))
	if err != nil {
		s.recordError(w, r, "passkeys", err)
		return
	}
	s.write(r.Context(), w, http.StatusOK, passkeyList{list})
}

type keyLabel struct {
	Name string `json:"name"`
}

func (s server) renamePasskey(w http.ResponseWriter, r *http.Request) {
	var id pgtype.UUID
	var body keyLabel
	if !s.readJSON(w, r, &body) {
		return
	}
	if !parseID(r.PathValue("id"), &id) || !store.ValidName(body.Name) {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	if err := store.RenamePasskey(r.Context(), s.db, auth.Current(r), id, body.Name); err != nil {
		s.recordError(w, r, "rename_passkey", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s server) revokePasskey(w http.ResponseWriter, r *http.Request) {
	var id pgtype.UUID
	if !readID(r, &id) {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	l := auth.Current(r)
	err := store.RevokePasskey(r.Context(), s.db, l, id)
	if errors.Is(err, store.ErrLastPasskey) {
		s.fail(r.Context(), w, http.StatusConflict)
		return
	}
	if err != nil {
		s.recordError(w, r, "revoke_passkey", err)
		return
	}
	if id == l.PasskeyID {
		setBrowserCookie(w, auth.SessionCookie, "", time.Time{})
	}
	w.WriteHeader(http.StatusNoContent)
}
