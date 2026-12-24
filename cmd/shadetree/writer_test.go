package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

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
	editor, issued := provision(t, a.AppURL, "editor", true)
	endpoint, _ := startServer(t, "start", a.AppURL, issued.Token)
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{}}
	t.Cleanup(client.CloseIdleConnections)
	send := func(method, path, body, version string, status int) (http.Header, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+issued.Token)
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
	if err := db.QueryRow(ctx, `SELECT added_by = $2 AND changed_by = $2
		FROM vehicles WHERE id=$1`, result.ID, editor).Scan(&attributed); err != nil || !attributed {
		t.Fatalf("missing attribution after automatic upgrade: %v", err)
	}
}

// Observe a real lock wait, so a quick machine cannot finish the edit
// before shutdown and a slow one cannot cancel it during authentication.
func stopOnLock(ctx context.Context, db *pgxpool.Pool, pid uint32, stop context.CancelFunc) error {
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		var blocked bool
		err := db.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_stat_activity
            WHERE datname=current_database() AND $1=ANY(pg_blocking_pids(pid)))`, pid).Scan(&blocked)
		if err != nil {
			return err
		}
		if blocked {
			stop()
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

func TestShutdownDuringVehicleEdit(t *testing.T) {
	t.Parallel()
	a := dbtest.NewArchive(t)
	endpoint, shutdown := startServer(t, "start", a.AppURL, "")
	_, issued := provision(t, a.AppURL, "editor", false)
	db := dbtest.OpenPool(t, a.OwnerURL)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var id pgtype.UUID
	if err := db.QueryRow(ctx, "INSERT INTO vehicles(display_name) VALUES ('Original') RETURNING id").Scan(&id); err != nil {
		t.Fatal(err)
	}
	_, version, err := store.VehicleProfile(ctx, db, id)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(ctx, "PUT", endpoint+"/"+id.String(), strings.NewReader(`{"display_name":"Changed"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+issued.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("If-Match", `"`+version+`"`)
	interruptEdit(t, db, id, req, shutdown)
	if _, current, err := store.VehicleProfile(ctx, db, id); err != nil || current != version {
		t.Fatalf("interrupted edit changed the vehicle: %v", err)
	}
}

func interruptEdit(t *testing.T, db *pgxpool.Pool, id pgtype.UUID, req *http.Request, shutdown context.CancelFunc) {
	t.Helper()
	ctx := req.Context()
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := tx.Rollback(t.Context()); err != nil {
			t.Error(err)
		}
	}()
	if _, err := tx.Exec(ctx, "SELECT id FROM vehicles WHERE id=$1 FOR UPDATE", id); err != nil {
		t.Fatal(err)
	}
	pid := tx.Conn().PgConn().PID()
	wait, finish := context.WithCancel(ctx)
	defer finish()
	done := make(chan error, 1)
	go func() { done <- stopOnLock(wait, db, pid, shutdown) }()
	client := &http.Client{Transport: &http.Transport{}}
	defer client.CloseIdleConnections()
	res, err := client.Do(req)
	finish()
	lockErr := <-done
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(res.Body)
	if closeErr := res.Body.Close(); closeErr != nil {
		t.Error(closeErr)
	}
	if lockErr != nil {
		t.Fatalf("did not interrupt a blocked edit: %v", lockErr)
	}
	if err != nil || res.StatusCode != http.StatusServiceUnavailable || strings.TrimSpace(string(body)) != `{"error":"Service Unavailable"}` {
		t.Fatalf("interrupted edit returned %d, want 503 with a generic error: %v", res.StatusCode, err)
	}
}
