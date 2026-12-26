package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/store"
)

func TestGuestConsent(t *testing.T) {
	t.Parallel()
	a := dbtest.NewArchive(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	db := dbtest.OpenPool(t, a.AppURL)
	run := func(setting string, args ...string) error {
		return runme(ctx, io.Discard, io.Discard, args, func(name string) string {
			switch name {
			case databaseURL:
				return a.AppURL
			case "SHADETREE_GUEST_ACCESS":
				return setting
			case "SHADETREE_LISTEN":
				return "127.0.0.1:0"
			}
			return ""
		})
	}
	if err := run("", "migrate"); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{"INSERT INTO public.guest_access VALUES (true)", "DELETE FROM public.guest_access", "UPDATE public.guest_access SET authorized=true"} {
		if _, err := db.Exec(ctx, sql); err == nil {
			t.Fatal("application can change guest consent")
		}
	}
	if err := run("", "guest", "enable"); err == nil {
		t.Fatal("missing acknowledgment accepted")
	}
	for v, want := range map[string]string{"yes": "SHADETREE_GUEST_ACCESS", "enabled": "not been authorized"} {
		if err := run(v, "serve"); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("unexpected startup result: %v", err)
		}
	}
	var endpoint string
	client := &http.Client{Transport: &http.Transport{}, Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	for _, enable := range []bool{true, true, false, false} {
		args := []string{"guest", "disable"}
		if enable {
			args = []string{"guest", "enable", "--acknowledge-unrestricted-reads"}
		}
		if err := run("", args...); err != nil {
			t.Fatal(err)
		}
		if endpoint == "" {
			endpoint, _ = startConfiguredServer(t, "serve", a.AppURL, "", "enabled")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if err := resp.Body.Close(); err != nil {
			t.Fatal(err)
		}
		want := http.StatusUnauthorized
		if enable {
			want = http.StatusOK
		}
		if resp.StatusCode != want {
			t.Fatalf("guest access %t: got %d", enable, resp.StatusCode)
		}
		if ok, err := store.GuestAuthorized(ctx, db); err != nil || ok != enable {
			t.Fatalf("guest consent=%t, want %t: %v", ok, enable, err)
		}
	}
}
