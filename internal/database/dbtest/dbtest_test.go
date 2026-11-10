package dbtest

import (
	"net/url"
	"testing"
)

func TestTestDatabaseURL(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		admin string
		want  string
	}{
		{
			name:  "default server",
			admin: "postgres://u@127.0.0.1:55432/postgres?sslmode=disable",
			want:  "postgres://u@127.0.0.1:55432/shadetree_test_x?sslmode=disable",
		},
		{
			name:  "no query",
			admin: "postgres://u@db/postgres",
			want:  "postgres://u@db/shadetree_test_x",
		},
		{
			name:  "dbname and database parameters dropped",
			admin: "postgres://db/postgres?dbname=postgres&sslmode=disable&database=postgres&db%6Eame=postgres",
			want:  "postgres://db/shadetree_test_x?sslmode=disable",
		},
		{
			name:  "other encodings kept",
			admin: "postgres://db/postgres?application_name=a%20b&pool_max_conns=2",
			want:  "postgres://db/shadetree_test_x?application_name=a%20b&pool_max_conns=2",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			admin, err := url.Parse(test.admin)
			if err != nil {
				t.Fatalf("parse %q: %v", test.admin, err)
			}
			if got := testDatabaseURL(admin, "shadetree_test_x"); got != test.want {
				t.Fatalf("testDatabaseURL() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestWithSetting(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, raw, key, value, want string
	}{
		{name: "adds query", raw: "postgres://db/x", key: "k", value: "v", want: "postgres://db/x?k=v"},
		{name: "extends query", raw: "postgres://db/x?a=1", key: "k", value: "v", want: "postgres://db/x?a=1&k=v"},
		{name: "space as %20", raw: "postgres://db/x", key: "k", value: "read committed", want: "postgres://db/x?k=read%20committed"},
		{name: "escapes separators", raw: "postgres://db/x", key: "k", value: "a&b=c", want: "postgres://db/x?k=a%26b%3Dc"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := WithSetting(t, test.raw, test.key, test.value); got != test.want {
				t.Fatalf("WithSetting() = %q, want %q", got, test.want)
			}
		})
	}
}
