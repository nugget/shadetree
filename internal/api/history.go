package api

import (
	"net/http"
	"net/url"
	"strconv"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/store"
)

type readingsResponse struct {
	Readings   []store.ReadingEntry `json:"readings"`
	NextOffset *int                 `json:"next_offset,omitempty"`
}

type fillsResponse struct {
	Fills      []store.FillEntry `json:"fills"`
	NextOffset *int              `json:"next_offset,omitempty"`
}

func historyParams(r *http.Request) (pgtype.UUID, int, bool) {
	var id pgtype.UUID
	if !parseID(r.PathValue("id"), &id) {
		return id, 0, false
	}
	offset, ok := pageOffset(r)
	return id, offset, ok
}

func pageOffset(r *http.Request) (int, bool) {
	if r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
		return 0, false
	}
	if r.URL.RawQuery == "" {
		return 0, true
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query) != 1 || len(query["offset"]) != 1 {
		return 0, false
	}
	offset, err := strconv.ParseUint(query.Get("offset"), 10, 31)
	return int(offset), err == nil
}

func (s server) readings(w http.ResponseWriter, r *http.Request, _ store.Actor) {
	id, offset, ok := historyParams(r)
	if !ok {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	list, next, err := store.ReadingHistory(r.Context(), s.db, id, offset)
	if err != nil {
		s.recordError(w, r, "list", err)
		return
	}
	s.write(r.Context(), w, http.StatusOK, readingsResponse{list, next})
}

func (s server) fills(w http.ResponseWriter, r *http.Request, _ store.Actor) {
	id, offset, ok := historyParams(r)
	if !ok {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	list, next, err := store.FillHistory(r.Context(), s.db, id, offset)
	if err != nil {
		s.recordError(w, r, "list", err)
		return
	}
	s.write(r.Context(), w, http.StatusOK, fillsResponse{list, next})
}
