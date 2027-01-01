package api

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/store"
)

const (
	mePath             = "/api/v1/me"
	picturePath        = "/api/v1/users/{id}/picture"
	preferencesPath    = mePath + "/preferences"
	defaultPreferences = `{"appearance":"system","vehicle_sort":"alphabetical","vehicle_order":[]}`
)

func TestMyAccount(t *testing.T) {
	t.Parallel()
	h, owner, first, other := historyFixture(t)
	ctx := t.Context()
	var id string
	if err := owner.QueryRow(ctx, "SELECT id::text FROM users WHERE username='tech'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	tokenID, rotated, err := store.IssueToken(ctx, owner, "tech", "second", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{mePath, preferencesPath} {
		request(t, h, 401, "GET", path, "", "", "")
		request(t, h, 400, "GET", path+"?id="+id, other, "", "")
		request(t, h, 400, "GET", path, first, "", "{}")
	}
	tag := workTag(t, h, preferencesPath, first)
	for _, role := range []string{"member", "admin", "viewer"} {
		if _, err := owner.Exec(ctx, "UPDATE users SET role=$1 WHERE id=$2", role, id); err != nil {
			t.Fatal(err)
		}
		for _, token := range []string{first, rotated} {
			me := request(t, h, 200, "GET", mePath, token, "", "")
			if me.Header().Get("Cache-Control") != "no-store" ||
				strings.TrimSpace(me.Body.String()) != `{"id":"`+id+`","role":"`+role+`"}` {
				t.Fatal("expected only the stable account ID and current role")
			}
			if workTag(t, h, preferencesPath, token) != tag {
				t.Fatal("token or role changed the preference version")
			}
		}
	}
	if err := store.RevokeToken(ctx, owner, tokenID); err != nil {
		t.Fatal(err)
	}
	expiredID, expired, err := store.IssueToken(ctx, owner, "tech", "temporary", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, "UPDATE api_tokens SET expires=now() WHERE id=$1", expiredID); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, "UPDATE users SET disabled=now() WHERE username='editor'"); err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{rotated, expired, other} {
		request(t, h, 401, "GET", mePath, token, "", "")
		request(t, h, 401, "GET", preferencesPath, token, "", "")
		request(t, h, 401, "PATCH", preferencesPath, token, "", "invalid")
	}
	request(t, h, 200, "GET", mePath, first, "", "")
}

func TestPersonalPreferences(t *testing.T) {
	t.Parallel()
	h, owner, viewer, other := historyFixture(t)
	ctx := t.Context()
	const private = `{"temperature_unit":"C","future":{"nested":null,"exact":1234567890123456789}}`
	if _, err := owner.Exec(ctx, "UPDATE users SET role='viewer',preferences=$1::jsonb WHERE username='tech'", private); err != nil {
		t.Fatal(err)
	}
	_, second, err := store.IssueToken(ctx, owner, "tech", "second", nil)
	if err != nil {
		t.Fatal(err)
	}
	read := func(token, want string) string {
		t.Helper()
		r := request(t, h, 200, "GET", preferencesPath, token, "", "")
		tag := r.Header().Get("ETag")
		if tag == "" || r.Header().Get("Cache-Control") != "no-store" || strings.TrimSpace(r.Body.String()) != want {
			t.Fatalf("unexpected preferences or headers: %s", r.Body.String())
		}
		return tag
	}
	initial := read(viewer, defaultPreferences)
	unrelated := read(other, defaultPreferences)
	if initial == unrelated {
		t.Fatal("different accounts shared a preference version")
	}
	const order = `["` + otherID + `","` + carID + `","` + testKey + `"]`
	const custom = `{"appearance":"dark","vehicle_sort":"custom","vehicle_order":` + order + `}`
	request(t, h, 412, "PATCH", preferencesPath, other, initial, custom)
	request(t, h, 204, "PATCH", preferencesPath, viewer, initial, custom)
	tag := read(second, custom)
	if tag == initial || read(other, defaultPreferences) != unrelated {
		t.Fatal("edit did not change only the actor's preferences")
	}
	request(t, h, 204, "PATCH", preferencesPath, second, tag, "{}")
	if read(viewer, custom) != tag {
		t.Fatal("an empty patch changed the version")
	}
	request(t, h, 204, "PATCH", preferencesPath, viewer, tag, `{"distance_unit":"km"}`)
	request(t, h, 412, "PATCH", preferencesPath, second, tag, `{"distance_unit":"mi"}`)
	tag = read(second, `{"appearance":"dark","vehicle_sort":"custom","vehicle_order":`+order+`,"distance_unit":"km"}`)
	// The middle vehicle is retired. The client preserves its slot while
	// reordering the visible IDs. A fleet change must not rewrite the order.
	if _, err := owner.Exec(ctx, "INSERT INTO vehicles(id,display_name) VALUES ($1,'New')", testKey); err != nil {
		t.Fatal(err)
	}
	const reordered = `["` + testKey + `","` + carID + `","` + otherID + `"]`
	request(t, h, 204, "PATCH", preferencesPath, second, tag, `{"vehicle_order":`+reordered+`}`)
	tag = read(viewer, `{"appearance":"dark","vehicle_sort":"custom","vehicle_order":`+reordered+`,"distance_unit":"km"}`)
	request(t, h, 204, "PATCH", preferencesPath, viewer, tag, `{"appearance":null,"vehicle_sort":"recent","distance_unit":null}`)
	tag = read(viewer, `{"appearance":"system","vehicle_sort":"recent","vehicle_order":`+reordered+`}`)
	request(t, h, 204, "PATCH", preferencesPath, viewer, tag, `{"vehicle_order":[]}`)
	tag = read(viewer, `{"appearance":"system","vehicle_sort":"recent","vehicle_order":[]}`)
	request(t, h, 204, "PATCH", preferencesPath, viewer, tag, `{"vehicle_sort":null,"vehicle_order":null}`)
	if read(viewer, defaultPreferences) != initial {
		t.Fatal("reset did not restore the defaults")
	}
	request(t, h, 204, "PATCH", preferencesPath, viewer, initial, `{"date_format":"dmy_dot"}`)
	request(t, h, 412, "PATCH", preferencesPath, second, initial, `{"time_format":"12h"}`)
	tag = read(second, `{"appearance":"system","vehicle_sort":"alphabetical","vehicle_order":[],"date_format":"dmy_dot"}`)
	request(t, h, 204, "PATCH", preferencesPath, second, tag, `{"time_format":"24h"}`)
	tag = read(viewer, `{"appearance":"system","vehicle_sort":"alphabetical","vehicle_order":[],"date_format":"dmy_dot","time_format":"24h"}`)
	request(t, h, 204, "PATCH", preferencesPath, viewer, tag, `{"date_format":null}`)
	tag = read(second, `{"appearance":"system","vehicle_sort":"alphabetical","vehicle_order":[],"time_format":"24h"}`)
	request(t, h, 204, "PATCH", preferencesPath, second, tag, `{"time_format":null}`)
	if read(viewer, defaultPreferences) != initial {
		t.Fatal("resetting both formats did not restore device defaults")
	}
	var ok bool
	err = owner.QueryRow(ctx, `SELECT preferences=$1::jsonb AND changed_by=id AND role='viewer'
		AND NOT EXISTS(SELECT FROM api_writes) FROM users WHERE username='tech'`, private).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("lost unrelated settings, incorrect attribution or unexpected receipt: %v", err)
	}
}

func TestInvalidPreferenceEdits(t *testing.T) {
	t.Parallel()
	h, _, token, _ := historyFixture(t)
	tag := workTag(t, h, preferencesPath, token)
	request(t, h, 428, "PATCH", preferencesPath, token, "", "{}")
	request(t, h, 400, "PATCH", preferencesPath, token, "*", "{}")
	request(t, h, 400, "PATCH", preferencesPath+"?id="+carID, token, tag, "{}")
	request(t, h, 415, "PATCH", preferencesPath, token, tag, "")
	request(t, h, 413, "PATCH", preferencesPath, token, tag, strings.Repeat(" ", store.MaxRecordBytes)+"{}")
	for _, tc := range []struct {
		status int
		body   string
	}{
		{400, "null"}, {400, "[]"}, {400, "{}{}"},
		{400, `{"appearance":"dark","appearance":"light"}`},
		{400, `{"Appearance":"dark"}`}, {400, `{"role":"admin"}`}, {400, `{"id":"` + carID + `"}`},
		{400, `{"vehicle_order":{}}`}, {400, `{"vehicle_order":[null]}`},
		{400, `{"distance_unit":true}`}, {422, `{"distance_unit":""}`}, {422, `{"appearance":"dark","distance_unit":"m"}`},
		{400, `{"date_format":[]}`}, {400, `{"time_format":24}`},
		{422, `{"date_format":"invalid","time_format":"12h"}`}, {422, `{"date_format":"iso","time_format":"invalid"}`},
		{400, `{"vehicle_order":["bad"]}`}, {400, `{"vehicle_order":["00000000000000000000000000000004"]}`},
		{422, `{"appearance":"private"}`}, {422, `{"vehicle_sort":""}`},
		{422, `{"vehicle_order":["00000000-0000-0000-0000-000000000000"]}`},
		{422, `{"appearance":"dark","vehicle_sort":"custom","vehicle_order":["` + carID + `","` + carID + `"]}`},
		{422, `{"vehicle_order":["01947b6a-cb00-7000-8000-000000000001","01947B6A-CB00-7000-8000-000000000001"]}`},
	} {
		request(t, h, tc.status, "PATCH", preferencesPath, token, tag, tc.body)
	}
	if workTag(t, h, preferencesPath, token) != tag {
		t.Fatal("invalid edit changed preferences")
	}
}

func TestConcurrentPreferenceEdits(t *testing.T) {
	t.Parallel()
	h, owner, first, _ := historyFixture(t)
	_, second, err := store.IssueToken(t.Context(), owner, "tech", "another", nil)
	if err != nil {
		t.Fatal(err)
	}
	tag := workTag(t, h, preferencesPath, first)
	start := make(chan struct{})
	results := make(chan int, 2)
	for token, body := range map[string]string{first: `{"appearance":"light"}`, second: `{"vehicle_sort":"custom"}`} {
		r := httptest.NewRequestWithContext(t.Context(), "PATCH", preferencesPath, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("If-Match", tag)
		r.Header.Set("Content-Type", "application/json")
		go func() {
			rec := httptest.NewRecorder()
			<-start
			h.ServeHTTP(rec, r)
			results <- rec.Code
		}()
	}
	close(start)
	a, b := <-results, <-results
	if min(a, b) != 204 || max(a, b) != 412 {
		t.Fatalf("expected one commit and one stale edit, got %d and %d", a, b)
	}
	got := request(t, h, 200, "GET", preferencesPath, second, "", "")
	switch strings.TrimSpace(got.Body.String()) {
	case `{"appearance":"light","vehicle_sort":"alphabetical","vehicle_order":[]}`,
		`{"appearance":"system","vehicle_sort":"custom","vehicle_order":[]}`:
	default:
		t.Fatal("expected exactly one change")
	}
}

func TestPreferenceExamples(t *testing.T) {
	t.Parallel()
	h, _, token, _ := historyFixture(t)
	ops := readReference(t).Paths["/me/preferences"]
	get := request(t, h, 200, "GET", preferencesPath, token, "", "")
	defaults := ops["get"].Responses["200"].Content["application/json"].Example
	if err := defaults.Compact(); err != nil || defaults.String() != strings.TrimSpace(get.Body.String()) {
		t.Fatalf("documented defaults differ from a fresh account: %v", err)
	}
	edit := ops["patch"].RequestBody.Content["application/json"].Example
	if err := edit.Compact(); err != nil {
		t.Fatal(err)
	}
	request(t, h, 204, "PATCH", preferencesPath, token, get.Header().Get("ETag"), edit.String())
	saved := request(t, h, 200, "GET", preferencesPath, token, "", "")
	if edit.String() != strings.TrimSpace(saved.Body.String()) {
		t.Fatal("preference example did not round trip")
	}
}
