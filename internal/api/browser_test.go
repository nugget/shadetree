package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"log/slog"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/passkey"
	"github.com/nugget/shadetree/internal/store"
)

func TestBrowserPages(t *testing.T) {
	t.Parallel()
	b, _, _ := webFixture(t)
	off := New(nil, slog.New(slog.DiscardHandler))
	for _, path := range []string{
		"/", "/api/v1/app/", "/api/v1/app/accounts", "/api/v1/app/settings", "/api/v1/app/vehicle/" + carID,
		"/api/v1/app/session.js", "/api/v1/app/shell.js", "/api/v1/app/vehicle.js", "/api/v1/app/fleet.js",
		"/api/v1/app/accounts.js", "/api/v1/app/settings.js", "/api/v1/app/styles.css",
	} {
		request(t, off, 404, "GET", path, "", "", "")
		if path == "/" {
			if request(t, b.h, 302, "GET", path, "", "", "").Header().Get("Location") != "/api/v1/app/" {
				t.Fatal("missing dashboard redirect")
			}
			continue
		}
		rec := request(t, b.h, 200, "GET", path, "", "", "")
		h := rec.Header()
		if h.Get("Referrer-Policy") != "no-referrer" || !strings.Contains(h.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Fatalf("missing page protections at %s", path)
		}
		if strings.HasSuffix(path, ".js") || strings.HasSuffix(path, ".css") {
			continue
		}
		if h.Get("Cache-Control") != "no-store" || !strings.Contains(rec.Body.String(), "<main hidden>") ||
			strings.Contains(rec.Body.String(), "reader") || strings.Contains(rec.Body.String(), carID) {
			t.Fatalf("unexpected public content at %s", path)
		}
	}
	request(t, b.h, 404, "GET", "/api/v1/app/layout.html", "", "", "")
	request(t, b.h, 400, "GET", "/api/v1/app/?extra=1", "", "", "")
}

// TestBrowserWorkflow runs a virtual passkey against the real HTTPS handler
// and disposable restricted login. The browser only receives synthetic data.
func TestBrowserWorkflow(t *testing.T) {
	if os.Getenv("SHADETREE_TEST_CHROME") == "" {
		t.Skip("use just browser-check to exercise the browser")
	}
	server := httptest.NewUnstartedServer(nil)
	defer server.Close()
	_, port, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	origin := "https://garage.example:" + port
	b, db, _ := browserFixture(t, origin)
	site, err := passkey.New(origin)
	if err != nil {
		t.Fatal(err)
	}
	link, err := store.Provision(t.Context(), db, site, "other", false)
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := store.IssueToken(t.Context(), db, "other", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	const profile = `{"display_name":"Test coupe","model_year":2020,"display_color":"#794de1"}`
	id := createdID(t, b.h, fleetPath, token, testKey, profile)
	file := sendFile(t, b.h, 201, token, fillKey, "file", thumbnailPNG(t))
	attachment := createdID(t, b.h, attachmentPath, token, nextKey, `{"media_id":"`+file+`","vehicle_id":"`+id+`"}`)
	path := fleetPath + "/" + id
	request(t, b.h, 204, "PUT", path, token, workTag(t, b.h, path, token),
		strings.TrimSuffix(profile, "}")+`,"thumbnail_attachment_id":"`+attachment+`"}`)

	server.Config.Handler = b.h
	server.StartTLS()
	pin := sha256.Sum256(server.Certificate().RawSubjectPublicKeyInfo)
	ctx, cancel := context.WithTimeout(t.Context(), 75*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "../../scripts/check-browser.mjs")
	cmd.Stdin = strings.NewReader(link.URL)
	cmd.Env = append(os.Environ(), "TEST_PROFILE="+t.TempDir(), "TEST_CERT="+base64.StdEncoding.EncodeToString(pin[:]))
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("browser workflow failed: %v", err)
	}
	if users := listUsers(t, b.h, token); len(users) != 3 {
		t.Fatal("expected one additional account")
	}
}
