package api

import (
	"context"
	"net/http"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/work"
)

type directoryResponse struct {
	Entries []store.DirectoryEntry `json:"entries"`
}

type queueResponse struct {
	Squawks []store.SquawkEntry `json:"squawks"`
}

type squawksResponse struct {
	Squawks    []store.SquawkEntry `json:"squawks"`
	NextOffset *int                `json:"next_offset,omitempty"`
}

type visitsResponse struct {
	WorkRecords []store.WorkEntry `json:"work_records"`
	NextOffset  *int              `json:"next_offset,omitempty"`
}

type workCostsResponse struct {
	Costs      []work.Cost `json:"work_costs"`
	NextOffset *int        `json:"next_offset,omitempty"`
}

func workCostPage(rows []work.Cost, next *int) workCostsResponse {
	return workCostsResponse{rows, next}
}

type creditsResponse struct {
	Credits    []store.ServiceCredit `json:"credits"`
	NextOffset *int                  `json:"next_offset,omitempty"`
}

func listRecords[T, R any](s server, list func(context.Context, *pgxpool.Pool) ([]T, error), wrap func([]T) R) archiveHandler {
	return func(w http.ResponseWriter, r *http.Request, _ store.Actor) {
		if r.URL.RawQuery != "" || r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
			s.fail(r.Context(), w, http.StatusBadRequest)
			return
		}
		rows, err := list(r.Context(), s.db)
		if err != nil {
			s.recordError(w, r, "list", err)
			return
		}
		s.write(r.Context(), w, http.StatusOK, wrap(rows))
	}
}

func listHistory[T, R any](s server, list func(context.Context, *pgxpool.Pool, pgtype.UUID, int) ([]T, *int, error), wrap func([]T, *int) R) archiveHandler {
	return func(w http.ResponseWriter, r *http.Request, _ store.Actor) {
		id, offset, ok := historyParams(r)
		if !ok {
			s.fail(r.Context(), w, http.StatusBadRequest)
			return
		}
		rows, next, err := list(r.Context(), s.db, id, offset)
		if err != nil {
			s.recordError(w, r, "list", err)
			return
		}
		s.write(r.Context(), w, http.StatusOK, wrap(rows, next))
	}
}

func directory(rows []store.DirectoryEntry) directoryResponse { return directoryResponse{rows} }
func queue(rows []store.SquawkEntry) queueResponse            { return queueResponse{rows} }
func squawkPage(rows []store.SquawkEntry, next *int) squawksResponse {
	return squawksResponse{rows, next}
}
func visitPage(rows []store.WorkEntry, next *int) visitsResponse { return visitsResponse{rows, next} }
func creditPage(rows []store.ServiceCredit, next *int) creditsResponse {
	return creditsResponse{rows, next}
}

type schedulesResponse struct {
	Schedules  []store.ScheduleEntry `json:"schedules"`
	NextOffset *int                  `json:"next_offset,omitempty"`
}

type remindersResponse struct {
	Reminders []store.ServiceReminder `json:"reminders"`
}

func schedulePage(rows []store.ScheduleEntry, next *int) schedulesResponse {
	return schedulesResponse{rows, next}
}
func reminders(rows []store.ServiceReminder) remindersResponse { return remindersResponse{rows} }
