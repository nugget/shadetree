package workrecords_test

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/api/httpjson"
	"github.com/nugget/shadetree/internal/api/workrecords"
	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/store"
)

func ptr[T any](v T) *T { return &v }

// stubStore answers with its records, or fails every call with err. A
// method that finds no record with the requested ID returns
// store.ErrNotFound, and a create returns the first record.
type stubStore struct {
	records []store.WorkRecord
	err     error
	calls   *[]storeCall
}

// storeCall is one method call that stubStore saw.
type storeCall struct {
	Method string
	Actor  int64
	// ID is the record's ID, or the vehicle's for WorkRecords.
	ID    int64
	Input store.WorkRecordInput
}

func (s stubStore) WorkRecords(_ context.Context, vehicleID int64) ([]store.WorkRecord, error) {
	s.note(storeCall{Method: "WorkRecords", ID: vehicleID})
	return s.records, s.err
}

func (s stubStore) WorkRecord(_ context.Context, id int64) (store.WorkRecord, error) {
	s.note(storeCall{Method: "WorkRecord", ID: id})
	return s.find(id)
}

func (s stubStore) CreateWorkRecord(_ context.Context, actor int64, in store.WorkRecordInput) (store.WorkRecord, error) {
	s.note(storeCall{Method: "CreateWorkRecord", Actor: actor, Input: in})
	if s.err != nil || len(s.records) == 0 {
		return store.WorkRecord{}, cmp.Or(s.err, errors.New("stubStore has no record to return"))
	}
	return s.records[0], nil
}

func (s stubStore) ReplaceWorkRecord(_ context.Context, actor, id int64, in store.WorkRecordInput) (store.WorkRecord, error) {
	s.note(storeCall{Method: "ReplaceWorkRecord", Actor: actor, ID: id, Input: in})
	return s.find(id)
}

func (s stubStore) DeleteWorkRecord(_ context.Context, actor, id int64) error {
	s.note(storeCall{Method: "DeleteWorkRecord", Actor: actor, ID: id})
	_, err := s.find(id)
	return err
}

func (s stubStore) find(id int64) (store.WorkRecord, error) {
	if s.err != nil {
		return store.WorkRecord{}, s.err
	}
	for _, r := range s.records {
		if r.ID == id {
			return r, nil
		}
	}
	return store.WorkRecord{}, store.ErrNotFound
}

func (s stubStore) note(c storeCall) {
	if s.calls != nil {
		*s.calls = append(*s.calls, c)
	}
}

// serve sends one request to the work record routes as user 7, as the
// server would after authenticating it, and returns the response and the
// routes' log.
func serve(t *testing.T, s workrecords.Store, method, path, body string, headers ...string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	var log bytes.Buffer
	mux := http.NewServeMux()
	for pattern, route := range workrecords.Routes(s, httpjson.NewResponder(slog.New(slog.NewJSONHandler(&log, nil)))) {
		mux.HandleFunc(pattern, route)
	}
	ctx := account.NewContext(t.Context(), account.Principal{UserID: 7})
	r := httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(body))
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Add(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w, log.String()
}

// exampleRecord is the synthetic record the stub store holds.
var exampleRecord = store.WorkRecord{ID: 12, VehicleID: 1, Status: "done", Kind: "repair", OccurredOn: "2024-02-13",
	Odometer: ptr(int64(22549)), Description: "Battery replacement", Vendor: "Example Motors", InvoiceNumber: "14527",
	CostCents: ptr(int64(92325)), Details: json.RawMessage(`{"jobs": []}`),
	Lines: []store.WorkRecordLine{
		{Kind: "part", Description: "Battery", Quantity: "1.5", CostCents: ptr(int64(31500)), Job: "B"},
		{Kind: "labor", Description: "Install"},
	},
	CreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("UTC-6", -6*60*60)),
	UpdatedAt: time.Date(2026, 1, 3, 3, 4, 5, 0, time.UTC)}

// exampleJSON is exampleRecord as the routes write it, with times in UTC.
const exampleJSON = `{"id":12,"vehicle_id":1,"status":"done","kind":"repair","occurred_on":"2024-02-13",` +
	`"odometer":22549,"description":"Battery replacement","vendor":"Example Motors","invoice_number":"14527",` +
	`"cost_cents":92325,"notes":"","details":{"jobs":[]},"lines":[` +
	`{"kind":"part","description":"Battery","part_number":"","quantity":1.5,"unit":"","cost_cents":31500,"job":"B"},` +
	`{"kind":"labor","description":"Install","part_number":"","quantity":null,"unit":"","cost_cents":null,"job":""}],` +
	`"import_source":null,"created_at":"2026-01-02T09:04:05Z","updated_at":"2026-01-03T03:04:05Z"}`

func TestWorkRecordRoutes(t *testing.T) {
	t.Parallel()
	withJSON := []string{"Content-Type", "application/json"}
	records := []store.WorkRecord{exampleRecord}
	tests := []struct {
		name       string
		err        error
		records    []store.WorkRecord
		method     string
		path       string
		body       string
		headers    []string
		wantStatus int
		wantBody   string
		wantCalls  []storeCall
	}{
		{name: "list", records: records, method: http.MethodGet, path: "/api/v1/work-records",
			wantStatus: http.StatusOK, wantBody: `{"work_records":[` + exampleJSON + `]}`,
			wantCalls: []storeCall{{Method: "WorkRecords"}}},
		{name: "list one vehicle", method: http.MethodGet, path: "/api/v1/work-records?vehicle_id=3",
			wantStatus: http.StatusOK, wantBody: `{"work_records":[]}`, wantCalls: []storeCall{{Method: "WorkRecords", ID: 3}}},
		{name: "list with a bad vehicle", method: http.MethodGet, path: "/api/v1/work-records?vehicle_id=03",
			wantStatus: http.StatusBadRequest,
			wantBody:   `{"error":"invalid_request","detail":"vehicle_id: must be a positive integer"}`},
		{name: "list unavailable", err: fmt.Errorf("list work records: %w", context.DeadlineExceeded), method: http.MethodGet,
			path: "/api/v1/work-records", wantStatus: http.StatusServiceUnavailable, wantBody: `{"error":"unavailable"}`},
		{name: "get", records: records, method: http.MethodGet, path: "/api/v1/work-records/12",
			wantStatus: http.StatusOK, wantBody: exampleJSON, wantCalls: []storeCall{{Method: "WorkRecord", ID: 12}}},
		{name: "get unknown", records: records, method: http.MethodGet, path: "/api/v1/work-records/13",
			wantStatus: http.StatusNotFound, wantBody: `{"error":"not_found"}`},
		{name: "get a malformed ID", records: records, method: http.MethodGet, path: "/api/v1/work-records/twelve",
			wantStatus: http.StatusNotFound, wantBody: `{"error":"not_found"}`},
		{name: "get ID 0", records: records, method: http.MethodGet, path: "/api/v1/work-records/0",
			wantStatus: http.StatusNotFound},
		{name: "create", records: records, method: http.MethodPost, path: "/api/v1/work-records", headers: withJSON,
			body: `{"vehicle_id": 1, "status": "done", "kind": "repair", "occurred_on": "2024-02-13", "odometer": 22549,
				"description": "Battery replacement", "vendor": "Example Motors", "invoice_number": "14527",
				"cost_cents": 92325, "notes": "n", "details": {"jobs": []},
				"lines": [{"kind": "part", "quantity": 1.50, "cost_cents": 31500, "job": "B"},
					{"kind": "labor", "quantity": "2"}, {"kind": "fee", "quantity": null}]}`,
			wantStatus: http.StatusCreated, wantBody: exampleJSON,
			wantCalls: []storeCall{{Method: "CreateWorkRecord", Actor: 7, Input: store.WorkRecordInput{VehicleID: 1,
				Status: "done", Kind: "repair", OccurredOn: "2024-02-13", Odometer: ptr(int64(22549)),
				Description: "Battery replacement", Vendor: "Example Motors", InvoiceNumber: "14527",
				CostCents: ptr(int64(92325)), Notes: "n", Details: json.RawMessage(`{"jobs": []}`),
				Lines: []store.WorkRecordLine{{Kind: "part", Quantity: "1.50", CostCents: ptr(int64(31500)), Job: "B"},
					{Kind: "labor", Quantity: "2"}, {Kind: "fee"}}}}}},
		{name: "create with nulls", records: records, method: http.MethodPost, path: "/api/v1/work-records",
			headers:    []string{"Content-Type", "application/json; charset=utf-8"},
			body:       `{"vehicle_id": 1, "status": "planned", "occurred_on": null, "details": null}`,
			wantStatus: http.StatusCreated,
			wantCalls: []storeCall{{Method: "CreateWorkRecord", Actor: 7, Input: store.WorkRecordInput{VehicleID: 1,
				Status: "planned", Lines: []store.WorkRecordLine{}}}}},
		{name: "create refused by the store", err: &check.Error{Field: "occurred_on", Problem: "is required when status is done"},
			method: http.MethodPost, path: "/api/v1/work-records", headers: withJSON, body: `{"vehicle_id": 1}`,
			wantStatus: http.StatusBadRequest,
			wantBody:   `{"error":"invalid_request","detail":"occurred_on: is required when status is done"}`},
		{name: "fractional odometer", method: http.MethodPost, path: "/api/v1/work-records", headers: withJSON,
			body: `{"odometer": 1.5}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"odometer: must be an integer"}`},
		{name: "line kind of the wrong type", method: http.MethodPost, path: "/api/v1/work-records", headers: withJSON,
			body: `{"lines": [{}, {"kind": 3}]}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"lines[1].kind: must be a string"}`},
		{name: "quantity of the wrong type", method: http.MethodPost, path: "/api/v1/work-records", headers: withJSON,
			body: `{"lines": [{"quantity": true}]}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"lines[0].quantity: must be a number or a string"}`},
		{name: "replace", records: records, method: http.MethodPut, path: "/api/v1/work-records/12", headers: withJSON,
			body: `{"vehicle_id": 2, "occurred_on": "2024-02-12"}`, wantStatus: http.StatusOK, wantBody: exampleJSON,
			wantCalls: []storeCall{{Method: "ReplaceWorkRecord", Actor: 7, ID: 12, Input: store.WorkRecordInput{VehicleID: 2,
				OccurredOn: "2024-02-12", Lines: []store.WorkRecordLine{}}}}},
		{name: "replace unknown", records: records, method: http.MethodPut, path: "/api/v1/work-records/13",
			headers: withJSON, body: `{"vehicle_id": 1}`, wantStatus: http.StatusNotFound, wantBody: `{"error":"not_found"}`},
		{name: "replace imported", err: store.ErrReadOnly, method: http.MethodPut, path: "/api/v1/work-records/12",
			headers: withJSON, body: `{"vehicle_id": 1}`, wantStatus: http.StatusConflict,
			wantBody: `{"error":"read_only","detail":"imported records change only through their importer"}`},
		{name: "replace with a bad body", records: records, method: http.MethodPut, path: "/api/v1/work-records/12",
			headers: withJSON, body: `{"vehicle_id": "one"}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"vehicle_id: must be an integer"}`},
		{name: "delete", records: records, method: http.MethodDelete, path: "/api/v1/work-records/12",
			wantStatus: http.StatusNoContent, wantCalls: []storeCall{{Method: "DeleteWorkRecord", Actor: 7, ID: 12}}},
		{name: "delete unknown", records: records, method: http.MethodDelete, path: "/api/v1/work-records/13",
			wantStatus: http.StatusNotFound, wantBody: `{"error":"not_found"}`},
		{name: "delete imported", err: store.ErrReadOnly, method: http.MethodDelete, path: "/api/v1/work-records/12",
			wantStatus: http.StatusConflict},
		{name: "delete faults", err: fmt.Errorf("delete work record 12: %w", errAny), method: http.MethodDelete,
			path: "/api/v1/work-records/12", wantStatus: http.StatusInternalServerError,
			wantBody: `{"error":"internal_error"}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var calls []storeCall
			s := stubStore{records: test.records, err: test.err, calls: &calls}
			w, log := serve(t, s, test.method, test.path, test.body, test.headers...)
			if w.Code != test.wantStatus {
				t.Fatalf("%s %s = %d, want %d; body %s", test.method, test.path, w.Code, test.wantStatus, w.Body.String())
			}
			if got := strings.TrimSpace(w.Body.String()); test.wantBody != "" && got != test.wantBody {
				t.Errorf("body = %s\nwant %s", got, test.wantBody)
			}
			if test.wantStatus == http.StatusNoContent && w.Body.Len() != 0 {
				t.Errorf("204 response has a body: %q", w.Body.String())
			}
			if test.wantStatus == http.StatusCreated && w.Header().Get("Location") != "/api/v1/work-records/12" {
				t.Errorf("Location = %q, want /api/v1/work-records/12", w.Header().Get("Location"))
			}
			if test.wantCalls != nil && !reflect.DeepEqual(calls, test.wantCalls) {
				t.Errorf("store calls = %+v\nwant %+v", calls, test.wantCalls)
			}
			// Bodies never reach the log.
			if test.body != "" && strings.Contains(log, "Example Motors") {
				t.Errorf("log holds the request body:\n%s", log)
			}
		})
	}
}

// errAny is a store failure that is not an outage.
var errAny = errors.New("unexpected failure")
