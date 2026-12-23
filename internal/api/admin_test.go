package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/passkey"
	"github.com/nugget/shadetree/internal/store"
)

const usersPath = "/api/v1/admin/users"

func listUsers(t *testing.T, h http.Handler, admin string) []account.User {
	t.Helper()
	rec := request(t, h, 200, "GET", usersPath, admin, "", "")
	var list userList
	dec := json.NewDecoder(rec.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&list); err != nil {
		t.Fatal(err)
	}
	if !slices.IsSortedFunc(list.Users, func(a, b account.User) int { return strings.Compare(a.Username, b.Username) }) {
		t.Fatal("users out of order")
	}
	return list.Users
}

func readAdminUser(t *testing.T, h http.Handler, admin, path string) (account.User, string) {
	t.Helper()
	rec := request(t, h, 200, "GET", path, admin, "", "")
	var user account.User
	dec := json.NewDecoder(rec.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&user); err != nil {
		t.Fatal(err)
	}
	tag := rec.Header().Get("ETag")
	if !user.ID.Valid || path != usersPath+"/"+user.ID.String() || tag == "" {
		t.Fatal("missing ID or version")
	}
	return user, tag
}

func TestAdminUsers(t *testing.T) {
	t.Parallel()
	h, db, member, admin := adminFixture(t)
	ctx := t.Context()
	const profile = `{"username":"alex","display_name":"Alex","role":"viewer"}`
	request(t, h, 400, "GET", usersPath+"?role=admin", admin, "", "")
	request(t, h, 404, "GET", usersPath+"/"+carID, admin, "", "")
	request(t, h, 400, "POST", usersPath, admin, "", profile)
	request(t, h, 400, "POST", usersPath, admin, testKey, `{"username":"a","role":"admin","disabled":true}`)
	for _, bad := range []string{
		`{"username":"private"}`, `{"username":"private","role":"owner"}`,
		`{"username":" private","role":"member"}`, `{"username":"-private","role":"viewer"}`,
		`{"username":"private","role":"member","display_name":"bad\nname"}`,
		`{"username":"` + strings.Repeat("a", 257) + `","role":"viewer"}`,
	} {
		request(t, h, 422, "POST", usersPath, admin, testKey, bad)
	}
	id := createdID(t, h, usersPath, admin, testKey, profile)
	if createdID(t, h, usersPath, admin, testKey, profile) != id {
		t.Fatal("retry created another user")
	}
	request(t, h, 409, "POST", usersPath, admin, testKey, `{"username":"t","role":"admin"}`)
	request(t, h, 409, "POST", usersPath, admin, nextKey, profile)
	path := usersPath + "/" + id
	user, tag := readAdminUser(t, h, admin, path)
	if user.HasPasskey || user.PendingLink != nil || user.Disabled != nil || user.DisplayName != "Alex" || user.Role != "viewer" {
		t.Fatal("unexpected new user")
	}
	request(t, h, 404, "POST", path+"/invite", admin, tag, "")
	request(t, h, 428, "PUT", path, admin, "", profile)
	request(t, h, 409, "PUT", path, admin, tag, `{"username":"tech","role":"member"}`)
	request(t, h, 204, "PUT", path, admin, tag, `{"username":"jo","role":"member"}`)
	request(t, h, 412, "DELETE", path, admin, tag, "")
	user, tag = readAdminUser(t, h, admin, path)
	if user.Username != "jo" || user.DisplayName != "" || user.Role != "member" {
		t.Fatal("profile replacement did not persist")
	}
	request(t, h, 409, "POST", path+"/enable", admin, tag, "")
	request(t, h, 204, "DELETE", path, admin, tag, "")
	user, tag = readAdminUser(t, h, admin, path)
	if user.Disabled == nil {
		t.Fatal("account still active")
	}
	request(t, h, 409, "POST", usersPath, admin, nextKey, `{"username":"jo","role":"viewer"}`)
	request(t, h, 409, "PUT", path, admin, tag, profile)
	request(t, h, 409, "DELETE", path, admin, tag, "")
	users := listUsers(t, h, admin)
	if len(users) != 3 || users[1].Disabled == nil {
		t.Fatal("missing disabled user")
	}
	self := usersPath + "/" + users[0].ID.String()
	_, selfTag := readAdminUser(t, h, admin, self)
	request(t, h, 409, "DELETE", self, admin, selfTag, "")
	request(t, h, 409, "PUT", self, admin, selfTag, `{"username":"editor","role":"viewer"}`)
	tech := usersPath + "/" + users[2].ID.String()
	_, techTag := readAdminUser(t, h, admin, tech)
	request(t, h, 403, "GET", usersPath, member, "", "")
	request(t, h, 204, "PUT", tech, admin, techTag, `{"username":"tech","role":"admin"}`)
	request(t, h, 200, "GET", usersPath, member, "", "")
	var ok bool
	if err := db.QueryRow(ctx, `SELECT u.added_by=a.id AND u.changed_by=a.id AND t.inactive AND t.name='jo'
        FROM users u JOIN technicians t USING(id) CROSS JOIN users a WHERE u.id=$1 AND a.username='editor'`, id).Scan(&ok); err != nil || !ok {
		t.Fatalf("lost attribution: %v", err)
	}
}

func TestAdminPeerDisable(t *testing.T) {
	t.Parallel()
	h, db, tech, editor := adminFixture(t)
	if _, err := store.SetRole(t.Context(), db, "tech", store.Admin); err != nil {
		t.Fatal(err)
	}
	users := listUsers(t, h, tech)
	results := make(chan int, 2)
	start := make(chan struct{})
	for i, token := range []string{tech, editor} {
		path := usersPath + "/" + users[i].ID.String()
		_, tag := readAdminUser(t, h, token, path)
		r := httptest.NewRequestWithContext(t.Context(), "DELETE", path, nil)
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("If-Match", tag)
		go func() {
			<-start
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			results <- w.Code
		}()
	}
	close(start)
	codes := []int{<-results, <-results}
	slices.Sort(codes)
	if !slices.Equal(codes, []int{204, 401}) {
		t.Fatalf("reciprocal disable returned %v", codes)
	}
}

func TestAdminBrowserOnboarding(t *testing.T) {
	t.Parallel()
	admin, owner, _ := webFixture(t)
	site, err := passkey.New(testOrigin)
	if err != nil {
		t.Fatal(err)
	}
	first, err := store.Provision(t.Context(), owner, site, "other", false)
	if err != nil {
		t.Fatal(err)
	}
	admin.register(t, strings.TrimPrefix(first.URL, testOrigin+"/api/v1/auth/#"))
	const path = "/admin/users"
	create := admin.request(t, "POST", path, account.Profile{Username: "apprentice", Role: "member"})
	create.Header.Set("Idempotency-Key", testKey)
	var receipt recordReceipt
	if err := json.Unmarshal(admin.send(t, create, 201), &receipt); err != nil || !receipt.ID.Valid {
		t.Fatal("missing new account ID")
	}
	target := path + "/" + receipt.ID.String()
	w := httptest.NewRecorder()
	admin.h.ServeHTTP(w, admin.request(t, "GET", target, nil))
	if w.Code != 200 || w.Header().Get("ETag") == "" {
		t.Fatal("could not read new account")
	}
	invite := admin.request(t, "POST", target+"/invite", nil)
	invite.Header.Set("If-Match", w.Header().Get("ETag"))
	_, secret := issuedSecret(t, admin.send(t, invite, 200))
	apprentice := &browser{h: admin.h}
	apprentice.register(t, secret)
	var me accountResponse
	if err := json.Unmarshal(apprentice.call(t, 200, "GET", "/me", nil), &me); err != nil || me.ID != receipt.ID || me.Role != "member" {
		t.Fatal("invitation enrolled the wrong account or role")
	}
	apprentice.call(t, 403, "GET", path, nil)
}

func issuedSecret(t *testing.T, data []byte) (store.ProvisionedLink, string) {
	t.Helper()
	var result store.ProvisionedLink
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	secret, ok := strings.CutPrefix(result.URL, testOrigin+"/api/v1/auth/#")
	if !ok || secret == "" || !result.ID.Valid || time.Until(result.Expires) < 23*time.Hour || time.Until(result.Expires) > 25*time.Hour {
		t.Fatal("invalid enrollment link")
	}
	return result, secret
}

func TestAdminInvitations(t *testing.T) {
	t.Parallel()
	b, owner, old := webFixture(t)
	ctx := t.Context()
	_, admin, err := store.IssueToken(ctx, owner, "other", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	users := listUsers(t, b.h, admin)
	reader := usersPath + "/" + users[1].ID.String()
	if users[1].PendingLink == nil || users[1].PendingLink.IssuedBy != nil {
		t.Fatal("missing CLI invitation")
	}
	invite := reader + "/invite"
	_, tag := readAdminUser(t, b.h, admin, reader)
	request(t, b.h, 428, "POST", invite, admin, "", "")
	request(t, b.h, 400, "POST", invite, admin, tag, "{}")
	pending := b.begin(t, enroll, old)
	res := request(t, b.h, 200, "POST", invite, admin, tag, "")
	if res.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("cacheable invitation")
	}
	link, secret := issuedSecret(t, res.Body.Bytes())
	request(t, b.h, 412, "POST", invite, admin, tag, "")
	b.finish(t, enroll, pending, generatePasskey(t), 401)
	user, tag := readAdminUser(t, b.h, admin, reader)
	p := user.PendingLink
	if p == nil || p.ID != link.ID || p.Recovery || p.IssuedBy == nil || *p.IssuedBy != users[0].ID || !p.Expires.Equal(link.Expires) {
		t.Fatal("incorrect pending link")
	}
	listUsers(t, b.h, admin)
	pending = b.begin(t, enroll, secret)
	request(t, b.h, 404, "DELETE", reader+"/links/"+carID, admin, tag, "")
	request(t, b.h, 204, "DELETE", reader+"/links/"+p.ID.String(), admin, tag, "")
	b.finish(t, enroll, pending, generatePasskey(t), 401)
	for _, action := range []string{"edit", "role", "disable"} {
		_, tag = readAdminUser(t, b.h, admin, reader)
		_, secret = issuedSecret(t, request(t, b.h, 200, "POST", invite, admin, tag, "").Body.Bytes())
		pending = b.begin(t, enroll, secret)
		_, tag = readAdminUser(t, b.h, admin, reader)
		switch action {
		case "edit":
			request(t, b.h, 409, "PUT", reader, admin, tag, `{"username":"other","role":"member"}`)
			request(t, b.h, 204, "PUT", reader, admin, tag, `{"username":"reader","role":"member"}`)
		case "role":
			if _, err := store.SetRole(ctx, owner, "reader", store.Viewer); err != nil {
				t.Fatal(err)
			}
		case "disable":
			request(t, b.h, 204, "DELETE", reader, admin, tag, "")
		}
		user, tag = readAdminUser(t, b.h, admin, reader)
		if user.PendingLink != nil {
			t.Fatalf("link survived %s", action)
		}
		b.finish(t, enroll, pending, generatePasskey(t), 401)
	}
	request(t, b.h, 409, "POST", invite, admin, tag, "")
	request(t, b.h, 204, "POST", reader+"/enable", admin, tag, "")
	_, tag = readAdminUser(t, b.h, admin, reader)
	_, secret = issuedSecret(t, request(t, b.h, 200, "POST", invite, admin, tag, "").Body.Bytes())
	b.register(t, secret)
	user, tag = readAdminUser(t, b.h, admin, reader)
	if !user.HasPasskey || user.PendingLink != nil {
		t.Fatal("invitation was not consumed")
	}
	request(t, b.h, 409, "POST", invite, admin, tag, "")
	b.call(t, 403, "GET", "/admin/users", nil)
}
