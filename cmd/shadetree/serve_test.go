package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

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

func startServer(t *testing.T, command, raw, secret string) (string, context.CancelFunc) {
	t.Helper()
	return startConfiguredServer(t, command, raw, secret, "")
}

func startConfiguredServer(t *testing.T, command, raw, secret, guests string) (string, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	diagnostics := listenerLog{ready: make(chan string, 1)}
	done := make(chan error, 1)
	getenv := func(key string) string {
		switch key {
		case "SHADETREE_GUEST_ACCESS":
			return guests
		case "SHADETREE_WEB_ORIGIN", "SHADETREE_PREVIEW_URL", "SHADETREE_LOG_LEVEL":
			return ""
		case "SHADETREE_LISTEN":
			return "127.0.0.1:0"
		case databaseURL:
			return raw
		default:
			panic("unexpected environment lookup")
		}
	}
	go func() { done <- runme(ctx, io.Discard, &diagnostics, []string{command}, getenv) }()
	select {
	case addr := <-diagnostics.ready:
		t.Cleanup(func() {
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("shutdown: %v", err)
				}
				if (secret != "" && strings.Contains(diagnostics.String(), secret)) || strings.Contains(diagnostics.String(), raw) {
					t.Error("server logged a secret")
				}
			case <-time.After(10 * time.Second):
				t.Error("server failed to shut down")
			}
		})
		return "http://" + addr + "/api/v1/vehicles", cancel
	case err := <-done:
		cancel()
		t.Fatalf("server exited during startup: %v", err)
	case <-time.After(15 * time.Second):
		cancel()
		t.Fatal("server failed to start")
	}
	return "", nil
}

type testToken struct {
	ID    pgtype.UUID `json:"id"`
	Token string      `json:"token"`
}

func provision(t *testing.T, raw, username string, isAdmin bool) (pgtype.UUID, testToken) {
	t.Helper()
	admin := setting(databaseURL, raw)
	args := []string{"user", "add", username}
	role := "member"
	if isAdmin {
		args = append(args, "--admin")
		role = "admin"
	}
	var output, diagnostics bytes.Buffer
	if err := runme(t.Context(), &output, &diagnostics, args, admin); err != nil {
		t.Fatal(err)
	}
	var user struct {
		ID      pgtype.UUID `json:"id"`
		IsAdmin *bool       `json:"is_admin"`
		Role    string      `json:"role"`
	}
	decoder := json.NewDecoder(&output)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&user); err != nil || !user.ID.Valid || user.IsAdmin == nil || *user.IsAdmin != isAdmin || user.Role != role ||
		!errors.Is(decoder.Decode(new(any)), io.EOF) || diagnostics.Len() != 0 {
		t.Fatal("expected user ID, role and explicit admin status on stdout")
	}
	output.Reset()
	if err := runme(t.Context(), &output, &diagnostics, []string{"token", "issue", username, "test"}, admin); err != nil {
		t.Fatal(err)
	}
	var issued testToken
	if err := json.Unmarshal(output.Bytes(), &issued); err != nil || !issued.ID.Valid || issued.Token == "" || diagnostics.Len() != 0 {
		t.Fatal("expected token and ID on stdout only")
	}
	return user.ID, issued
}

func TestFleetCommand(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	admin := setting(databaseURL, a.AppURL)
	if err := runme(ctx, io.Discard, io.Discard, []string{"migrate"}, admin); err != nil {
		t.Fatal(err)
	}
	db := dbtest.OpenPool(t, a.OwnerURL)
	exec := func(sql string) {
		t.Helper()
		if _, err := db.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	_, issued := provision(t, a.AppURL, "operator", false)
	// Without SET membership, the same login can serve a current archive
	// but cannot administer users or credentials.
	control := dbtest.OpenPool(t, a.AdminURL)
	if _, err := control.Exec(ctx, "REVOKE "+a.Owner+" FROM "+a.Login); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"user", "add", "other", "--admin"},
		{"user", "set-role", "operator", "--admin"},
		{"token", "issue", "operator", "other"},
		{"token", "revoke", issued.ID.String()},
	} {
		var denied bytes.Buffer
		if err := runme(ctx, &denied, io.Discard, args, admin); err == nil || denied.Len() != 0 {
			t.Fatal("restricted login was able to administer accounts")
		}
	}
	endpoint, _ := startServer(t, "serve", a.AppURL, issued.Token)
	probe := setting("SHADETREE_LISTEN", strings.TrimSuffix(strings.TrimPrefix(endpoint, "http://"), "/api/v1/vehicles"))
	if err := runme(ctx, io.Discard, io.Discard, []string{"health"}, probe); err != nil {
		t.Fatal(err)
	}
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
	if err := runme(ctx, io.Discard, io.Discard, []string{"token", "revoke", issued.ID.String()}, setting(databaseURL, a.OwnerURL)); err != nil {
		t.Fatal(err)
	}
	if fetch(http.StatusUnauthorized) != denied {
		t.Fatal("response revealed reason for authentication failure")
	}
}

func TestListenAddress(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ value, want string }{
		{"", "127.0.0.1:8080"},
		{"[::1]:9090", "[::1]:9090"},
		{"0.0.0.0:8080", "0.0.0.0:8080"},
		{"[::]:8080", "[::]:8080"},
	} {
		got, err := listenAddress(setting("SHADETREE_LISTEN", tc.value))
		if err != nil || got.String() != tc.want {
			t.Fatalf("listen on %q: got %v, %v", tc.value, got, err)
		}
	}
}

func TestHealthCommand(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusOK, http.StatusFound, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/healthz" || r.Method != http.MethodGet {
					t.Error("unexpected health request or redirect")
				}
				w.Header().Set("Location", "/private")
				w.WriteHeader(status)
			}))
			defer srv.Close()
			var output, logs bytes.Buffer
			getenv := setting("SHADETREE_LISTEN", strings.Replace(srv.Listener.Addr().String(), "127.0.0.1", "0.0.0.0", 1))
			err := runme(t.Context(), &output, &logs, []string{"health"}, getenv)
			if err == nil || output.Len() != 0 || strings.Contains(logs.String(), "private") {
				t.Fatal("expected failed probe without response details")
			}
		})
	}
}

func TestUserRoleCommand(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	env := setting(databaseURL, a.AppURL)
	if err := runme(ctx, io.Discard, io.Discard, []string{"migrate"}, env); err != nil {
		t.Fatal(err)
	}
	var id pgtype.UUID
	for _, tc := range []struct{ verb, role string }{
		{"add", "viewer"}, {"set-role", "admin"}, {"set-role", "member"}, {"set-role", "viewer"},
	} {
		var output bytes.Buffer
		if err := runme(ctx, &output, io.Discard, []string{"user", tc.verb, "operator", "--" + tc.role}, env); err != nil {
			t.Fatal(err)
		}
		var got struct {
			ID      pgtype.UUID `json:"id"`
			Role    string      `json:"role"`
			IsAdmin *bool       `json:"is_admin"`
		}
		if err := json.Unmarshal(output.Bytes(), &got); err != nil || !got.ID.Valid || got.Role != tc.role ||
			got.IsAdmin == nil || *got.IsAdmin != (tc.role == "admin") || (id.Valid && id != got.ID) {
			t.Fatalf("unexpected account for %v: %v", tc, err)
		}
		id = got.ID
	}
	if err := runme(ctx, io.Discard, io.Discard, []string{"user", "set-role", "absent", "--member"}, env); err == nil {
		t.Fatal("role change created an account")
	}
}

func TestServerLogLevel(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		value string
		debug bool
	}{
		{"", false}, {"info", false}, {"DEBUG", true},
	} {
		log, err := serverLogger(t.Context(), io.Discard, tc.value)
		if err != nil || log.Enabled(t.Context(), slog.LevelDebug) != tc.debug {
			t.Errorf("unexpected log level for %q: %v", tc.value, err)
		}
	}
	for _, command := range []string{"start", "serve"} {
		var logs bytes.Buffer
		err := runme(t.Context(), io.Discard, &logs, []string{command}, setting("SHADETREE_LOG_LEVEL", "private"))
		if err == nil || !strings.Contains(err.Error(), "SHADETREE_LOG_LEVEL") || strings.Contains(logs.String(), "private") {
			t.Errorf("%s must reject invalid log levels without disclosing the value", command)
		}
	}
}
