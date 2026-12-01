package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/store"
)

func ptr[T any](v T) *T { return &v }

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
	auth := []string{"Authorization", "Bearer " + goodToken}
	jsonType := []string{"Content-Type", "application/json"}
	withJSON := append(append([]string{}, auth...), jsonType...)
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
		{name: "list", records: records, method: http.MethodGet, path: "/api/v1/work-records", headers: auth,
			wantStatus: http.StatusOK, wantBody: `{"work_records":[` + exampleJSON + `]}`,
			wantCalls: []storeCall{{Method: "WorkRecords"}}},
		{name: "list one vehicle", method: http.MethodGet, path: "/api/v1/work-records?vehicle_id=3", headers: auth,
			wantStatus: http.StatusOK, wantBody: `{"work_records":[]}`, wantCalls: []storeCall{{Method: "WorkRecords", ID: 3}}},
		{name: "list with a bad vehicle", method: http.MethodGet, path: "/api/v1/work-records?vehicle_id=03", headers: auth,
			wantStatus: http.StatusBadRequest,
			wantBody:   `{"error":"invalid_request","detail":"vehicle_id: must be a positive integer"}`},
		{name: "list unavailable", err: fmt.Errorf("list work records: %w", context.DeadlineExceeded), method: http.MethodGet,
			path: "/api/v1/work-records", headers: auth, wantStatus: http.StatusServiceUnavailable, wantBody: `{"error":"unavailable"}`},
		{name: "get", records: records, method: http.MethodGet, path: "/api/v1/work-records/12", headers: auth,
			wantStatus: http.StatusOK, wantBody: exampleJSON, wantCalls: []storeCall{{Method: "WorkRecord", ID: 12}}},
		{name: "get unknown", records: records, method: http.MethodGet, path: "/api/v1/work-records/13", headers: auth,
			wantStatus: http.StatusNotFound, wantBody: `{"error":"not_found"}`},
		{name: "get a malformed ID", records: records, method: http.MethodGet, path: "/api/v1/work-records/twelve",
			headers: auth, wantStatus: http.StatusNotFound, wantBody: `{"error":"not_found"}`},
		{name: "get ID 0", records: records, method: http.MethodGet, path: "/api/v1/work-records/0", headers: auth,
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
			headers:    append(append([]string{}, auth...), "Content-Type", "application/json; charset=utf-8"),
			body:       `{"vehicle_id": 1, "status": "planned", "occurred_on": null, "details": null}`,
			wantStatus: http.StatusCreated,
			wantCalls: []storeCall{{Method: "CreateWorkRecord", Actor: 7, Input: store.WorkRecordInput{VehicleID: 1,
				Status: "planned", Lines: []store.WorkRecordLine{}}}}},
		{name: "create refused by the store", err: &store.ValidationError{Field: "occurred_on", Problem: "is required when status is done"},
			method: http.MethodPost, path: "/api/v1/work-records", headers: withJSON, body: `{"vehicle_id": 1}`,
			wantStatus: http.StatusBadRequest,
			wantBody:   `{"error":"invalid_request","detail":"occurred_on: is required when status is done"}`},
		{name: "unknown key", method: http.MethodPost, path: "/api/v1/work-records", headers: withJSON,
			body: `{"vehicle_id": 1, "bogus": 2}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"body: unknown field \"bogus\""}`},
		{name: "fractional odometer", method: http.MethodPost, path: "/api/v1/work-records", headers: withJSON,
			body: `{"odometer": 1.5}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"odometer: must be an integer"}`},
		{name: "line kind of the wrong type", method: http.MethodPost, path: "/api/v1/work-records", headers: withJSON,
			body: `{"lines": [{}, {"kind": 3}]}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"lines[1].kind: must be a string"}`},
		{name: "quantity of the wrong type", method: http.MethodPost, path: "/api/v1/work-records", headers: withJSON,
			body: `{"lines": [{"quantity": true}]}`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"lines[0].quantity: must be a number or a string"}`},
		{name: "malformed JSON", method: http.MethodPost, path: "/api/v1/work-records", headers: withJSON,
			body: `{"vehicle_id": 1`, wantStatus: http.StatusBadRequest,
			wantBody: `{"error":"invalid_request","detail":"body: malformed JSON"}`},
		{name: "empty body", method: http.MethodPost, path: "/api/v1/work-records", headers: withJSON,
			wantStatus: http.StatusBadRequest, wantBody: `{"error":"invalid_request","detail":"body: must be a JSON object"}`},
		{name: "array body", method: http.MethodPost, path: "/api/v1/work-records", headers: withJSON, body: `[]`,
			wantStatus: http.StatusBadRequest, wantBody: `{"error":"invalid_request","detail":"body: must be a JSON object"}`},
		{name: "two objects", method: http.MethodPost, path: "/api/v1/work-records", headers: withJSON, body: `{} {}`,
			wantStatus: http.StatusBadRequest, wantBody: `{"error":"invalid_request","detail":"body: must hold one JSON object"}`},
		{name: "not JSON", method: http.MethodPost, path: "/api/v1/work-records",
			headers: append(append([]string{}, auth...), "Content-Type", "text/plain"), body: `{}`,
			wantStatus: http.StatusUnsupportedMediaType, wantBody: `{"error":"unsupported_media_type"}`},
		{name: "no content type", method: http.MethodPost, path: "/api/v1/work-records", headers: auth, body: `{}`,
			wantStatus: http.StatusUnsupportedMediaType},
		{name: "too large", method: http.MethodPost, path: "/api/v1/work-records", headers: withJSON,
			body:       `{"notes": "` + strings.Repeat("x", maxRequestBody) + `"}`,
			wantStatus: http.StatusRequestEntityTooLarge, wantBody: `{"error":"too_large"}`},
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
		{name: "delete", records: records, method: http.MethodDelete, path: "/api/v1/work-records/12", headers: auth,
			wantStatus: http.StatusNoContent, wantCalls: []storeCall{{Method: "DeleteWorkRecord", Actor: 7, ID: 12}}},
		{name: "delete unknown", records: records, method: http.MethodDelete, path: "/api/v1/work-records/13",
			headers: auth, wantStatus: http.StatusNotFound, wantBody: `{"error":"not_found"}`},
		{name: "delete imported", err: store.ErrReadOnly, method: http.MethodDelete, path: "/api/v1/work-records/12",
			headers: auth, wantStatus: http.StatusConflict},
		{name: "delete faults", err: fmt.Errorf("delete work record 12: %w", errAny), method: http.MethodDelete,
			path: "/api/v1/work-records/12", headers: auth, wantStatus: http.StatusInternalServerError,
			wantBody: `{"error":"internal_error"}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var calls []storeCall
			s := stubStore{records: test.records, err: test.err, calls: &calls}
			w, log := callWithBody(t, stubAuth{}, s, test.method, test.path, test.body, test.headers...)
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
