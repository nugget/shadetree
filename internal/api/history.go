package api

import (
	"net/http"
	"net/url"
	"strconv"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/vehicle"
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

type registrationsResponse struct {
	Registrations []store.RegistrationEntry `json:"registrations"`
	NextOffset    *int                      `json:"next_offset,omitempty"`
}

type registrationRenewalsResponse struct {
	Renewals []vehicle.RegistrationRenewal `json:"renewals"`
}

func (s server) registrations(w http.ResponseWriter, r *http.Request, _ store.Actor) {
	id, offset, ok := historyParams(r)
	if !ok {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	list, next, err := store.RegistrationHistory(r.Context(), s.db, id, offset)
	if err != nil {
		s.recordError(w, r, "list", err)
		return
	}
	s.write(r.Context(), w, http.StatusOK, registrationsResponse{list, next})
}

func (s server) registrationRenewals(w http.ResponseWriter, r *http.Request, _ store.Actor) {
	if r.ContentLength != 0 || len(r.TransferEncoding) != 0 || r.URL.RawQuery != "" {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	list, err := store.RegistrationRenewals(r.Context(), s.db)
	if err != nil {
		s.databaseError(w, r, "list", err)
		return
	}
	s.write(r.Context(), w, http.StatusOK, registrationRenewalsResponse{list})
}

type eventsResponse struct {
	Events     []store.EventEntry `json:"events"`
	NextOffset *int               `json:"next_offset,omitempty"`
}

func (s server) events(w http.ResponseWriter, r *http.Request, _ store.Actor) {
	offset, ok := pageOffset(r)
	if !ok {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	list, next, err := store.ListEvents(r.Context(), s.db, offset)
	if err != nil {
		s.recordError(w, r, "list", err)
		return
	}
	s.write(r.Context(), w, http.StatusOK, eventPage(list, next))
}

type expensesResponse struct {
	Expenses   []store.ExpenseEntry `json:"expenses"`
	NextOffset *int                 `json:"next_offset,omitempty"`
}

func expensePage(rows []store.ExpenseEntry, next *int) expensesResponse {
	return expensesResponse{rows, next}
}

type logbookResponse struct {
	Entries    []store.LogbookItem `json:"logbook_entries"`
	NextOffset *int                `json:"next_offset,omitempty"`
}

func eventPage(rows []store.EventEntry, next *int) eventsResponse { return eventsResponse{rows, next} }
func logbookPage(rows []store.LogbookItem, next *int) logbookResponse {
	return logbookResponse{rows, next}
}
func fillPage(rows []store.FillEntry, next *int) fillsResponse { return fillsResponse{rows, next} }
