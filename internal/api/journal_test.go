package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const updatePath = "/api/v1/work-updates"

func TestWorkJournal(t *testing.T) {
	t.Parallel()
	h, db, member, admin := adminFixture(t)
	job := createdID(t, h, workPath, member, workKey(1), simpleVisit+`,"started_on":"2026-01-01"}`)
	path := workPath + "/" + job
	journal := path + "/journal"
	get := func(url string) string {
		t.Helper()
		return request(t, h, 200, "GET", url, member, "", "").Body.String()
	}
	jobTag := workTag(t, h, path, member)
	f1 := sendFile(t, h, 201, member, workKey(2), "file", "first")
	f2 := sendFile(t, h, 201, member, workKey(3), "file", "second")
	input := fmt.Sprintf(`{"work_record_id":%q,"notes":"Front pads","media_ids":[%q,%q]}`, job, f2, f1)
	key := workKey(4)
	request(t, h, 401, "POST", updatePath, "", key, input)
	request(t, h, 401, "GET", journal, "", "", "")
	request(t, h, 404, "GET", workPath+"/"+otherID+"/journal", member, "", "")
	request(t, h, 400, "GET", journal+"?offset=-1", member, "", "")
	request(t, h, 400, "POST", updatePath, member, key, strings.Replace(input, "notes", "added_by", 1))
	for _, bad := range []string{
		`{"work_record_id":"` + job + `","notes":"   "}`,
		strings.Replace(input, job, otherID, 1),
		strings.Replace(input, f1, f2, 1),
		strings.Replace(input, f1, otherID, 1),
	} {
		request(t, h, 422, "POST", updatePath, member, key, bad)
	}
	if strings.Contains(get(journal), "Front pads") || strings.Contains(get(path+"/media-attachments"), f2) {
		t.Fatal("failed post left a partial update or file")
	}
	postID := createdID(t, h, updatePath, member, key, input)
	post := updatePath + "/" + postID
	if createdID(t, h, updatePath, member, key, input) != postID || workTag(t, h, path, member) != jobTag {
		t.Fatal("post retry or independent job version changed")
	}
	request(t, h, 409, "POST", updatePath, member, key, strings.Replace(input, "pads", "rotors", 1))
	request(t, h, 422, "POST", updatePath, member, workKey(5), input)
	if got := get(path + "/media-attachments"); strings.Count(got, f1) != 1 || strings.Count(got, f2) != 1 {
		t.Fatal("gallery should list both job attachments once")
	}
	if got := activityPage(t, h, member, "").Activity; len(got) != 1 || got[0].Kind != "work" || len(got[0].MediaIDs) != 2 {
		t.Fatal("job posts should contribute files only to the job row")
	}
	if strings.Contains(get(fleetPath+"/"+carID+"/logbook-entries"), job) || strings.Contains(get(fleetPath+"/"+carID+"/logbook-entries"), "Front pads") {
		t.Fatal("job post leaked into vehicle diary")
	}
	old := workTag(t, h, post, member)
	correction := strings.Replace(input, "Front pads", "Front inner pads", 1)
	request(t, h, 422, "PUT", post, member, old, strings.Replace(input, job, otherID, 1))
	request(t, h, 422, "PUT", post, member, old, strings.Replace(input, f1, otherID, 1))
	request(t, h, 204, "PUT", post, admin, old, correction)
	request(t, h, 412, "PUT", post, member, old, input)
	request(t, h, 403, "DELETE", post, member, old, "")
	request(t, h, 412, "DELETE", post, admin, old, "")
	other := createdID(t, h, workPath, member, workKey(6), simpleVisit+`,"completed_on":"2026-01-02"}`)
	createdID(t, h, updatePath, admin, workKey(7), fmt.Sprintf(`{"work_record_id":%q,"media_ids":[%q]}`, other, f1))
	text := createdID(t, h, updatePath, admin, workKey(8), fmt.Sprintf(`{"work_record_id":%q,"notes":"Parts ordered"}`, job))
	metric := createdID(t, h, metricsPath, member, workKey(9), quantity)
	set := createdID(t, h, setsPath, member, workKey(10), sampleDay+`"work_record_id":"`+job+`","readings":[{"metric_id":"`+metric+`","value":6.5,"unit":"mm"}]}`)
	var page journalResponse
	if err := json.Unmarshal([]byte(get(journal)), &page); err != nil {
		t.Fatal(err)
	}
	rows := page.Entries
	if len(rows) != 3 || rows[0].Kind != "measurement" || rows[0].ID.String() != set || rows[1].ID.String() != text ||
		rows[2].ID.String() != postID || rows[2].Kind != "update" || rows[2].Notes != "Front inner pads" ||
		len(rows[2].MediaIDs) != 2 || rows[2].MediaIDs[0].String() != f2 || rows[2].MediaIDs[1].String() != f1 ||
		rows[1].AddedBy == nil || rows[2].AddedBy == nil || *rows[2].AddedBy == *rows[1].AddedBy || rows[2].Added.IsZero() {
		t.Fatalf("bad order, attribution or grouping: %+v", rows)
	}
	if open := get(fleetPath + "/" + carID + "/open-work-records"); !strings.Contains(open, job) || strings.Contains(open, other) {
		t.Fatal("open jobs included completed work or missed current work")
	}
	request(t, h, 204, "DELETE", post, admin, workTag(t, h, post, admin), "")
	request(t, h, 404, "GET", post, member, "", "")
	if strings.Contains(get(journal), postID) || strings.Contains(get(path+"/media-attachments"), f1) || !strings.Contains(get(workPath+"/"+other+"/journal"), f1) {
		t.Fatal("withdrawing a post must hide just its own file links")
	}
	if createdID(t, h, updatePath, member, key, input) != postID {
		t.Fatal("withdrawal lost retry receipt")
	}
	var ok bool
	if err := db.QueryRow(t.Context(), `SELECT count(*)=2 AND bool_and(a.deleted IS NOT NULL AND m.deleted IS NULL)
        FROM media_attachments a JOIN media m ON m.id=a.media_id WHERE a.work_update_id=$1`, postID).Scan(&ok); err != nil || !ok {
		t.Fatalf("withdrawal lost evidence: %v", err)
	}
}

func TestJournalVisibility(t *testing.T) {
	t.Parallel()
	h, db, member, admin := adminFixture(t)
	job := createdID(t, h, workPath, member, workKey(1), simpleVisit+"}")
	path := workPath + "/" + job
	file := sendFile(t, h, 201, member, workKey(2), "file", "synthetic")
	post := updatePath + "/" + createdID(t, h, updatePath, member, workKey(3), fmt.Sprintf(`{"work_record_id":%q,"media_ids":[%q]}`, job, file))
	if _, err := db.Exec(t.Context(), `INSERT INTO work_updates(work_record_id,notes) SELECT $1,'Update' FROM generate_series(1,50)`, job); err != nil {
		t.Fatal(err)
	}
	page := func(offset string) journalResponse {
		t.Helper()
		var page journalResponse
		if err := json.Unmarshal(request(t, h, 200, "GET", path+"/journal"+offset, member, "", "").Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		return page
	}
	if p := page(""); len(p.Entries) != 50 || p.NextOffset == nil || *p.NextOffset != 50 {
		t.Fatal("bad journal page")
	}
	if p := page("?offset=50"); len(p.Entries) != 1 || p.NextOffset != nil || len(p.Entries[0].MediaIDs) != 1 {
		t.Fatal("bad journal continuation")
	}
	if _, err := db.Exec(t.Context(), "UPDATE media SET deleted=now() WHERE id=$1", file); err != nil {
		t.Fatal(err)
	}
	if len(page("?offset=50").Entries[0].MediaIDs) != 0 {
		t.Fatal("withdrawn original still visible")
	}
	if _, err := db.Exec(t.Context(), "UPDATE users SET role='viewer' WHERE username='tech'"); err != nil {
		t.Fatal(err)
	}
	request(t, h, 403, "POST", updatePath, member, workKey(4), "{")
	request(t, h, 200, "GET", post, member, "", "")
	request(t, h, 204, "DELETE", path, admin, workTag(t, h, path, admin), "")
	for _, url := range []string{path + "/journal", post} {
		request(t, h, 404, "GET", url, member, "", "")
	}
	request(t, h, 422, "POST", updatePath, admin, workKey(5), fmt.Sprintf(`{"work_record_id":%q,"notes":"stale tab"}`, job))
}
