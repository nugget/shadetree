package dbtest

import (
	"fmt"
	"net/url"
	"runtime"
	"strings"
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

// TestAdminRefusesMisspelledScheme checks that admin fails, without repeating
// the URL, unless URLEnv starts with a lowercase postgres:// or postgresql://.
// It sets URLEnv, so it cannot run in parallel.
func TestAdminRefusesMisspelledScheme(t *testing.T) {
	const secret = "s3cr3t-admin-password"
	tests := []struct {
		name   string
		raw    string
		refuse bool
	}{
		{name: "postgres", raw: "postgres://u:" + secret + "@127.0.0.1:1/postgres?sslmode=disable"},
		{name: "postgresql", raw: "postgresql://u:" + secret + "@127.0.0.1:1/postgres?sslmode=disable"},
		{name: "uppercase", raw: "POSTGRES://u:" + secret + "@127.0.0.1:1/postgres?sslmode=disable", refuse: true},
		{name: "mixed case", raw: "Postgresql://u:" + secret + "@127.0.0.1:1/postgres?sslmode=disable", refuse: true},
		{name: "leading space", raw: " postgres://u:" + secret + "@127.0.0.1:1/postgres?sslmode=disable", refuse: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv(URLEnv, test.raw)
			fatal := &fatalRecorder{TB: t}
			done := make(chan struct{})
			go func() {
				defer close(done)
				admin(fatal)
			}()
			<-done
			if (fatal.message != "") != test.refuse {
				t.Fatalf("admin() failure = %q, want refused %v", fatal.message, test.refuse)
			}
			if strings.Contains(fatal.message, secret) {
				t.Fatalf("admin() failure repeats the password")
			}
		})
	}
}

// fatalRecorder records a Fatalf message and stops the calling goroutine, as
// testing.T does, without failing the test that wraps it.
type fatalRecorder struct {
	testing.TB
	message string
}

func (f *fatalRecorder) Fatalf(format string, args ...any) {
	f.message = fmt.Sprintf(format, args...)
	runtime.Goexit()
}
