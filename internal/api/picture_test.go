package api

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/auth"
	"github.com/nugget/shadetree/internal/site"
)

func putPNG(t *testing.T, h http.Handler, status int, path, token, tag, typ string, data []byte, before func()) {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), "PUT", path, bytes.NewReader(data))
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", typ)
	if tag != "" {
		r.Header.Set("If-Match", tag)
	}
	if before != nil {
		r.Body = &beforeRead{r.Body, before}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("PUT %s returned %d, want %d", path, w.Code, status)
	}
}

func ownPicture(t *testing.T, h http.Handler, token string) string {
	t.Helper()
	var me accountResponse
	if err := json.Unmarshal(request(t, h, 200, "GET", mePath, token, "", "").Body.Bytes(), &me); err != nil {
		t.Fatal(err)
	}
	return "/api/v1/users/" + me.ID.String() + "/picture"
}

func TestProfilePicture(t *testing.T) {
	t.Parallel()
	h, db, viewer, admin := adminFixture(t)
	var id string
	if err := db.QueryRow(t.Context(), "UPDATE users SET role='viewer' WHERE username='tech' RETURNING id::text").Scan(&id); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/users/" + id + "/picture"
	adminPath := usersPath + "/" + id
	otherPath := ownPicture(t, h, admin)
	empty := func(path, token string) string {
		t.Helper()
		r := request(t, h, 204, "GET", path, token, "", "")
		tag := r.Header().Get("ETag")
		if tag == "" || r.Body.Len() != 0 || r.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("missing empty picture version or unexpected body")
		}
		return tag
	}
	initial, other := empty(path, viewer), empty(otherPath, admin)
	if initial == other {
		t.Fatal("empty versions must be account-specific")
	}
	prefs := workTag(t, h, preferencesPath, viewer)
	request(t, h, 204, "GET", path, admin, "", "")
	request(t, h, 404, "GET", "/api/v1/users/"+carID+"/picture", viewer, "", "")
	request(t, h, 400, "GET", "/api/v1/users/invalid/picture", viewer, "", "")
	request(t, h, 400, "GET", path+"?id="+id, admin, "", "")
	request(t, h, 400, "DELETE", path, admin, other, "{}")
	square := []byte(thumbnailPNG(t))
	const typ = "image/png"
	putPNG(t, h, 412, path, viewer, other, typ, square, nil)
	putPNG(t, h, 204, path, viewer, initial, typ, append(square, []byte("private")...), nil)
	saved := request(t, h, 200, "GET", path, viewer, "", "")
	tag := saved.Header().Get("ETag")
	if tag == "" || tag == initial || !bytes.Equal(saved.Body.Bytes(), square) {
		t.Fatal("expected a new version and only re-encoded pixels")
	}
	var stamped bool
	err := db.QueryRow(t.Context(), `SELECT changed_by=id AND profile_picture=$1 AND NOT EXISTS (SELECT FROM media)
		FROM users WHERE username='tech'`, square).Scan(&stamped)
	if err != nil || !stamped || workTag(t, h, preferencesPath, viewer) != prefs || empty(otherPath, admin) != other {
		t.Fatalf("incorrect attribution or unrelated changes: %v", err)
	}
	for _, check := range []struct{ route, token string }{
		{mePath, viewer}, {adminPath, admin}, {usersPath, admin}, {crewPath, viewer},
	} {
		result := request(t, h, 200, "GET", check.route, check.token, "", "")
		if !strings.Contains(result.Body.String(), `"picture_url":"`+path+`"`) {
			t.Errorf("picture URL missing from %s", check.route)
		}
	}
	request(t, h, 401, "GET", path, "", "", "")
	request(t, h, 404, "GET", mePath+"/picture", viewer, "", "")
	request(t, h, 404, "GET", adminPath+"/picture", admin, "", "")
	request(t, h, 404, "GET", imagePath+"profile_picture", "", "", "")
	request(t, h, 403, "DELETE", otherPath, viewer, other, "")
	putPNG(t, h, 403, otherPath, viewer, other, typ, square, func() { t.Fatal("read another user's upload") })
	for _, token := range []string{viewer, admin} {
		r := request(t, h, 200, "GET", path, token, "", "")
		if !bytes.Equal(r.Body.Bytes(), square) || r.Header().Get("ETag") != tag || r.Header().Get("Cache-Control") != "no-store" ||
			r.Header().Get("Content-Type") != typ || r.Header().Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(r.Header().Get("Content-Security-Policy"), "sandbox") {
			t.Fatal("wrong picture or unsafe response headers")
		}
	}
	conditional := httptest.NewRequestWithContext(t.Context(), "GET", path, nil)
	conditional.Header.Set("Authorization", "Bearer "+admin)
	conditional.Header.Set("If-None-Match", tag)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, conditional)
	if w.Code != 304 || w.Body.Len() != 0 {
		t.Fatal("unchanged picture should revalidate")
	}
	putPNG(t, h, 412, path, viewer, initial, typ, site.Favicon.Default(), nil)
	request(t, h, 412, "DELETE", otherPath, admin, tag, "")
	putPNG(t, h, 204, path, viewer, tag, typ, site.Favicon.Default(), nil)
	current := workTag(t, h, path, viewer)
	request(t, h, 412, "DELETE", path, viewer, tag, "")
	request(t, h, 204, "DELETE", path, viewer, current, "")
	request(t, h, 204, "GET", path, admin, "", "")
	if empty(path, viewer) != initial || strings.Contains(request(t, h, 200, "GET", mePath, viewer, "", "").Body.String(), "picture_url") {
		t.Fatal("deletion did not clear the picture")
	}
}

func TestPictureUploadValidation(t *testing.T) {
	t.Parallel()
	h, _, member, _ := historyFixture(t)
	path := ownPicture(t, h, member)
	initial := request(t, h, 204, "GET", path, member, "", "").Header().Get("ETag")
	const typ = "image/png"
	square := []byte(thumbnailPNG(t))
	var wide bytes.Buffer
	if err := png.Encode(&wide, image.NewGray(image.Rect(0, 0, 2, 1))); err != nil {
		t.Fatal(err)
	}
	before := func() { t.Fatal("read unauthorized or unconditioned body") }
	putPNG(t, h, 401, path, "invalid", initial, typ, square, before)
	putPNG(t, h, 428, path, member, "", typ, square, before)
	putPNG(t, h, 400, path, member, "*", typ, square, before)
	for _, tc := range []struct {
		status      int
		contentType string
		data        []byte
	}{
		{400, typ, nil},
		{415, "image/jpeg", square},
		{422, typ, []byte("private")},
		{422, typ, wide.Bytes()},
		{422, typ, square[:len(square)-5]},
		{413, typ, make([]byte, site.MaxImageBytes+1)},
	} {
		putPNG(t, h, tc.status, path, member, initial, tc.contentType, tc.data, nil)
	}
	// Another upload finishes while the first client is sending its body.
	putPNG(t, h, 412, path, member, initial, typ, site.Favicon.Default(), func() {
		putPNG(t, h, 204, path, member, initial, typ, square, nil)
	})
	if got := request(t, h, 200, "GET", path, member, "", ""); !bytes.Equal(got.Body.Bytes(), square) {
		t.Fatal("late upload overwrote the winner")
	}
}

func TestDisabledProfilePicture(t *testing.T) {
	t.Parallel()
	h, _, member, admin := adminFixture(t)
	picture := ownPicture(t, h, member)
	tag := request(t, h, 204, "GET", picture, member, "", "").Header().Get("ETag")
	putPNG(t, h, 204, picture, member, tag, "image/png", []byte(thumbnailPNG(t)), nil)
	var me accountResponse
	if err := json.Unmarshal(request(t, h, 200, "GET", mePath, member, "", "").Body.Bytes(), &me); err != nil {
		t.Fatal(err)
	}
	path := usersPath + "/" + me.ID.String()
	_, profileTag := readAdminUser(t, h, admin, path)
	request(t, h, 400, "PUT", path, admin, profileTag, `{"username":"tech","role":"member","picture_url":"/example"}`)
	request(t, h, 204, "PUT", path, admin, profileTag, `{"username":"tech","role":"member","display_name":"Example"}`)
	request(t, h, 200, "GET", me.PictureURL, admin, "", "")
	request(t, h, 204, "DELETE", path, admin, workTag(t, h, path, admin), "")
	request(t, h, 404, "GET", me.PictureURL, admin, "", "")
	request(t, h, 401, "GET", picture, member, "", "")
	request(t, h, 404, "DELETE", picture, admin, tag, "")
	putPNG(t, h, 404, picture, admin, tag, "image/png", site.Favicon.Default(), nil)
	user, version := readAdminUser(t, h, admin, path)
	if user.PictureURL != "" || strings.Contains(request(t, h, 200, "GET", crewPath, admin, "", "").Body.String(), "picture_url") {
		t.Fatal("disabled account still advertises its picture")
	}
	request(t, h, 204, "POST", path+"/enable", admin, version, "")
	request(t, h, 200, "GET", me.PictureURL, admin, "", "")
}

func TestBrowserProfilePicture(t *testing.T) {
	t.Parallel()
	b, _, link := webFixture(t)
	key := b.register(t, link)
	var me accountResponse
	if err := json.Unmarshal(b.call(t, 200, "GET", "/me", nil), &me); err != nil {
		t.Fatal(err)
	}
	path := "/users/" + me.ID.String() + "/picture"
	w := httptest.NewRecorder()
	b.h.ServeHTTP(w, b.request(t, "GET", path, nil))
	tag := w.Header().Get("ETag")
	data := thumbnailPNG(t)
	upload := func() *http.Request {
		r := b.request(t, "PUT", path, nil)
		r.Header.Set("If-Match", tag)
		r.Header.Set("Content-Type", "image/png")
		r.Body = io.NopCloser(strings.NewReader(data))
		r.ContentLength = int64(len(data))
		return r
	}
	r := upload()
	r.Header.Del(auth.SessionHeader)
	b.send(t, r, 401)
	r = upload()
	r.Body = &beforeRead{r.Body, func() { b.call(t, 204, "POST", "/auth/logout", nil) }}
	b.send(t, r, 401)
	b.login(t, key)
	b.call(t, 204, "GET", path, nil)
	b.send(t, upload(), 204)
	if string(b.call(t, 200, "GET", path, nil)) != data {
		t.Fatal("browser picture did not round trip")
	}
}

func TestAdminPicture(t *testing.T) {
	t.Parallel()
	h, db, member, admin := adminFixture(t)
	target := listUsers(t, h, admin)[1]
	userPath := usersPath + "/" + target.ID.String()
	path := ownPicture(t, h, member)
	other := ownPicture(t, h, admin)
	empty := request(t, h, 204, "GET", path, admin, "", "")
	tag := empty.Header().Get("ETag")
	if tag == "" || tag != request(t, h, 204, "GET", path, member, "", "").Header().Get("ETag") ||
		empty.Body.Len() != 0 || empty.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("expected the target's empty picture version")
	}
	const typ = "image/png"
	square := []byte(thumbnailPNG(t))
	before := func() { t.Fatal("read unauthorized or invalid upload") }
	putPNG(t, h, 403, other, member, tag, typ, square, before)
	request(t, h, 403, "DELETE", other, member, "", "")
	putPNG(t, h, 428, path, admin, "", typ, square, before)
	putPNG(t, h, 400, "/api/v1/users/invalid/picture", admin, tag, typ, square, before)
	putPNG(t, h, 404, "/api/v1/users/"+carID+"/picture", admin, tag, typ, square, nil)
	putPNG(t, h, 422, path, admin, tag, typ, []byte("invalid"), nil)
	request(t, h, 428, "DELETE", path, admin, "", "")
	request(t, h, 404, "GET", "/api/v1/users/"+carID+"/picture", admin, "", "")
	_, accountTag := readAdminUser(t, h, admin, userPath)
	putPNG(t, h, 412, path, admin, accountTag, typ, square, nil)
	putPNG(t, h, 204, path, admin, tag, typ, append(square, []byte("private")...), nil)
	updated, current := readAdminUser(t, h, admin, userPath)
	if updated.PictureURL == "" || current == accountTag || updated.Profile != target.Profile {
		t.Fatal("expected only the picture path and account version to change")
	}
	var stamped bool
	err := db.QueryRow(t.Context(), `SELECT changed_by=(SELECT id FROM users WHERE username='editor')
		FROM users WHERE username='tech'`).Scan(&stamped)
	if err != nil || !stamped {
		t.Fatalf("missing administrator attribution: %v", err)
	}
	request(t, h, 204, "GET", other, admin, "", "")
	saved := request(t, h, 200, "GET", path, admin, "", "")
	version := saved.Header().Get("ETag")
	if !bytes.Equal(saved.Body.Bytes(), square) || version != workTag(t, h, path, member) {
		t.Fatal("wrong pixels or different versions for user and administrator")
	}
	// A user can replace the image while an administrator is uploading.
	putPNG(t, h, 412, path, admin, version, typ, square, func() {
		putPNG(t, h, 204, path, member, version, typ, site.Favicon.Default(), nil)
	})
	request(t, h, 412, "DELETE", path, admin, version, "")
	request(t, h, 204, "DELETE", path, admin, workTag(t, h, path, admin), "")
	request(t, h, 204, "GET", path, member, "", "")
}

func TestAdminPictureAccessChanges(t *testing.T) {
	t.Parallel()
	h, db, member, admin := adminFixture(t)
	path := ownPicture(t, h, member)
	tag := request(t, h, 204, "GET", path, admin, "", "").Header().Get("ETag")
	putPNG(t, h, 403, path, admin, tag, "image/png", []byte(thumbnailPNG(t)), func() {
		if _, err := db.Exec(t.Context(), "UPDATE users SET role='member' WHERE username='editor'"); err != nil {
			t.Fatal(err)
		}
	})
	request(t, h, 204, "GET", path, member, "", "")
}
