package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/store"
)

func writerRole(t *testing.T, db *pgxpool.Pool, raw string) string {
	t.Helper()
	const profile = `display_name,vehicle_type,make,model,"trim",model_year,vin,manufacturer_serial,
		first_in_service_on,notes,acquired_on,odometer_in_id,retired_on,odometer_out_id,plate,odometer_unit`
	return roleURL(t, db, raw, []string{
		"GRANT SELECT(id,disabled) ON users",
		"GRANT SELECT,INSERT(user_id,request_key,request_hash) ON api_writes",
		"GRANT SELECT,INSERT(id," + profile + "),UPDATE(" + profile + ") ON vehicles",
	})
}

func TestWriterCommand(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	raw := dbtest.NewDatabase(t)
	db := dbtest.OpenPool(t, raw)
	if err := database.Migrate(ctx, db, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "INSERT INTO users(username,is_admin) VALUES ('editor',true)"); err != nil {
		t.Fatal(err)
	}
	_, token, err := store.IssueToken(ctx, db, "editor", "example", nil)
	if err != nil {
		t.Fatal(err)
	}
	read := reader(t, db, raw)
	write := writerRole(t, db, raw)
	endpoint := startServer(t, read, write, token)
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

	other := dbtest.NewDatabase(t)
	otherDB := dbtest.OpenPool(t, other)
	if err := database.Migrate(ctx, otherDB, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, writer, want string }{
		{"owner", raw, "ownership"},
		{"reader", read, "writer role"},
		{"missing grants", roleURL(t, db, raw, nil), "writer role"},
		{"other database", writerRole(t, otherDB, other), "same archive"},
		{"invalid URL", "private", writerURL},
	} {
		t.Run(tc.name, func(t *testing.T) {
			getenv := func(key string) string {
				switch key {
				case readerURL:
					return read
				case writerURL:
					return tc.writer
				case "SHADETREE_LISTEN":
					return "127.0.0.1:0"
				}
				return ""
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			err := runme(ctx, io.Discard, io.Discard, []string{"serve"}, getenv)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected startup refusal for %s: %v", tc.name, err)
			}
		})
	}
}
