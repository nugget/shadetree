package api

import (
	"net/http"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/wheel"
)

type wheelSetsResponse struct {
	Sets []store.SetEntry `json:"wheel_sets"`
}

type wheelsResponse struct {
	Wheels []store.WheelEntry `json:"wheels"`
}

type tiresResponse struct {
	Tires []store.TireEntry `json:"tires"`
}

type mountingsResponse struct {
	Mountings []store.MountingEntry `json:"tire_mountings"`
}

type mountingHistoryResponse struct {
	Mountings  []store.MountingEntry `json:"tire_mountings"`
	NextOffset *int                  `json:"next_offset,omitempty"`
}

func mountingPage(rows []store.MountingEntry, next *int) mountingHistoryResponse {
	return mountingHistoryResponse{rows, next}
}

type tireMileageResponse struct {
	Mileage []wheel.Mileage `json:"tire_mileage"`
}

type wheelChangesResponse struct {
	Changes    []store.ChangeEntry `json:"wheel_changes"`
	NextOffset *int                `json:"next_offset,omitempty"`
}

type installationsResponse struct {
	Installations []store.InstallationEntry `json:"wheel_installations"`
	NextOffset    *int                      `json:"next_offset,omitempty"`
}

func wheelSetList(rows []store.SetEntry) wheelSetsResponse      { return wheelSetsResponse{rows} }
func wheelList(rows []store.WheelEntry) wheelsResponse          { return wheelsResponse{rows} }
func tireList(rows []store.TireEntry) tiresResponse             { return tiresResponse{rows} }
func mountingList(rows []store.MountingEntry) mountingsResponse { return mountingsResponse{rows} }
func mileageList(rows []wheel.Mileage) tireMileageResponse      { return tireMileageResponse{rows} }

func wheelChangePage(rows []store.ChangeEntry, next *int) wheelChangesResponse {
	return wheelChangesResponse{rows, next}
}

func installationPage(rows []store.InstallationEntry, next *int) installationsResponse {
	return installationsResponse{rows, next}
}

func (s server) changeEquipment(w http.ResponseWriter, r *http.Request, actor store.Actor) {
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
	var op wheel.Operation
	if !ok || !s.readJSON(w, r, &op) {
		return
	}
	if err := store.ChangeEquipment(r.Context(), s.db, actor.ID, key, id, version, op); err != nil {
		s.recordError(w, r, "change_equipment", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
