package auth

import (
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/passkey"
	"github.com/nugget/shadetree/internal/store"
)

func TestRequire(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := dbtest.NewArchive(t)
	db := dbtest.OpenPool(t, a.AppURL)
	if err := database.Migrate(ctx, db, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	const origin = "https://garage.example"
	site, err := passkey.New(origin)
	if err != nil {
		t.Fatal(err)
	}
	actor, err := store.AddUser(ctx, db, "tech", store.Viewer)
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := store.IssueToken(ctx, db, "tech", "integration", nil)
	if err != nil {
		t.Fatal(err)
	}
	link, err := store.Provision(ctx, db, site, "tech", false)
	if err != nil {
		t.Fatal(err)
	}
	secret := strings.TrimPrefix(link.URL, origin+"/api/v1/auth/#")
	for _, tc := range []struct {
		name    string
		mode    Mode
		role    store.Role
		headers map[string]string
		want    error
	}{
		{"viewer", Archive, store.Viewer, map[string]string{"Authorization": "Bearer " + token}, nil},
		{"insufficient role", Archive, store.Member, map[string]string{"Authorization": "Bearer " + token}, ErrForbidden},
		{"missing token", Archive, store.Viewer, nil, store.ErrUnauthorized},
		{"invalid mode", 0, store.Viewer, nil, store.ErrUnauthorized},
		{"missing cookie", Discover, store.Viewer, map[string]string{SessionHeader: "current"}, store.ErrUnauthorized},
		{"invalid session", Browser, store.Viewer, map[string]string{SessionHeader: "current"}, store.ErrUnauthorized},
		{"anonymous", Ceremony, "", nil, nil},
		{"foreign origin", Ceremony, "", map[string]string{"Origin": "https://other.example"}, ErrForbidden},
		{"invitation", Enrollment, store.Viewer, map[string]string{"X-Shadetree-Provision": secret}, nil},
		{"invalid invitation", Enrollment, store.Viewer, map[string]string{"X-Shadetree-Provision": "invalid"}, store.ErrUnauthorized},
		{"ambiguous", Enrollment, store.Viewer, map[string]string{"X-Shadetree-Provision": secret, SessionHeader: "current"}, store.ErrUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, origin+"/", nil)
			r.Header.Set("Origin", origin)
			for k, v := range tc.headers {
				r.Header.Set(k, v)
			}
			var denied error
			m := New(db, origin, 5*time.Second, func(_ http.ResponseWriter, _ *http.Request, err error) { denied = err }, false)
			called := false
			next := http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
				called = true
				if tc.mode == Archive && Current(request).Actor != actor {
					t.Fatal("missing verified actor")
				}
				if (tc.mode == Enrollment) != (len(Grant(request).Handle) == 32) {
					t.Fatal("incorrect enrollment grant")
				}
				if tc.mode != Archive && Current(request) != (store.Login{}) {
					t.Fatal("unexpected archive access")
				}
			})
			m.Require(tc.mode, tc.role, next).ServeHTTP(httptest.NewRecorder(), r)
			if called != (tc.want == nil) || !errors.Is(denied, tc.want) {
				t.Fatalf("handler called %v, denial %v", called, denied)
			}
			if Current(r) != (store.Login{}) || Grant(r).Handle != nil {
				t.Fatal("identity leaked to original request")
			}
		})
	}
}
