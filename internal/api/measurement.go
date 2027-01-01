package api

import (
	"net/http"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/store"
)

type metricsResponse struct {
	Metrics []store.MetricEntry `json:"metrics"`
}

type measurementsResponse struct {
	Sets       []store.MeasurementEntry `json:"measurement_sets"`
	NextOffset *int                     `json:"next_offset,omitempty"`
}

type defResponse struct {
	Reports    []store.DEFReport `json:"def_reports"`
	NextOffset *int              `json:"next_offset,omitempty"`
}

func defPage(rows []store.DEFReport, next *int) defResponse {
	return defResponse{rows, next}
}

func metricList(rows []store.MetricEntry) metricsResponse { return metricsResponse{rows} }

func measurementPage(rows []store.MeasurementEntry, next *int) measurementsResponse {
	return measurementsResponse{rows, next}
}

// The set is the versioned resource even when removing one reading.
func (s server) withdrawMeasurement(w http.ResponseWriter, r *http.Request, actor store.Actor) {
	var setID, readingID pgtype.UUID
	if !readID(r, &setID) || !parseID(r.PathValue("reading_id"), &readingID) {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	version, ok := s.matchVersion(w, r)
	if !ok {
		return
	}
	if err := store.WithdrawMeasurement(r.Context(), s.db, actor.ID, setID, readingID, version); err != nil {
		s.recordError(w, r, "withdraw", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
