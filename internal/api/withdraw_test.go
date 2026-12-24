package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/store"
)

func adminFixture(t *testing.T) (http.Handler, *pgxpool.Pool, string, string) {
	t.Helper()
	h, db, member, admin := historyFixture(t)
	if _, err := db.Exec(t.Context(), "UPDATE users SET role='admin' WHERE username='editor'"); err != nil {
		t.Fatal(err)
	}
	return h, db, member, admin
}

func TestWithdrawPurchase(t *testing.T) {
	t.Parallel()
	h, db, member, admin := adminFixture(t)
	tag := func(path string) string {
		t.Helper()
		return request(t, h, 200, "GET", path, member, "", "").Header().Get("ETag")
	}
	reading := createdID(t, h, readingPath, member, testKey, standalone)
	meter := readingPath + "/" + reading
	body := minimalFill + `,"odometer_reading_id":"` + reading + `"}`
	fill := createdID(t, h, fillPath, member, fillKey, body)
	path := fillPath + "/" + fill
	version := tag(path)
	for _, tc := range []struct {
		tag, body string
		status    int
	}{
		{"", "", 428}, {"*", "", 400}, {`W/"weak"`, "", 400}, {`"one", "two"`, "", 400}, {`"old"`, "", 412}, {version, "{}", 400},
	} {
		request(t, h, tc.status, "DELETE", path, admin, tc.tag, tc.body)
	}
	request(t, h, 400, "DELETE", path+"?force=1", admin, version, "")
	request(t, h, 403, "DELETE", path, member, version, "")
	request(t, h, 422, "DELETE", meter, admin, tag(meter), "")
	removed := request(t, h, 204, "DELETE", path, admin, version, "")
	if removed.Header().Get("Retained-Odometer-Reading-ID") != reading {
		t.Fatal("fill withdrawal omitted the retained reading")
	}
	request(t, h, 404, "DELETE", path, admin, version, "")
	request(t, h, 404, "GET", path, member, "", "")
	request(t, h, 404, "PUT", path, member, version, body)
	if got := createdID(t, h, fillPath, member, fillKey, body); got != fill {
		t.Fatal("withdrawal changed the original receipt")
	}
	var retained bool
	err := db.QueryRow(t.Context(), `SELECT f.deleted IS NOT NULL AND f.odometer_reading_id=$2
		AND f.added_by=(SELECT id FROM users WHERE username='tech')
		AND f.changed_by=(SELECT id FROM users WHERE username='editor')
		FROM fuel_fills f WHERE id=$1`, fill, reading).Scan(&retained)
	if err != nil || !retained {
		t.Fatalf("lost withdrawal attribution or evidence: %v", err)
	}
	replacement := createdID(t, h, fillPath, member, nextKey, body)
	if replacement == fill {
		t.Fatal("new key revived a withdrawn fill")
	}
	request(t, h, 422, "POST", fillPath, member, otherID, body)
	newPath := fillPath + "/" + replacement
	// The archived purchase still belongs to its original car.
	request(t, h, 422, "PATCH", newPath, member, tag(newPath), fmt.Sprintf(`{"vehicle_id":"%s","odometer_reading_etag":%q}`, otherID, tag(meter)))
	request(t, h, 204, "DELETE", newPath, admin, tag(newPath), "")
	vehicle := fleetPath + "/" + carID
	request(t, h, 204, "PUT", vehicle, member, tag(vehicle), `{"display_name":"Existing","odometer_in_id":"`+reading+`"}`)
	request(t, h, 422, "DELETE", meter, admin, tag(meter), "")
	request(t, h, 204, "PUT", vehicle, member, tag(vehicle), `{"display_name":"Existing"}`)
	request(t, h, 204, "DELETE", meter, admin, tag(meter), "")
	request(t, h, 404, "GET", meter, member, "", "")
	request(t, h, 422, "POST", fillPath, member, otherID, body)
}

func TestWithdrawFillAndReading(t *testing.T) {
	t.Parallel()
	h, db, member, admin := adminFixture(t)
	meter := createdID(t, h, readingPath, member, testKey, standalone)
	body := minimalFill + `,"odometer_reading_id":"` + meter + `"}`
	fill := createdID(t, h, fillPath, member, fillKey, body)
	path, reading := fillPath+"/"+fill, readingPath+"/"+meter
	tag := func(path string) string { return workTag(t, h, path, admin) }
	fv, rv := tag(path), tag(reading)
	const paired = "?withdraw_odometer=true"
	remove := func(status int, url, token, version string, tags ...string) {
		t.Helper()
		r := httptest.NewRequestWithContext(t.Context(), "DELETE", url, nil)
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("If-Match", version)
		for _, v := range tags {
			r.Header.Add("If-Match-Odometer", v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status || w.Header().Get("Retained-Odometer-Reading-ID") != "" {
			t.Fatalf("paired withdrawal returned %d, want %d and no retained reading", w.Code, status)
		}
	}
	remove(403, path+paired, member, fv, rv)
	remove(400, path, admin, fv, rv)
	remove(400, path+paired+"&withdraw_odometer=true", admin, fv, rv)
	remove(428, path+paired, admin, fv)
	remove(400, path+paired, admin, fv, "*")
	remove(400, path+paired, admin, fv, rv, rv)
	remove(412, path+paired, admin, `"stale"`, rv)
	remove(412, path+paired, admin, fv, `"stale"`)
	unlinked := fillPath + "/" + createdID(t, h, fillPath, member, nextKey, minimalFill+"}")
	remove(422, unlinked+paired, admin, tag(unlinked), rv)
	remove(204, unlinked, admin, tag(unlinked))

	car := fleetPath + "/" + carID
	request(t, h, 204, "PUT", car, member, tag(car), `{"display_name":"Existing","odometer_in_id":"`+meter+`"}`)
	remove(422, path+paired, admin, fv, rv)
	if tag(path) != fv || tag(reading) != rv {
		t.Fatal("blocked withdrawal changed the pair")
	}
	request(t, h, 204, "PUT", car, member, tag(car), `{"display_name":"Existing"}`)
	remove(204, path+paired, admin, fv, rv)
	for _, resource := range []string{path, reading} {
		request(t, h, 404, "GET", resource, member, "", "")
	}
	if createdID(t, h, fillPath, member, fillKey, body) != fill || createdID(t, h, readingPath, member, testKey, standalone) != meter {
		t.Fatal("paired withdrawal lost a receipt")
	}
	var attributed bool
	err := db.QueryRow(t.Context(), `SELECT f.deleted IS NOT NULL AND f.deleted=r.deleted AND
		f.changed_by=r.changed_by AND r.changed_by=(SELECT id FROM users WHERE username='editor')
		FROM fuel_fills f JOIN odometer_readings r ON r.id=f.odometer_reading_id
		WHERE f.id=$1 AND r.id=$2`, fill, meter).Scan(&attributed)
	if err != nil || !attributed {
		t.Fatalf("lost linked records or attribution: %v", err)
	}
}

func TestWithdrawEvidence(t *testing.T) {
	t.Parallel()
	h, db, member, admin := adminFixture(t)
	file := sendFile(t, h, 201, member, testKey, "file", "original")
	path := mediaPath + "/" + file
	body := `{"media_id":"` + file + `","vehicle_id":"` + carID + `"}`
	link := createdID(t, h, attachmentPath, member, fillKey, body)
	url := attachmentPath + "/" + link
	tag := func(path string) string { return request(t, h, 200, "GET", path, admin, "", "").Header().Get("ETag") }
	request(t, h, 204, "DELETE", url, admin, tag(url), "")
	request(t, h, 404, "GET", url, member, "", "")
	request(t, h, 200, "GET", path+"/content", member, "", "")
	if got := createdID(t, h, attachmentPath, member, fillKey, body); got != link {
		t.Fatal("lost original link receipt")
	}
	other := createdID(t, h, attachmentPath, member, nextKey, body)
	if other == link {
		t.Fatal("expected an independent attachment")
	}
	second := createdID(t, h, attachmentPath, member, otherID, strings.Replace(body, carID, otherID, 1))
	version := tag(path)
	request(t, h, 204, "PUT", path, member, version, `{"content_type":"image/jpeg"}`)
	request(t, h, 412, "DELETE", path, admin, version, "")
	request(t, h, 204, "DELETE", path, admin, tag(path), "")
	if got := sendFile(t, h, 201, member, testKey, "file", "original"); got != file {
		t.Fatal("lost original upload receipt")
	}
	for _, hidden := range []string{path, path + "/content", attachmentPath + "/" + other, attachmentPath + "/" + second} {
		request(t, h, 404, "GET", hidden, member, "", "")
	}
	request(t, h, 422, "POST", attachmentPath, member, carID, body)
	if got := request(t, h, 200, "GET", mediaPath, admin, "", ""); strings.TrimSpace(got.Body.String()) != `{"media":[]}` {
		t.Fatal("withdrawn original listed")
	}
	var kept bool
	err := db.QueryRow(t.Context(), `SELECT deleted IS NOT NULL AND content='original'
		AND (SELECT count(*)=2 FROM media_attachments WHERE media_id=$1 AND deleted IS NULL)
		FROM media WHERE id=$1`, file).Scan(&kept)
	if err != nil || !kept {
		t.Fatalf("original or links lost: %v", err)
	}
}

func TestListUploads(t *testing.T) {
	t.Parallel()
	h, db, member, admin := adminFixture(t)
	for _, q := range []string{"?offset=-1", "?offset=1&offset=2", "?offset=2147483648", "?other=1"} {
		request(t, h, 400, "GET", mediaPath+q, admin, "", "")
	}
	// Seed a full page with identical timestamps to exercise the ID tie-break.
	_, err := db.Exec(t.Context(), `INSERT INTO media(content,content_type,source)
		SELECT 'example','text/plain','scanner' FROM generate_series(1,$1::int)`, store.HistoryPageSize)
	if err != nil {
		t.Fatal(err)
	}
	loose := sendFile(t, h, 201, member, testKey, "file", "lost")
	get := func(q string) mediaResponse {
		t.Helper()
		resp := request(t, h, 200, "GET", mediaPath+q, admin, "", "")
		var page mediaResponse
		if err := json.Unmarshal(resp.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		return page
	}
	page := get("")
	if len(page.Media) != store.HistoryPageSize || page.NextOffset == nil || *page.NextOffset != store.HistoryPageSize {
		t.Fatal("expected full page with continuation")
	}
	first := page.Media[0]
	if first.ID.String() != loose || first.Added.IsZero() || first.Original.ByteSize != 4 || first.Original.OriginalFilename == nil || *first.Original.OriginalFilename != "private.bin" {
		t.Fatal("missing unlinked original metadata")
	}
	last := get(fmt.Sprintf("?offset=%d", *page.NextOffset))
	if len(last.Media) != 1 || last.NextOffset != nil || last.Media[0].ID.String() >= page.Media[len(page.Media)-1].ID.String() {
		t.Fatal("wrong order or continuation on final page")
	}
}
