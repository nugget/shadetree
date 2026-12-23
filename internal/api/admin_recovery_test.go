package api

import (
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/store"
)

func TestAdminRecovery(t *testing.T) {
	t.Parallel()
	reader, owner, link := webFixture(t)
	ctx := t.Context()
	h := reader.h
	_, admin, err := store.IssueToken(ctx, owner, "other", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := store.IssueToken(ctx, owner, "reader", "robot", nil)
	if err != nil {
		t.Fatal(err)
	}
	users := listUsers(t, h, admin)
	self := usersPath + "/" + users[0].ID.String()
	path := usersPath + "/" + users[1].ID.String()
	_, tag := readAdminUser(t, h, admin, self)
	_, secret := issuedSecret(t, request(t, h, 200, "POST", self+"/invite", admin, tag, "").Body.Bytes())
	a := &browser{h: h}
	key := a.register(t, secret)
	a.call(t, 200, "GET", "/admin/users", nil)
	recoverUser := func(b *browser, want int, target, etag string) []byte {
		t.Helper()
		r := b.request(t, "POST", strings.TrimPrefix(target, "/api/v1")+"/recover", nil)
		if etag != "" {
			r.Header.Set("If-Match", etag)
		}
		return b.send(t, r, want)
	}
	_, tag = readAdminUser(t, h, admin, self)
	recoverUser(a, 409, self, tag)
	_, tag = readAdminUser(t, h, admin, path)
	recoverUser(a, 409, path, tag)
	oldKey := reader.register(t, link)
	recoverUser(reader, 403, path, tag)
	recoverUser(a, 412, path, tag)
	_, tag = readAdminUser(t, h, admin, path)
	recoverUser(a, 428, path, "")
	r := (&browser{h: h}).request(t, "POST", strings.TrimPrefix(path, "/api/v1")+"/recover", nil)
	r.Header.Set("Authorization", "Bearer "+admin)
	r.Header.Set("If-Match", tag)
	a.send(t, r, 401)
	if _, err := owner.Exec(ctx, `UPDATE sessions SET passkey_verified_at=now()-interval '6 minutes' WHERE id=$1`, a.session); err != nil {
		t.Fatal(err)
	}
	fresh := &browser{h: h}
	fresh.login(t, key)
	a.call(t, 200, "GET", "/admin/users", nil)
	recoverUser(a, 401, path, tag)
	result, secret := issuedSecret(t, recoverUser(fresh, 200, path, tag))
	user, tag := readAdminUser(t, h, admin, path)
	if user.PendingLink == nil || !user.PendingLink.Recovery || user.PendingLink.ID != result.ID {
		t.Fatal("missing recovery metadata")
	}
	request(t, h, 409, "POST", path+"/invite", admin, tag, "")
	// Nothing is revoked until a new passkey succeeds.
	reader.call(t, 200, "GET", "/me", nil)
	reader.login(t, oldKey)
	replacement := &browser{h: h}
	newKey := replacement.register(t, secret)
	reader.call(t, 401, "GET", "/me", nil)
	reader.finish(t, loginPath, reader.begin(t, loginPath, ""), oldKey, 401)
	request(t, h, 200, "GET", mePath, token, "", "")
	user, tag = readAdminUser(t, h, admin, path)
	if user.PendingLink != nil || !user.HasPasskey {
		t.Fatal("recovery was not consumed")
	}
	request(t, h, 204, "DELETE", path, admin, tag, "")
	replacement.call(t, 401, "GET", "/me", nil)
	request(t, h, 401, "GET", mePath, token, "", "")
	user, tag = readAdminUser(t, h, admin, path)
	if user.Disabled == nil || !user.HasPasskey {
		t.Fatal("disablement lost the credential")
	}
	recoverUser(fresh, 409, path, tag)
	request(t, h, 204, "POST", path+"/enable", admin, tag, "")
	replacement.call(t, 401, "GET", "/me", nil)
	request(t, h, 401, "GET", mePath, token, "", "")
	replacement.login(t, newKey)
	replacement.call(t, 200, "GET", "/me", nil)
}
