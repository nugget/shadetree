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
	"github.com/nugget/shadetree/internal/civil"
	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/workrecord"
)

func ptr[T any](v T) *T { return &v }

// stubStore answers with its records, or fails every call with err. A
// method that finds no record with the requested ID returns
// store.ErrNotFound, and a create returns the first record.
type stubStore struct {
	records []workrecord.WorkRecord
	err     error
	calls   *[]storeCall
}

// storeCall is one method call that stubStore saw.
type storeCall struct {
	Method string
	Actor  int64
	// ID is the record's ID, or the vehicle's for WorkRecords.
	ID    int64
	Input workrecord.Fields
}

func (s stubStore) WorkRecords(_ context.Context, vehicleID int64) ([]workrecord.WorkRecord, error) {
	s.note(storeCall{Method: "WorkRecords", ID: vehicleID})
	return s.records, s.err
}

func (s stubStore) WorkRecord(_ context.Context, id int64) (workrecord.WorkRecord, error) {
	s.note(storeCall{Method: "WorkRecord", ID: id})
	return s.find(id)
}

func (s stubStore) CreateWorkRecord(_ context.Context, actor int64, in workrecord.Fields) (workrecord.WorkRecord, error) {
	s.note(storeCall{Method: "CreateWorkRecord", Actor: actor, Input: in})
	if s.err != nil || len(s.records) == 0 {
		return workrecord.WorkRecord{}, cmp.Or(s.err, errors.New("stubStore has no record to return"))
	}
	return s.records[0], nil
}

func (s stubStore) ReplaceWorkRecord(_ context.Context, actor, id int64, in workrecord.Fields) (workrecord.WorkRecord, error) {
	s.note(storeCall{Method: "ReplaceWorkRecord", Actor: actor, ID: id, Input: in})
	return s.find(id)
}

func (s stubStore) DeleteWorkRecord(_ context.Context, actor, id int64) error {
	s.note(storeCall{Method: "DeleteWorkRecord", Actor: actor, ID: id})
	_, err := s.find(id)
	return err
}

func (s stubStore) find(id int64) (workrecord.WorkRecord, error) {
	if s.err != nil {
		return workrecord.WorkRecord{}, s.err
	}
	for _, r := range s.records {
		if r.ID == id {
			return r, nil
		}
	}
	return workrecord.WorkRecord{}, store.ErrNotFound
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

// quantity and day are values written into fixtures.
func quantity(q workrecord.Quantity) *workrecord.Quantity { return &q }
func day(text string) *civil.Date                         { return ptr(civil.MustParse(text)) }

// exampleRecord is the synthetic record the stub store holds. The store
// hands back times in UTC, so the fixture's are too.
var exampleRecord = workrecord.WorkRecord{ID: 12, Fields: workrecord.Fields{VehicleID: 1, Status: "done",
	Kind: "repair", OccurredOn: day("2024-02-13"), Odometer: ptr(int64(22549)), Description: "Battery replacement",
	Vendor: "Example Motors", InvoiceNumber: "14527", CostCents: ptr(int64(92325)),
	Details: json.RawMessage(`{"jobs": []}`),
	Lines: []workrecord.Line{
		{Kind: "part", Description: "Battery", Quantity: quantity(1500), CostCents: ptr(int64(31500)), Job: "B"},
		{Kind: "labor", Description: "Install"},
	}},
	CreatedAt: time.Date(2026, 1, 2, 9, 4, 5, 0, time.UTC), UpdatedAt: time.Date(2026, 1, 3, 3, 4, 5, 0, time.UTC)}

// exampleJSON is exampleRecord as the routes write it.
const exampleJSON = `{"id":12,"vehicle_id":1,"status":"done","kind":"repair","occurred_on":"2024-02-13",` +
	`"odometer":22549,"description":"Battery replacement","vendor":"Example Motors","invoice_number":"14527",` +
	`"cost_cents":92325,"notes":"","details":{"jobs":[]},"lines":[` +
	`{"kind":"part","description":"Battery","part_number":"","quantity":1.5,"unit":"","cost_cents":31500,"job":"B"},` +
	`{"kind":"labor","description":"Install","part_number":"","quantity":null,"unit":"","cost_cents":null,"job":""}],` +
	`"import_source":null,"created_at":"2026-01-02T09:04:05Z","updated_at":"2026-01-03T03:04:05Z"}`

func TestWorkRecordRoutes(t *testing.T) {
	t.Parallel()
	withJSON := []string{"Content-Type", "application/json"}
	records := []workrecord.WorkRecord{exampleRecord}
	tests := []struct {
		name       string
		err        error
		records    []workrecord.WorkRecord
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
					{"kind": "labor", "quantity": 2}, {"kind": "fee", "quantity": null}]}`,
			wantStatus: http.StatusCreated, wantBody: exampleJSON,
			wantCalls: []storeCall{{Method: "CreateWorkRecord", Actor: 7, Input: workrecord.Fields{VehicleID: 1,
				Status: "done", Kind: "repair", OccurredOn: day("2024-02-13"), Odometer: ptr(int64(22549)),
				Description: "Battery replacement", Vendor: "Example Motors", InvoiceNumber: "14527",
				CostCents: ptr(int64(92325)), Notes: "n", Details: json.RawMessage(`{"jobs": []}`),
				Lines: []workrecord.Line{{Kind: "part", Quantity: quantity(1500), CostCents: ptr(int64(31500)), Job: "B"},
					{Kind: "labor", Quantity: quantity(2000)}, {Kind: "fee"}}}}}},
		{name: "create with nulls", records: records, method: http.MethodPost, path: "/api/v1/work-records",
			headers:    []string{"Content-Type", "application/json; charset=utf-8"},
			body:       `{"vehicle_id": 1, "status": "planned", "occurred_on": null, "details": null}`,
			wantStatus: http.StatusCreated,
			// The body's null details reach the store as they were sent;
			// workrecord.Fields.Normalize makes them {}.
			wantCalls: []storeCall{{Method: "CreateWorkRecord", Actor: 7, Input: workrecord.Fields{VehicleID: 1,
				Status: "planned", Details: json.RawMessage("null")}}}},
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
			wantBody: `{"error":"invalid_request","detail":"lines[0].quantity: must be a number with at most 3 decimal places"}`},
		{name: "a quantity as a string", method: http.MethodPost, path: "/api/v1/work-records", headers: withJSON,
			body: `{"lines": [{}, {"quantity": "2"}]}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"lines[1].quantity: must be a number with at most 3 decimal places"}`},
		{name: "a quantity with four places", method: http.MethodPost, path: "/api/v1/work-records", headers: withJSON,
			body: `{"lines": [{"quantity": 1.2345}]}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"lines[0].quantity: must be a number with at most 3 decimal places"}`},
		{name: "an empty date", method: http.MethodPost, path: "/api/v1/work-records", headers: withJSON,
			body: `{"vehicle_id": 1, "occurred_on": ""}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"occurred_on: must be a date as YYYY-MM-DD"}`},
		{name: "an id in the body", method: http.MethodPost, path: "/api/v1/work-records", headers: withJSON,
			body: `{"id": 12, "vehicle_id": 1}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"body: unknown field \"id\""}`},
		{name: "a repeated key", method: http.MethodPost, path: "/api/v1/work-records", headers: withJSON,
			body: `{"vehicle_id": 1, "vehicle_id": 2}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"vehicle_id: is repeated"}`},
		{name: "replace", records: records, method: http.MethodPut, path: "/api/v1/work-records/12", headers: withJSON,
			body: `{"vehicle_id": 2, "occurred_on": "2024-02-12"}`, wantStatus: http.StatusOK, wantBody: exampleJSON,
			wantCalls: []storeCall{{Method: "ReplaceWorkRecord", Actor: 7, ID: 12, Input: workrecord.Fields{VehicleID: 2,
				OccurredOn: day("2024-02-12")}}}},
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
