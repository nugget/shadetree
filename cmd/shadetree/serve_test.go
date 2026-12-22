package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database/dbtest"
)

func setting(key, value string) func(string) string {
	return func(name string) string {
		if name == key {
			return value
		}
		return ""
	}
}

func reader(t *testing.T, db *pgxpool.Pool, raw string) string {
	t.Helper()
	return roleURL(t, db, raw, []string{
		"GRANT SELECT(id,is_admin,disabled) ON users",
		"GRANT SELECT(token_hash,user_id,revoked,expires) ON api_tokens",
		`GRANT SELECT(id,display_name,vehicle_type,make,model,"trim",model_year,odometer_unit,deleted,retired_on) ON vehicles`,
	})
}

// Only this disposable database grants privileges to the test role.
func roleURL(t *testing.T, db *pgxpool.Pool, raw string, grants []string) string {
	t.Helper()
	var name string
	if err := db.QueryRow(t.Context(), `SELECT 'test_' || replace(uuidv7()::text,'-','')`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	role := pgx.Identifier{name}.Sanitize()
	if _, err := db.Exec(t.Context(), "CREATE ROLE "+role); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 5*time.Second)
		defer cancel()
		if _, err := db.Exec(ctx, "DROP OWNED BY "+role+"; DROP ROLE "+role); err != nil {
			t.Errorf("remove test role: %v", err)
		}
	})
	statements := []string{
		"GRANT " + role + " TO CURRENT_USER",
		"GRANT USAGE ON SCHEMA public TO " + role,
		"GRANT SELECT(version,name) ON schema_migrations TO " + role,
	}
	for _, grant := range grants {
		statements = append(statements, grant+" TO "+role)
	}
	for _, grant := range statements {
		if _, err := db.Exec(t.Context(), grant); err != nil {
			t.Fatal(err)
		}
	}
	return dbtest.WithSetting(t, raw, "role", name)
}

// Observe the assigned loopback port through runme's injected diagnostics.
type listenerLog struct {
	bytes.Buffer
	ready chan string
}

func (l *listenerLog) Write(p []byte) (int, error) {
	var event struct {
		Address string `json:"address"`
	}
	if err := json.Unmarshal(p, &event); err == nil && event.Address != "" {
		l.ready <- event.Address
	}
	return l.Buffer.Write(p)
}

func startServer(t *testing.T, raw, writer, secret string) string {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	diagnostics := listenerLog{ready: make(chan string, 1)}
	done := make(chan error, 1)
	getenv := func(key string) string {
		switch key {
		case "SHADETREE_LISTEN":
			return "127.0.0.1:0"
		case readerURL:
			return raw
		case writerURL:
			return writer
		default:
			panic("unexpected environment lookup")
		}
	}
	go func() { done <- runme(ctx, io.Discard, &diagnostics, []string{"serve"}, getenv) }()
	select {
	case addr := <-diagnostics.ready:
		t.Cleanup(func() {
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("shutdown: %v", err)
				}
				if strings.Contains(diagnostics.String(), secret) || strings.Contains(diagnostics.String(), raw) ||
					(writer != "" && strings.Contains(diagnostics.String(), writer)) {
					t.Error("server logged a secret")
				}
			case <-time.After(10 * time.Second):
				t.Error("server failed to shut down")
			}
		})
		return "http://" + addr + "/api/v1/vehicles"
	case err := <-done:
		cancel()
		t.Fatalf("server exited during startup: %v", err)
	case <-time.After(15 * time.Second):
		cancel()
		t.Fatal("server failed to start")
	}
	return ""
}

func TestFleetCommand(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	raw := dbtest.NewDatabase(t)
	admin := setting(adminURL, raw)
	if err := runme(ctx, io.Discard, io.Discard, []string{"migrate"}, admin); err != nil {
		t.Fatal(err)
	}
	db := dbtest.OpenPool(t, raw)
	exec := func(sql string) {
		t.Helper()
		if _, err := db.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO users(username) VALUES ('operator')")
	var output, diagnostics bytes.Buffer
	if err := runme(ctx, &output, &diagnostics, []string{"token", "issue", "operator", "test"}, admin); err != nil {
		t.Fatal(err)
	}
	var issued struct {
		ID    pgtype.UUID `json:"id"`
		Token string      `json:"token"`
	}
	if err := json.Unmarshal(output.Bytes(), &issued); err != nil || !issued.ID.Valid || issued.Token == "" || diagnostics.Len() != 0 {
		t.Fatal("expected token and ID on stdout only")
	}
	restricted := reader(t, db, raw)
	// Supplying the server's login to an owner command must not grant
	// token administration. The original credential must still work.
	for _, args := range [][]string{
		{"token", "issue", "operator", "other"},
		{"token", "revoke", issued.ID.String()},
	} {
		var denied bytes.Buffer
		if err := runme(ctx, &denied, io.Discard, args, setting(adminURL, restricted)); err == nil || denied.Len() != 0 {
			t.Fatal("reader was able to administer credentials")
		}
	}
	endpoint := startServer(t, restricted, "", issued.Token)
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{}}
	t.Cleanup(client.CloseIdleConnections)
	fetch := func(status int) string {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+issued.Token)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		if closeErr := res.Body.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if err != nil || res.StatusCode != status || res.Header.Get("Cache-Control") != "no-store" ||
			res.Header.Get("Content-Type") != "application/json" || bytes.Contains(body, []byte(issued.Token)) {
			t.Fatalf("unexpected fleet response, status %d, want %d: %v", res.StatusCode, status, err)
		}
		return strings.TrimSpace(string(body))
	}
	if fetch(http.StatusOK) != `{"vehicles":[]}` {
		t.Fatal("expected empty fleet array")
	}
	exec(`INSERT INTO vehicles(id,display_name,vehicle_type,make,model,"trim",model_year,odometer_unit,notes) VALUES
		('00000000-0000-0000-0000-000000000003','Trailer',NULL,NULL,NULL,NULL,NULL,NULL,'private'),
		('00000000-0000-0000-0000-000000000002','Car',NULL,NULL,NULL,NULL,NULL,NULL,''),
		('00000000-0000-0000-0000-000000000001','Car','car','Example','Test','GT',2025,'km','private');
		INSERT INTO vehicles(display_name,retired_on) VALUES ('Retired','2020-01-01');
		INSERT INTO vehicles(display_name,deleted) VALUES ('Withdrawn',now())`)
	const want = `{"vehicles":[` +
		`{"id":"00000000-0000-0000-0000-000000000001","display_name":"Car","vehicle_type":"car","make":"Example","model":"Test","trim":"GT","model_year":2025,"odometer_unit":"km"},` +
		`{"id":"00000000-0000-0000-0000-000000000002","display_name":"Car"},` +
		`{"id":"00000000-0000-0000-0000-000000000003","display_name":"Trailer"}]}`
	if fetch(http.StatusOK) != want {
		t.Fatal("unexpected order, membership or fields in fleet")
	}
	exec("UPDATE users SET disabled=now()")
	denied := fetch(http.StatusUnauthorized)
	exec("UPDATE users SET disabled=NULL")
	if fetch(http.StatusOK) != want {
		t.Fatal("re-enabled user lost fleet access")
	}
	if err := runme(ctx, io.Discard, io.Discard, []string{"token", "revoke", issued.ID.String()}, admin); err != nil {
		t.Fatal(err)
	}
	if fetch(http.StatusUnauthorized) != denied {
		t.Fatal("response revealed reason for authentication failure")
	}
}
