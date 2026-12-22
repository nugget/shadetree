package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/store"
)

func TestAutomaticStartupAndVehicleWrites(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	// Reopen the archive with the same login after a clean shutdown.
	t.Run("initialize", func(t *testing.T) {
		startServer(t, "start", a.AppURL, "")
	})
	db := dbtest.OpenPool(t, a.OwnerURL)
	if _, err := db.Exec(ctx, "INSERT INTO users(username,is_admin) VALUES ('editor',true)"); err != nil {
		t.Fatal(err)
	}
	_, token, err := store.IssueToken(ctx, dbtest.OpenPool(t, a.AppURL), "editor", "example", nil)
	if err != nil {
		t.Fatal(err)
	}
	endpoint := startServer(t, "start", a.AppURL, token)
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{}}
	t.Cleanup(client.CloseIdleConnections)
	send := func(method, path, body, version string, status int) (http.Header, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if method == "POST" {
			req.Header.Set("Idempotency-Key", "00000000-0000-0000-0000-000000000001")
		}
		if version != "" {
			req.Header.Set("If-Match", version)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(res.Body)
		if closeErr := res.Body.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if err != nil || res.StatusCode != status {
			t.Fatalf("%s returned %d, want %d: %v", method, res.StatusCode, status, err)
		}
		return res.Header, strings.TrimSpace(string(data))
	}
	const v = `{"display_name":"Example","notes":"private"}`
	_, receipt := send("POST", endpoint, v, "", 201)
	if _, replay := send("POST", endpoint, v, "", 201); receipt != replay {
		t.Fatal("receipt changed on retry")
	}
	var result struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(receipt), &result); err != nil || result.ID == "" {
		t.Fatal("missing vehicle ID")
	}
	path := endpoint + "/" + result.ID
	header, body := send("GET", path, "", "", 200)
	if body != v {
		t.Fatal("incomplete profile")
	}
	send("PUT", path, `{"display_name":"Edited","notes":"private"}`, header.Get("ETag"), 204)
	if _, fleet := send("GET", endpoint, "", "", 200); !strings.Contains(fleet, "Edited") || strings.Contains(fleet, "private") {
		t.Fatal("unexpected summary after edit")
	}

	var attributed bool
	if err := db.QueryRow(ctx, `SELECT v.added_by = u.id AND v.changed_by = u.id
		FROM vehicles v CROSS JOIN users u WHERE u.username='editor' AND v.id=$1`, result.ID).Scan(&attributed); err != nil || !attributed {
		t.Fatalf("missing attribution after automatic upgrade: %v", err)
	}
}
