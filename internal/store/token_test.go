package store

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/database/dbtest"
)

func TestTokenAuthority(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := dbtest.NewPool(t)
	var user pgtype.UUID
	var future time.Time
	if err := db.QueryRow(ctx, `INSERT INTO users(username) VALUES ('tech')
		RETURNING id,now()+interval '1 hour'`).Scan(&user, &future); err != nil {
		t.Fatal(err)
	}
	id, secret, err := IssueToken(ctx, db, "tech", "first", &future)
	if err != nil {
		t.Fatal(err)
	}
	var digest []byte
	var expires time.Time
	err = db.QueryRow(ctx, "SELECT token_hash,expires FROM api_tokens WHERE id=$1", id).Scan(&digest, &expires)
	want := sha256.Sum256([]byte(secret))
	if err != nil || !bytes.Equal(digest, want[:]) || !expires.Equal(future) {
		t.Fatal("stored digest or expiry differs")
	}
	other, second, err := IssueToken(ctx, db, "tech", "second", nil)
	if err != nil || id == other || secret == second {
		t.Fatal("expected independent credentials")
	}

	for _, tc := range []struct {
		change string
		secret string
		want   Actor
	}{
		{"", secret, Actor{ID: user, Role: Member}},
		{"UPDATE users SET role='admin'", secret, Actor{ID: user, Role: Admin}},
		{"UPDATE users SET role='member'", secret, Actor{ID: user, Role: Member}},
		{"UPDATE users SET role='viewer'", second, Actor{ID: user, Role: Viewer}},
		{"UPDATE users SET role='member'", second, Actor{ID: user, Role: Member}},
		{"UPDATE users SET disabled=now()", secret, Actor{}},
		{"UPDATE users SET disabled=NULL", second, Actor{ID: user, Role: Member}},
		{"UPDATE api_tokens SET expires=now() WHERE name='first'", secret, Actor{}},
		{"", second, Actor{ID: user, Role: Member}},
		{"", "", Actor{}},
		{"", "unknown", Actor{}},
	} {
		if tc.change != "" {
			if _, err := db.Exec(ctx, tc.change); err != nil {
				t.Fatal(err)
			}
		}
		got, err := Authenticate(ctx, db, tc.secret)
		if got != tc.want || (tc.want.ID.Valid && err != nil) || (!tc.want.ID.Valid && !errors.Is(err, ErrUnauthorized)) {
			t.Fatalf("unexpected account or permissions after %q", tc.change)
		}
	}
	if err := RevokeToken(ctx, db, other); err != nil {
		t.Fatal(err)
	}
	if _, err := Authenticate(ctx, db, second); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("revoked token was not denied")
	}
	if err := RevokeToken(ctx, db, other); err == nil {
		t.Fatal("revoked the same token twice")
	}
	var count int
	if err := db.QueryRow(ctx, "SELECT count(*) FROM api_tokens WHERE revoked IS NOT NULL").Scan(&count); err != nil || count != 1 {
		t.Fatal("revocation history missing")
	}
}

func TestIssueRefused(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := dbtest.NewPool(t)
	if _, err := db.Exec(ctx, "INSERT INTO users(username,disabled) VALUES ('disabled',now()),('enabled',NULL)"); err != nil {
		t.Fatal(err)
	}
	past := time.Unix(0, 0)
	for _, tt := range []struct {
		username string
		name     string
		expires  *time.Time
	}{
		{"disabled", "test", nil},
		{"unknown", "test", nil},
		{"enabled", " ", nil},
		{"enabled", "past", &past},
	} {
		id, secret, err := IssueToken(ctx, db, tt.username, tt.name, tt.expires)
		if err == nil || secret != "" || id.Valid {
			t.Fatal("unexpected credential returned")
		}
	}
	var empty bool
	if err := db.QueryRow(ctx, "SELECT NOT EXISTS(SELECT FROM api_tokens)").Scan(&empty); err != nil || !empty {
		t.Fatal("failed issuance left credentials")
	}
}
