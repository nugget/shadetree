package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/store"
)

func TestWorkReading(t *testing.T) {
	t.Parallel()
	h, db, member, other := historyFixture(t)
	job := workPath + "/" + createdID(t, h, workPath, member, workKey(1), simpleVisit+"}")
	path := job + "/odometer-readings"
	version := workTag(t, h, job, member)
	in := workVehicle + `"checkpoint":"in","reading":0,"unit":"km","origin":"observed",
		"observed_on":"2026-01-01","observed_at":"2026-01-01T23:00:00-06:00"}`
	out := strings.Replace(in, `"in"`, `"out"`, 1)
	post := func(status, key int, tag, value string) string {
		t.Helper()
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader(value))
		r.Header.Set("Authorization", "Bearer "+member)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Idempotency-Key", workKey(key))
		if tag != "" {
			r.Header.Set("If-Match", tag)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code != status {
			t.Fatalf("reading %d returned %d, want %d: %s", key, rec.Code, status, rec.Body)
		}
		if status != http.StatusCreated {
			return ""
		}
		var result recordReceipt
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || !result.ID.Valid ||
			rec.Header().Get("Location") != readingPath+"/"+result.ID.String() {
			t.Fatal("missing reading receipt or location")
		}
		return result.ID.String()
	}
	request(t, h, 401, "POST", path, "", "", "")
	post(428, 2, "", in)
	post(422, 3, version, strings.Replace(in, carID, otherID, 1))
	post(422, 4, version, strings.Replace(in, `"in"`, `"both"`, 1))
	post(422, 5, version, strings.ReplaceAll(in, "2026-", "2999-"))
	first := post(201, 6, version, in)
	if !strings.Contains(request(t, h, 200, "GET", readingPath+"/"+first, other, "", "").Body.String(), `"time_zone":"-06:00"`) {
		t.Fatal("reading lost its source offset")
	}
	next := workTag(t, h, job, member)
	post(409, 6, version, out)
	post(412, 7, version, out)
	post(422, 8, next, in)
	last := post(201, 9, next, out)
	if post(201, 6, version, in) != first || first == last {
		t.Fatal("replay did not recover the original intake reading")
	}
	body := request(t, h, 200, "GET", job, other, "", "").Body.String()
	if !strings.Contains(body, `"odometer_in_id":"`+first+`"`) || !strings.Contains(body, `"odometer_out_id":"`+last+`"`) ||
		strings.Contains(body, "completed_on") {
		t.Fatal("wrong checkpoints or changed job status")
	}
	// The reading insert succeeds before the larger visit fails its PUT
	// size check. Both the reading and its receipt must roll back.
	large := simpleVisit + `,"notes":""}`
	large = strings.Replace(large, `""`, `"`+strings.Repeat("x", store.MaxRecordBytes-len(large)-1)+`"`, 1)
	full := workPath + "/" + createdID(t, h, workPath, member, workKey(10), large)
	path = full + "/odometer-readings"
	post(422, 11, workTag(t, h, full, member), in)
	var n int
	if err := db.QueryRow(t.Context(), "SELECT count(*) FROM odometer_readings").Scan(&n); err != nil || n != 2 {
		t.Fatalf("expected exactly two readings, got %d: %v", n, err)
	}
}
