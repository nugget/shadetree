package api

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/site"
)

const (
	settingsPath = "/api/v1/site/settings"
	imagePath    = "/api/v1/site/assets/"
	identityPath = "/api/v1/site"
)

func TestSiteSettings(t *testing.T) {
	t.Parallel()
	h, owner, member, admin := adminFixture(t)
	read := func() *httptest.ResponseRecorder {
		t.Helper()
		return request(t, h, 200, "GET", settingsPath, member, "", "")
	}
	getPublic := func() publicIdentity {
		t.Helper()
		rec := request(t, h, 200, "GET", identityPath, "", "", "")
		var v publicIdentity
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || len(fields(t, rec.Body.Bytes())) != 7 || strings.Contains(rec.Body.String(), "private") {
			t.Fatalf("unexpected public identity: %v", err)
		}
		return v
	}
	if got := getPublic(); got.Name != "Shadetree" || got.ShortName != got.Name || got.AccentColor != "#1f4a38" || got.LogoURL != imagePath+"logo" {
		t.Fatal("missing installation defaults")
	}
	request(t, h, 401, "GET", settingsPath, "", "", "")
	request(t, h, 400, "GET", identityPath+"?contact=yes", "", "", "")
	request(t, h, 428, "PATCH", settingsPath, admin, "", "{}")
	initial := read()
	version := initial.Header().Get("ETag")
	if version == "" || strings.TrimSpace(initial.Body.String()) != "{}" {
		t.Fatal("expected no overrides")
	}
	for _, body := range []string{`null`, `{"name":"x","name":"y"}`, `{"role":"admin"}`, `{"registration_warning_days":1.5}`} {
		request(t, h, 400, "PATCH", settingsPath, admin, version, body)
	}
	for _, body := range []string{
		`{"name":"  "}`, `{"short_name":"x\nX"}`, `{"accent_color":"red"}`,
		`{"url":"javascript:alert(1)"}`, `{"url":"https://private:pw@example.test/"}`,
		`{"email":"private"}`, `{"registration_warning_days":-1}`,
		`{"time_zone":"Local"}`, `{"time_zone":"+01:00"}`,
	} {
		request(t, h, 422, "PATCH", settingsPath, admin, version, body)
	}
	const patch = `{"name":"Test & Co","short_name":"TC","accent_color":"#F0CC12",
		"address_line_1":"private","address_line_2":"Suite 2","city":"Example",
		"region":"North","postal_code":"00123","country":"Example","phone":"+1 555 0100",
		"email":"private@example.test","url":"https://private.example.test",
		"time_zone":"America/Chicago","registration_warning_days":0}`
	request(t, h, 204, "PATCH", settingsPath, admin, version, patch)
	request(t, h, 412, "PATCH", settingsPath, admin, version, `{"phone":null}`)
	saved := read()
	var got, want site.Settings
	if json.Unmarshal(saved.Body.Bytes(), &got) != nil || json.Unmarshal([]byte(strings.Replace(patch, "#F0CC12", "#f0cc12", 1)), &want) != nil || !reflect.DeepEqual(got, want) {
		t.Fatal("incomplete saved settings")
	}
	if got := getPublic(); got.Name != "Test & Co" || got.ShortName != "TC" || got.AccentColor != "#f0cc12" {
		t.Fatal("missing saved identity")
	}
	request(t, h, 204, "PATCH", settingsPath, admin, saved.Header().Get("ETag"), `{"short_name":null,"phone":null,"time_zone":"UTC"}`)
	partial := read()
	values := fields(t, partial.Body.Bytes())
	if len(values) != 12 || values["phone"] != nil || values["short_name"] != nil || string(values["time_zone"]) != `"UTC"` || string(values["registration_warning_days"]) != "0" || getPublic().ShortName != "Test & Co" {
		t.Fatal("patch lost or failed to reset fields")
	}
	var stamped bool
	if err := owner.QueryRow(t.Context(), `SELECT changed_by=(SELECT id FROM users WHERE username='editor') AND added_by IS NULL FROM site_settings`).Scan(&stamped); err != nil || !stamped {
		t.Fatalf("missing attribution: %v", err)
	}
	request(t, h, 204, "PATCH", settingsPath, admin, partial.Header().Get("ETag"), `{"name":null,"accent_color":null}`)
	if got := getPublic(); got.Name != "Shadetree" || got.AccentColor != "#1f4a38" {
		t.Fatal("defaults were not restored")
	}
}

func TestSiteEditConflict(t *testing.T) {
	t.Parallel()
	h, _, _, admin := adminFixture(t)
	tag := request(t, h, 200, "GET", settingsPath, admin, "", "").Header().Get("ETag")
	r := httptest.NewRequestWithContext(t.Context(), "PATCH", settingsPath, strings.NewReader(`{"name":"Late edit"}`))
	r.Header.Set("Authorization", "Bearer "+admin)
	r.Header.Set("If-Match", tag)
	r.Header.Set("Content-Type", "application/json")
	example := readReference(t).Paths["/site/settings"]["patch"].RequestBody.Content["application/json"].Example
	r.Body = &beforeRead{r.Body, func() { request(t, h, 204, "PATCH", settingsPath, admin, tag, string(example)) }}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	saved := request(t, h, 200, "GET", settingsPath, admin, "", "")
	if rec.Code != 412 || !strings.Contains(saved.Body.String(), "Orchard Motor Works") {
		t.Fatalf("concurrent edit returned %d or overwrote the workshop", rec.Code)
	}
}

func TestSitePasskeys(t *testing.T) {
	t.Parallel()
	b, owner, link := webFixture(t)
	if _, err := owner.Exec(t.Context(), "UPDATE users SET role='admin' WHERE username='reader'"); err != nil {
		t.Fatal(err)
	}
	first := b.begin(t, enroll, link)
	if first.PublicKey.RP.Name != site.DefaultName || first.PublicKey.RP.ID != testHost {
		t.Fatal("missing default RP")
	}
	key := generatePasskey(t)
	b.finish(t, enroll, first, key, 200)
	rec := httptest.NewRecorder()
	b.h.ServeHTTP(rec, b.request(t, "GET", "/site/settings", nil))
	const name = `Example </title><script>alert(1)</script>`
	r := b.request(t, "PATCH", "/site/settings", map[string]string{"name": name, "short_name": "Shop", "accent_color": "#ffffee", "phone": "private", "url": "https://elsewhere.example"})
	r.Header.Set("If-Match", rec.Header().Get("ETag"))
	b.send(t, r, 204)
	for _, path := range []string{"/", "/api/v1/auth/"} {
		page := request(t, b.h, 200, "GET", path, "", "", "").Body.String()
		for _, text := range []string{"Example &lt;/title&gt;", `content="Shop"`, "--accent: #ffffee", "color: black", imagePath + "favicon", imagePath + "app-icon", imagePath + "logo"} {
			if !strings.Contains(page, text) {
				t.Errorf("%s missing safe branding %q", path, text)
			}
		}
		if strings.Contains(page, name) || strings.Contains(page, "private") || strings.Contains(page, "elsewhere.example") || strings.Contains(page, "ZgotmplZ") {
			t.Fatalf("unsafe or private site settings at %s", path)
		}
	}
	next := b.begin(t, enroll, "")
	if next.PublicKey.RP.Name != name || next.PublicKey.RP.ID != testHost || next.PublicKey.User.ID != first.PublicKey.User.ID {
		t.Fatal("rename changed credentials or missed the new display name")
	}
	b.finish(t, enroll, next, generatePasskey(t), 200)
	b.call(t, 204, "POST", "/auth/logout", nil)
	b.login(t, key)
	b.call(t, 200, "GET", "/site/settings", nil)
}

func TestPublicArtwork(t *testing.T) {
	t.Parallel()
	h, owner, member, admin := adminFixture(t)
	read := func(kind string) *httptest.ResponseRecorder {
		t.Helper()
		rec := request(t, h, 200, "GET", imagePath+kind, "", "", "")
		if rec.Header().Get("Content-Type") != "image/png" || rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("ETag") == "" {
			t.Fatal("missing image headers")
		}
		return rec
	}
	for _, a := range []site.Asset{site.Logo, site.Logomark, site.Favicon, site.AppIcon} {
		rec := read(string(a))
		if !bytes.Equal(rec.Body.Bytes(), a.Default()) {
			t.Fatal("unexpected default")
		}
		if _, err := png.Decode(rec.Body); err != nil {
			t.Fatal(err)
		}
	}
	request(t, h, 404, "GET", imagePath+"media", "", "", "")
	put := func(status int, kind, token, version, typ string, data []byte, before func()) {
		t.Helper()
		r := httptest.NewRequestWithContext(t.Context(), "PUT", imagePath+kind, bytes.NewReader(data))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("If-Match", version)
		r.Header.Set("Content-Type", typ)
		if before != nil {
			r.Body = &beforeRead{r.Body, before}
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("image %s returned %d, want %d", kind, w.Code, status)
		}
	}
	tag := func(kind string) string { return read(kind).Header().Get("ETag") }
	logoTag, markTag := tag("logo"), tag("logomark")
	const typ = "image/png"
	square := []byte(thumbnailPNG(t))
	var wide bytes.Buffer
	if err := png.Encode(&wide, image.NewRGBA(image.Rect(0, 0, 4, 2))); err != nil {
		t.Fatal(err)
	}
	put(403, "logo", member, logoTag, typ, square, func() { t.Fatal("unauthorized upload read") })
	put(415, "logo", admin, logoTag, "image/svg+xml", square, nil)
	put(422, "logo", admin, logoTag, typ, []byte("<svg/>"), nil)
	put(422, "logo", admin, logoTag, typ, square[:len(square)-5], nil)
	put(413, "logo", admin, logoTag, typ, make([]byte, site.MaxImageBytes+1), nil)
	put(422, "logomark", admin, markTag, typ, wide.Bytes(), nil)
	put(204, "logomark", admin, markTag, typ, append(square, []byte("private")...), nil)
	mark := read("logomark").Body.Bytes()
	if bytes.Contains(mark, []byte("private")) || bytes.Equal(mark, site.Logomark.Default()) {
		t.Fatal("unexpected published image")
	}
	for _, kind := range []string{"logo", "app-icon", "favicon"} {
		if !bytes.Equal(read(kind).Body.Bytes(), mark) {
			t.Fatalf("%s did not inherit the mark", kind)
		}
	}
	// An explicit icon overrides inheritance even if the bytes match.
	inherited := tag("app-icon")
	put(204, "app-icon", admin, inherited, typ, mark, nil)
	if tag("app-icon") == inherited || !bytes.Equal(read("app-icon").Body.Bytes(), mark) {
		t.Fatal("an explicit copy must have its own version")
	}
	put(204, "favicon", admin, tag("favicon"), typ, site.Favicon.Default(), nil)
	if bytes.Equal(read("favicon").Body.Bytes(), mark) {
		t.Fatal("an explicit favicon must win over the app icon")
	}
	request(t, h, 204, "DELETE", imagePath+"favicon", admin, tag("favicon"), "")
	request(t, h, 204, "DELETE", imagePath+"app-icon", admin, tag("app-icon"), "")
	put(412, "logo", admin, logoTag, typ, wide.Bytes(), nil)
	put(204, "logo", admin, tag("logo"), typ, wide.Bytes(), nil)
	request(t, h, 412, "DELETE", imagePath+"logomark", admin, markTag, "")
	request(t, h, 204, "DELETE", imagePath+"logomark", admin, tag("logomark"), "")
	if !bytes.Equal(read("favicon").Body.Bytes(), site.Favicon.Default()) || bytes.Equal(read("logo").Body.Bytes(), site.Logo.Default()) {
		t.Fatal("incorrect image reset")
	}
	r := httptest.NewRequestWithContext(t.Context(), "GET", imagePath+"logo", nil)
	r.Header.Set("If-None-Match", tag("logo"))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 304 {
		t.Fatal("expected cache revalidation")
	}
	before := tag("logo")
	put(403, "logo", admin, before, typ, square, func() {
		if _, err := owner.Exec(t.Context(), "UPDATE users SET role='member' WHERE username='editor'"); err != nil {
			t.Fatal(err)
		}
	})
	if tag("logo") != before {
		t.Fatal("unauthorized image update")
	}
}
