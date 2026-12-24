package api

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/store"
)

var activityKinds = []string{"work", "event", "measurement", "squawk", "logbook", "odometer", "fuel", "expense", "registration", "wheels"}

func (s server) overview(w http.ResponseWriter, r *http.Request, _ store.Actor) {
	var id pgtype.UUID
	if !readID(r, &id) {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	view, err := store.VehicleOverview(r.Context(), s.db, id)
	if err != nil {
		s.recordError(w, r, "vehicle_overview", err)
		return
	}
	s.write(r.Context(), w, http.StatusOK, view)
}

func activityFilter(raw string) (store.ActivityFilter, bool) {
	var filter store.ActivityFilter
	params, err := url.ParseQuery(raw)
	if err != nil {
		return filter, false
	}
	for key, values := range params {
		if len(values) != 1 || values[0] == "" {
			return filter, false
		}
		value := values[0]
		switch key {
		case "year":
			year, err := strconv.ParseUint(value, 10, 16)
			if value != "undated" && (err != nil || year == 0 || len(value) != 4) {
				return filter, false
			}
			filter.Year = value
		case "kind":
			if !slices.Contains(activityKinds, value) {
				return filter, false
			}
			filter.Kind = value
		case "sort":
			if value != "newest" && value != "oldest" && value != "added" {
				return filter, false
			}
			filter.Sort = value
		case "offset":
			offset, err := strconv.ParseUint(value, 10, 31)
			if err != nil {
				return filter, false
			}
			filter.Offset = int(offset)
		default:
			return filter, false
		}
	}
	return filter, true
}

func (s server) activity(w http.ResponseWriter, r *http.Request, _ store.Actor) {
	var id pgtype.UUID
	filter, ok := activityFilter(r.URL.RawQuery)
	if !ok || !parseID(r.PathValue("id"), &id) || r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
		s.fail(r.Context(), w, http.StatusBadRequest)
		return
	}
	page, err := store.VehicleActivity(r.Context(), s.db, id, filter)
	if err != nil {
		s.recordError(w, r, "vehicle_activity", err)
		return
	}
	s.write(r.Context(), w, http.StatusOK, page)
}
