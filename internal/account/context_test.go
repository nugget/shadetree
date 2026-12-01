package account_test

import (
	"context"
	"testing"

	"github.com/nugget/shadetree/internal/account"
)

func TestPrincipalContext(t *testing.T) {
	t.Parallel()
	if _, ok := account.FromContext(context.Background()); ok {
		t.Fatal("FromContext() found a principal in an empty context")
	}
	want := account.Principal{UserID: 7, Username: "alice", TokenPublicID: "0123456789abcdef"}
	got, ok := account.FromContext(account.NewContext(context.Background(), want))
	if !ok || got != want {
		t.Fatalf("FromContext() = %+v, %t; want %+v, true", got, ok, want)
	}
}
