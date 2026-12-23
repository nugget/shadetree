package api

import (
	"net/http"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/auth"
	"github.com/nugget/shadetree/internal/store"
)

type userList struct {
	Users []account.User `json:"users"`
}

func (s server) users(w http.ResponseWriter, r *http.Request, _ store.Actor) {
	if !s.emptyRequest(w, r) {
		return
	}
	users, err := store.Users(r.Context(), s.db)
	if err != nil {
		s.recordError(w, r, "list_users", err)
		return
	}
	s.write(r.Context(), w, http.StatusOK, userList{users})
}

func (s server) inviteUser(w http.ResponseWriter, r *http.Request, _ store.Actor) {
	s.issueUserLink(w, r, false)
}

func (s server) recoverUser(w http.ResponseWriter, r *http.Request) {
	s.issueUserLink(w, r, true)
}

func (s server) issueUserLink(w http.ResponseWriter, r *http.Request, recovery bool) {
	if s.web == nil {
		s.fail(r.Context(), w, http.StatusNotFound)
		return
	}
	id, version, ok := s.actionTarget(w, r)
	if !ok {
		return
	}
	link, err := store.IssueUserLink(r.Context(), s.db, s.web.site, auth.Current(r), id, version, recovery)
	if err != nil {
		s.recordError(w, r, "issue_enrollment_link", err)
		return
	}
	s.write(r.Context(), w, http.StatusOK, link)
}

func (s server) cancelUserLink(w http.ResponseWriter, r *http.Request, actor store.Actor) {
	id, version, ok := s.actionTarget(w, r)
	if !ok {
		return
	}
	var link pgtype.UUID
	if !parseID(r.PathValue("link_id"), &link) {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	if err := store.CancelUserLink(r.Context(), s.db, actor.ID, id, version, link); err != nil {
		s.recordError(w, r, "cancel_enrollment_link", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
