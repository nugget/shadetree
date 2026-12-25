package api

import (
	"strings"
	"testing"
)

func TestViewerAccess(t *testing.T) {
	t.Parallel()
	h, db, viewer, member := historyFixture(t)
	ctx := t.Context()
	if _, err := db.Exec(ctx, "UPDATE users SET role='viewer' WHERE username='tech'"); err != nil {
		t.Fatal(err)
	}

	// Unauthorized writes must fail before reading bodies, checking IDs or
	// disclosing that a receipt, version or target exists.
	for pattern := range (server{}).archiveRoutes() {
		method, path, _ := strings.Cut(pattern, " ")
		if method == "GET" && path != mediaPath && path != "/api/v1/about" && !strings.HasPrefix(path, "/api/v1/admin/") {
			continue
		}
		path = strings.ReplaceAll(path, "{id}", carID)
		request(t, h, 401, method, path, "", "", "")
		if pattern == "PATCH "+preferencesPath || path == picturePath {
			// Viewer writes are limited to their own preferences and picture.
			request(t, h, 428, method, path, viewer, "", "")
			continue
		}
		if method == "DELETE" || pattern == "GET "+mediaPath || strings.HasPrefix(path, "/api/v1/site/") || strings.HasPrefix(path, "/api/v1/admin/") {
			request(t, h, 403, method, path, member, "", "")
		}
		r := request(t, h, 403, method, path, viewer, "", "")
		if r.Header().Get("WWW-Authenticate") != "" || strings.TrimSpace(r.Body.String()) != `{"error":"Forbidden"}` {
			t.Errorf("unexpected denial for %s", pattern)
		}
	}
	const purchase = minimalFill + `,"odometer":{"reading":0,"unit":"mi"}}`
	request(t, h, 403, "POST", fillPath, viewer, fillKey, purchase)
	sendFile(t, h, 403, viewer, testKey, "file", "example")
	var empty bool
	err := db.QueryRow(ctx, `SELECT NOT EXISTS(SELECT FROM fuel_fills) AND NOT EXISTS(SELECT FROM media)
        AND NOT EXISTS(SELECT FROM odometer_readings) AND NOT EXISTS(SELECT FROM api_writes)`).Scan(&empty)
	if err != nil || !empty {
		t.Fatalf("denied request reached the archive: %v", err)
	}

	fill := createdID(t, h, fillPath, member, fillKey, purchase)
	file := sendFile(t, h, 201, member, testKey, "file", "example")
	link := createdID(t, h, attachmentPath, member, nextKey, `{"media_id":"`+file+`","fuel_fill_id":"`+fill+`"}`)
	var meter string
	if err := db.QueryRow(ctx, "SELECT odometer_reading_id::text FROM fuel_fills WHERE id=$1", fill).Scan(&meter); err != nil {
		t.Fatal(err)
	}
	for _, url := range []string{
		settingsPath, fleetPath, fleetPath + "/" + carID, fleetPath + "/" + otherID, readingList, readingPath + "/" + meter,
		fillList, fillPath + "/" + fill, mediaPath + "/" + file, mediaPath + "/" + file + "/content", attachmentList, attachmentPath + "/" + link,
	} {
		request(t, h, 200, "GET", url, viewer, "", "")
	}

	// Exercise a live token on both sides of a role change. Its old key
	// must pass authorization again, including when replaying a receipt.
	url := fillPath + "/" + fill
	tag := request(t, h, 200, "GET", url, viewer, "", "").Header().Get("ETag")
	request(t, h, 403, "PUT", url, viewer, tag, minimalFill+"}")
	if _, err := db.Exec(ctx, "UPDATE users SET role='admin' WHERE username='tech'"); err != nil {
		t.Fatal(err)
	}
	request(t, h, 204, "PUT", url, viewer, tag, minimalFill+"}")
	if _, err := db.Exec(ctx, "UPDATE users SET role='viewer' WHERE username='editor'"); err != nil {
		t.Fatal(err)
	}
	request(t, h, 403, "POST", fillPath, member, fillKey, purchase)
	request(t, h, 200, "GET", url, member, "", "")
}
