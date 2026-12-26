package api

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/auth"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/store"
)

func TestGuestAccess(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := apiTemplate.Clone(t)
	db := dbtest.OpenPool(t, a.AppURL)
	owner := dbtest.OpenPool(t, a.OwnerURL)
	h := NewWithPreviews(db, fixtureLogger(t), nil, nil, true)
	request(t, h, 401, "GET", fleetPath, "", "", "")
	if err := store.SetGuestAccess(ctx, owner, true); err != nil {
		t.Fatal(err)
	}
	request(t, New(db, fixtureLogger(t)), 401, "GET", fleetPath, "", "", "")
	request(t, h, 200, "GET", fleetPath, "", "", "")
	request(t, h, 200, "HEAD", fleetPath, "", "", "")
	if _, err := store.AddUser(ctx, owner, "technician", store.Member); err != nil {
		t.Fatal(err)
	}
	_, token, err := store.IssueToken(ctx, owner, "technician", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	file := sendFile(t, h, 201, token, testKey, "file", "synthetic receipt")
	if got := request(t, h, 200, "GET", mediaPath+"/"+file+"/content", "", "", "").Body.String(); got != "synthetic receipt" {
		t.Fatal("guest download changed original")
	}
	for _, tc := range []struct{ name, value string }{
		{"Authorization", "Bearer invalid"}, {"Authorization", ""}, {auth.SessionHeader, "current"},
		{"Cookie", auth.SessionCookie + "=expired"}, {"X-Shadetree-Provision", "bad"},
	} {
		r := httptest.NewRequestWithContext(ctx, "GET", fleetPath, nil)
		r.Header.Set(tc.name, tc.value)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 401 && w.Code != 403 {
			t.Errorf("%s: got %d", tc.name, w.Code)
		}
	}
	for pattern, route := range (server{}).archiveRoutes() {
		method, path, _ := strings.Cut(pattern, " ")
		if route.minimum == store.Guest {
			if method != "GET" {
				t.Errorf("guest write: %s", pattern)
			}
			continue
		}
		request(t, h, 401, method, strings.ReplaceAll(path, "{id}", testKey), "", "", "")
	}
	if _, err := store.AddUser(ctx, owner, "anonymous", store.Guest); err == nil {
		t.Fatal("guest assigned to account")
	}
	if err := store.SetGuestAccess(ctx, owner, false); err != nil {
		t.Fatal(err)
	}
	request(t, h, 401, "GET", fleetPath, "", "", "")
}
