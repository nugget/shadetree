package api

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/work"
)

func (s server) addWorkReading(w http.ResponseWriter, r *http.Request, actor store.Actor) {
	var id pgtype.UUID
	if !parseID(r.PathValue("id"), &id) {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	version, ok := s.matchVersion(w, r)
	if !ok {
		return
	}
	key, ok := s.requestKey(w, r)
	var reading work.Checkpoint
	if !ok || !s.readJSON(w, r, &reading) {
		return
	}
	created, err := store.CreateWorkReading(r.Context(), s.db, actor.ID, key, id, version, reading)
	if err != nil {
		s.recordError(w, r, "add_work_reading", err)
		return
	}
	w.Header().Set("Location", "/api/v1/odometer-readings/"+created.String())
	s.write(r.Context(), w, http.StatusCreated, recordReceipt{created})
}

type directoryResponse struct {
	Entries []store.DirectoryEntry `json:"entries"`
}

type servicesResponse struct {
	Entries []store.ServiceEntry `json:"entries"`
}

func serviceList(rows []store.ServiceEntry) servicesResponse { return servicesResponse{rows} }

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

type journalResponse struct {
	Entries    []store.JournalEntry `json:"entries"`
	NextOffset *int                 `json:"next_offset,omitempty"`
}

func journalPage(rows []store.JournalEntry, next *int) journalResponse {
	return journalResponse{rows, next}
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

func (s server) serviceCredits(w http.ResponseWriter, r *http.Request, _ store.Actor) {
	var id, custom pgtype.UUID
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || r.ContentLength != 0 || len(r.TransferEncoding) != 0 || !parseID(r.PathValue("id"), &id) {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	lamp := query.Get("lamp")
	if query.Has("lamp") {
		if len(query["lamp"]) != 1 || (lamp != "service" && !slices.Contains(work.ServiceIndicators(), lamp) && !parseID(lamp, &custom)) {
			s.fail(r.Context(), w, http.StatusBadRequest)
			return
		}
		if custom.Valid {
			lamp = custom.String()
		}
		query.Del("lamp")
	}
	offset, ok := historyOffset(query)
	if !ok {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	rows, next, err := store.ServiceCredits(r.Context(), s.db, id, offset, lamp)
	if err != nil {
		s.recordError(w, r, "service_credits", err)
		return
	}
	s.write(r.Context(), w, http.StatusOK, creditsResponse{rows, next})
}

type schedulesResponse struct {
	Schedules  []store.ScheduleEntry `json:"schedules"`
	NextOffset *int                  `json:"next_offset,omitempty"`
}

func schedulePage(rows []store.ScheduleEntry, next *int) schedulesResponse {
	return schedulesResponse{rows, next}
}

func (s server) serviceReminders(w http.ResponseWriter, r *http.Request, _ store.Actor) {
	var id pgtype.UUID
	var ahead work.Horizon
	if r.ContentLength != 0 || len(r.TransferEncoding) != 0 || !reminderParams(r.URL.RawQuery, &id, &ahead) {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	page, err := store.ProjectReminders(r.Context(), s.db, id, ahead)
	if err != nil {
		s.recordError(w, r, "service_reminders", err)
		return
	}
	s.write(r.Context(), w, http.StatusOK, page)
}

func reminderParams(raw string, id *pgtype.UUID, ahead *work.Horizon) bool {
	params, err := url.ParseQuery(raw)
	if err != nil {
		return false
	}
	for key, values := range params {
		if len(values) != 1 || values[0] == "" {
			return false
		}
		value := values[0]
		switch key {
		case "vehicle_id":
			if !parseID(value, id) {
				return false
			}
		case "months", "distance":
			n, err := strconv.ParseUint(value, 10, 31)
			if err != nil {
				return false
			}
			if key == "months" {
				if n > 1200 {
					return false
				}
				ahead.Months = int(n)
			} else {
				ahead.Distance = int(n)
			}
		case "unit":
			if value != "mi" && value != "km" {
				return false
			}
			ahead.Unit = value
		default:
			return false
		}
	}
	return params.Has("distance") == params.Has("unit")
}
