package api

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"strings"
	"testing"
)

func thumbnailPNG(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 32, 32))); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestVehicleAppearance(t *testing.T) {
	t.Parallel()
	h, db, member, viewer := historyFixture(t)
	if _, err := db.Exec(t.Context(), "UPDATE users SET role='viewer' WHERE username='editor'"); err != nil {
		t.Fatal(err)
	}
	const initial = `{"display_name":"Icon","notes":"private","display_color":"#00a7cc"}`
	mixed := strings.Replace(initial, "#00a7cc", "#00a7CC", 1)
	id := createdID(t, h, fleetPath, member, testKey, mixed)
	if createdID(t, h, fleetPath, member, testKey, initial) != id {
		t.Fatal("color case changed the receipt on retry")
	}
	request(t, h, 409, "POST", fleetPath, member, testKey, strings.Replace(initial, "#00a7cc", "#112233", 1))
	path := fleetPath + "/" + id
	first := request(t, h, 200, "GET", path, viewer, "", "")
	if strings.TrimSpace(first.Body.String()) != initial {
		t.Fatal("creation did not return a lowercase display color")
	}
	tag := first.Header().Get("ETag")
	request(t, h, 204, "PUT", path, member, tag, mixed)
	if workTag(t, h, path, viewer) != tag {
		t.Fatal("changing only the color case changed the profile ETag")
	}
	data := thumbnailPNG(t)
	file := sendFile(t, h, 201, member, fillKey, "file", data)
	link := createdID(t, h, attachmentPath, member, nextKey, `{"media_id":"`+file+`","vehicle_id":"`+id+`"}`)
	edit := strings.TrimSuffix(initial, "}") + `,"thumbnail_attachment_id":"` + link + `"}`
	request(t, h, 403, "PUT", path, viewer, tag, edit)
	request(t, h, 204, "PUT", path, member, tag, strings.Replace(edit, "#00a7cc", "#00A7CC", 1))
	request(t, h, 412, "PUT", path, member, tag, initial)
	current := request(t, h, 200, "GET", path, viewer, "", "")
	if strings.TrimSpace(current.Body.String()) != edit {
		t.Fatal("thumbnail selection did not round trip")
	}
	var ok bool
	err := db.QueryRow(t.Context(), `SELECT display_color='#00a7cc' AND thumbnail_attachment_id=$2
		FROM vehicles WHERE id=$1`, id, link).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("wrong profile columns: %v", err)
	}

	fleet := request(t, h, 200, "GET", fleetPath, viewer, "", "")
	var list fleetResponse
	if err := json.Unmarshal(fleet.Body.Bytes(), &list); err != nil || len(list.Vehicles) != 2 ||
		strings.Contains(fleet.Body.String(), "private") {
		t.Fatal("expected two fleet summaries without private fields")
	}
	v := list.Vehicles[0]
	if v.ID.String() != id || v.DisplayColor == nil || *v.DisplayColor != "#00a7cc" ||
		v.ThumbnailAttachmentID == nil || v.ThumbnailAttachmentID.String() != link ||
		v.ThumbnailMediaID == nil || v.ThumbnailMediaID.String() != file {
		t.Fatal("missing thumbnail or color in fleet")
	}
	download := mediaPath + "/" + v.ThumbnailMediaID.String() + "/content"
	if request(t, h, 200, "GET", download, viewer, "", "").Body.String() != data {
		t.Fatal("fleet thumbnail did not resolve to the original bytes")
	}

	// A color edit keeps the image. Clearing the thumbnail keeps its evidence.
	colorless := strings.Replace(edit, `"#00a7cc"`, "null", 1)
	request(t, h, 204, "PUT", path, member, current.Header().Get("ETag"), colorless)
	updated := request(t, h, 200, "GET", path, viewer, "", "")
	if strings.Contains(updated.Body.String(), "display_color") || !strings.Contains(updated.Body.String(), link) {
		t.Fatal("clearing the color affected the thumbnail")
	}
	request(t, h, 204, "PUT", path, member, updated.Header().Get("ETag"), initial)
	request(t, h, 200, "GET", attachmentPath+"/"+link, viewer, "", "")
	if strings.Contains(request(t, h, 200, "GET", fleetPath, viewer, "", "").Body.String(), "thumbnail") {
		t.Fatal("omitted thumbnail still visible")
	}
}

func TestThumbnailSelection(t *testing.T) {
	t.Parallel()
	h, _, member, admin := adminFixture(t)
	path := fleetPath + "/" + carID
	tag := func(url string) string { return workTag(t, h, url, member) }
	attach := func(key int, file, target string) string {
		t.Helper()
		return createdID(t, h, attachmentPath, member, workKey(key), `{"media_id":"`+file+`",`+target+`}`)
	}
	const vehicle = `"vehicle_id":"` + carID + `"`
	file := sendFile(t, h, 201, member, testKey, "file", thumbnailPNG(t))
	wrong := attach(10, file, `"vehicle_id":"`+otherID+`"`)
	reading := createdID(t, h, readingPath, member, fillKey, standalone)
	indirect := attach(11, file, `"odometer_reading_id":"`+reading+`"`)
	text := sendFile(t, h, 201, member, nextKey, "file", "private", "content_type", "image/png")
	invalid := attach(12, text, vehicle)
	large := sendFile(t, h, 201, member, workKey(13), "file", thumbnailPNG(t)+strings.Repeat("x", 2<<20))
	oversize := attach(14, large, vehicle)
	profile := func(link string) string {
		return `{"display_name":"Car","retired_on":"2026-02-01","display_color":"#345678","thumbnail_attachment_id":"` + link + `"}`
	}
	first := tag(path)
	for _, link := range []string{file, wrong, indirect, invalid, oversize} {
		request(t, h, 422, "PUT", path, member, first, profile(link))
	}
	if tag(path) != first {
		t.Fatal("invalid selection changed the profile")
	}
	for i, target := range []string{attachmentPath, mediaPath} {
		link := attach(15+i, file, vehicle)
		request(t, h, 204, "PUT", path, member, tag(path), profile(link))
		version := tag(path)
		url := attachmentPath + "/" + link
		if target == mediaPath {
			url = mediaPath + "/" + file
		}
		request(t, h, 204, "DELETE", url, admin, tag(url), "")
		for _, read := range []string{path, fleetPath + "?status=retired"} {
			body := request(t, h, 200, "GET", read, member, "", "").Body.String()
			if strings.Contains(body, "thumbnail") || !strings.Contains(body, `"display_color":"#345678"`) {
				t.Fatalf("withdrawal left a broken icon or hid the color in %s", read)
			}
		}
		request(t, h, 412, "PUT", path, member, version, profile(link))
		request(t, h, 422, "PUT", path, member, tag(path), profile(link))
	}
}
