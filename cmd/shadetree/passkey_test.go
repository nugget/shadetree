package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/store"
)

func TestEnrollmentCommands(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	const origin = "https://garage.example:8443"
	env := func(name string) string {
		switch name {
		case databaseURL:
			return a.AppURL
		case "SHADETREE_WEB_ORIGIN":
			return origin
		}
		return ""
	}
	for _, args := range [][]string{{"migrate"}, {"user", "add", "tech", "--viewer"}} {
		if err := runme(ctx, io.Discard, io.Discard, args, env); err != nil {
			t.Fatal(err)
		}
	}
	app := dbtest.OpenPool(t, a.AppURL)
	owner := dbtest.OpenPool(t, a.OwnerURL)
	var diagnostics bytes.Buffer
	invite := []string{"passkey", "invite", "tech"}
	if err := runme(ctx, io.Discard, &diagnostics, invite, setting(databaseURL, a.AppURL)); err == nil {
		t.Fatal("issued link with browser access disabled")
	}
	if err := runme(ctx, io.Discard, &diagnostics, []string{"passkey", "recover", "tech"}, env); err == nil {
		t.Fatal("accepted recovery before initial registration")
	}
	for _, expire := range []bool{false, true} {
		var out bytes.Buffer
		if err := runme(ctx, &out, &diagnostics, invite, env); err != nil {
			t.Fatal(err)
		}
		var link struct {
			ID, URL string
			Expires time.Time
		}
		if json.Unmarshal(out.Bytes(), &link) != nil || link.ID == "" || link.Expires.IsZero() {
			t.Fatal("invalid CLI receipt")
		}
		u, err := url.Parse(link.URL)
		if err != nil || u.Fragment == "" || strings.Contains(diagnostics.String(), u.Fragment) {
			t.Fatal("missing link or disclosed secret")
		}
		secret := u.Fragment
		u.Fragment = ""
		if u.String() != origin+"/api/v1/auth/" {
			t.Fatal("expected the configured sign-in page without a secret in the request")
		}
		if _, err := store.LinkEnrollment(ctx, app, "https://garage.example", secret); !errors.Is(err, store.ErrUnauthorized) {
			t.Fatal("link accepted at a different origin")
		}
		if _, err := store.LinkEnrollment(ctx, app, origin, secret); err != nil {
			t.Fatal(err)
		}
		if expire {
			_, err = owner.Exec(ctx, `UPDATE provisioning_tokens SET expires=now()-interval '1 hour' WHERE id=$1`, link.ID)
		} else {
			err = runme(ctx, io.Discard, &diagnostics, []string{"passkey", "revoke-link", link.ID}, env)
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.LinkEnrollment(ctx, app, origin, secret); !errors.Is(err, store.ErrUnauthorized) {
			t.Fatal("inactive link still accepted")
		}
	}
	err := runme(ctx, failingWriter{err: errors.New("private writer details")}, &diagnostics, invite, env)
	if err == nil || strings.Contains(err.Error(), "private") || !strings.Contains(err.Error(), "revoke ID ") {
		t.Fatal("output failure must report the revocation ID without writer details")
	}
}
