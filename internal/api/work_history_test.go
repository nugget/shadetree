package api

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/store"
)

func TestWorkHistoryLinks(t *testing.T) {
	t.Parallel()
	h, db, viewer, member := historyFixture(t)
	if _, err := db.Exec(t.Context(), "UPDATE users SET role='viewer' WHERE username='tech'"); err != nil {
		t.Fatal(err)
	}
	add := func(i int, path, body string) string {
		t.Helper()
		return createdID(t, h, path, member, workKey(i), body)
	}
	reading := add(1, readingPath, standalone)
	report := add(2, squawkPath, simpleReport+"}")
	job := add(3, workPath, simpleVisit+`,"odometer_in_id":"`+reading+`","squawks":[{"squawk_id":"`+report+`"}]}`)
	other := add(4, workPath, simpleVisit+"}")
	metric := add(5, metricsPath, quantity)
	result := `"readings":[{"metric_id":"` + metric + `","value":0.0000100,"unit":"ppm"}]}`
	set := add(6, setsPath, sampleDay+`"work_record_id":"`+job+`",`+result)
	unrelated := add(7, setsPath, sampleDay+result)
	sample, _ := readSet(t, h, setsPath+"/"+set, member)
	original := sendFile(t, h, 201, member, workKey(8), "file", thumbnailPNG(t))
	for i, target := range []struct{ field, id string }{
		{"work_record_id", job}, {"odometer_reading_id", reading}, {"squawk_id", report}, {"measurement_set_id", set},
		{"measurement_id", sample.Readings[0].ID.String()}, {"vehicle_id", carID}, {"work_record_id", other}, {"measurement_set_id", unrelated},
	} {
		add(10+i, attachmentPath, fmt.Sprintf(`{"media_id":%q,"%s":%q,"caption":"Use %d"}`, original, target.field, target.id, i))
	}
	base := workPath + "/" + job + "/"
	for _, path := range []string{"media-attachments", "measurement-sets", "squawks", "wheel-changes", "tire-mountings"} {
		request(t, h, 401, "GET", base+path, "", "", "")
		request(t, h, 404, "GET", workPath+"/"+testKey+"/"+path, viewer, "", "")
		request(t, h, 400, "GET", base+path+"?offset=-1", viewer, "", "")
		request(t, h, 200, "GET", base+path+"?offset=50", viewer, "", "")
	}
	get := func(path string) string {
		t.Helper()
		return request(t, h, 200, "GET", base+path, viewer, "", "").Body.String()
	}
	if got := get("measurement-sets"); !strings.Contains(got, set) || strings.Contains(got, unrelated) || !strings.Contains(got, "0.0000100") {
		t.Fatal("work measurements crossed jobs or lost scale")
	}
	if !strings.Contains(get("squawks"), report) {
		t.Fatal("missing linked report")
	}
	files := func(want ...string) {
		t.Helper()
		var page struct {
			Attachments []store.AttachmentEntry `json:"attachments"`
		}
		if err := json.Unmarshal([]byte(get("media-attachments")), &page); err != nil || len(page.Attachments) != len(want) {
			t.Fatalf("got %d links, want %d: %v", len(page.Attachments), len(want), err)
		}
		for _, a := range page.Attachments {
			i := slices.Index(want, a.Caption)
			if a.MediaID.String() != original || i < 0 {
				t.Fatal("unrelated or duplicate evidence")
			}
			want = slices.Delete(want, i, i+1)
		}
	}
	files("Use 0", "Use 1", "Use 2", "Use 3", "Use 4")
	if _, err := db.Exec(t.Context(), "UPDATE measurement_sets SET deleted=now() WHERE id=$1", set); err != nil {
		t.Fatal(err)
	}
	files("Use 0", "Use 1", "Use 2")
	if _, err := db.Exec(t.Context(), "UPDATE work_record_squawks SET deleted=now() WHERE work_record_id=$1", job); err != nil {
		t.Fatal(err)
	}
	files("Use 0", "Use 1")
	if strings.Contains(get("squawks"), report) {
		t.Fatal("withdrawn attempt still associated")
	}
	if _, err := db.Exec(t.Context(), "UPDATE media SET deleted=now() WHERE id=$1", original); err != nil {
		t.Fatal(err)
	}
	files()
	if _, err := db.Exec(t.Context(), "UPDATE work_records SET deleted=now() WHERE id=$1", job); err != nil {
		t.Fatal(err)
	}
	request(t, h, 404, "GET", base+"measurement-sets", viewer, "", "")
	request(t, h, 404, "GET", base+"media-attachments", viewer, "", "")
}

func TestWorkMeasurementPages(t *testing.T) {
	t.Parallel()
	h, _, reader, writer := historyFixture(t)
	visit := createdID(t, h, workPath, writer, workKey(1), simpleVisit+"}")
	metric := createdID(t, h, metricsPath, writer, workKey(2), finding)
	body := sampleDay + `"work_record_id":"` + visit + `","readings":[{"metric_id":"` + metric + `","boolean_value":false}]}`
	remaining := make(map[string]bool)
	for i := range store.HistoryPageSize + 1 {
		remaining[createdID(t, h, setsPath, writer, workKey(3+i), body)] = true
	}
	for _, offset := range []int{0, store.HistoryPageSize} {
		path := fmt.Sprintf("%s/%s/measurement-sets?offset=%d", workPath, visit, offset)
		var page measurementsResponse
		if err := json.Unmarshal(request(t, h, 200, "GET", path, reader, "", "").Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		if offset == 0 && (len(page.Sets) != store.HistoryPageSize || page.NextOffset == nil || *page.NextOffset != store.HistoryPageSize) {
			t.Fatal("missing first page or next offset")
		}
		if offset != 0 && (len(page.Sets) != 1 || page.NextOffset != nil) {
			t.Fatal("unexpected last page")
		}
		for _, set := range page.Sets {
			delete(remaining, set.ID.String())
		}
	}
	if len(remaining) != 0 {
		t.Fatal("lost results across pages with the same observation day")
	}
}
