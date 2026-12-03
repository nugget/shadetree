package config_test

import (
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/config"
)

func TestLoad(t *testing.T) {
	t.Parallel()
	const url = "postgres://shadetree@127.0.0.1/shadetree"
	tests := []struct {
		name     string
		env      map[string]string
		wantZone string
		wantErr  string
	}{
		{
			name:     "valid",
			env:      map[string]string{config.DatabaseURLEnv: url, config.TimezoneEnv: "America/Chicago"},
			wantZone: "America/Chicago",
		},
		{
			name:    "missing database URL",
			env:     map[string]string{config.TimezoneEnv: "America/Chicago"},
			wantErr: config.DatabaseURLEnv + " is required",
		},
		{
			name:    "missing timezone",
			env:     map[string]string{config.DatabaseURLEnv: url},
			wantErr: config.TimezoneEnv + " is required",
		},
		{
			name:    "host timezone",
			env:     map[string]string{config.DatabaseURLEnv: url, config.TimezoneEnv: "Local"},
			wantErr: "IANA timezone name",
		},
		{
			name:    "unknown timezone",
			env:     map[string]string{config.DatabaseURLEnv: url, config.TimezoneEnv: "Mars/Olympus_Mons"},
			wantErr: config.TimezoneEnv + ":",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got, err := config.Load(func(key string) string { return test.env[key] })
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("Load() error = %v, want %q", err, test.wantErr)
				}
				if strings.Contains(err.Error(), url) {
					t.Fatalf("Load() error echoes the database URL: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if got.DatabaseURL != url || got.Location.String() != test.wantZone {
				t.Fatalf("Load() = %q, %v; want %q, %s", got.DatabaseURL, got.Location, url, test.wantZone)
			}
		})
	}
}

func TestLoadServe(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, listen, garage, apiListen string
		want                            config.Serve
		wantErr                         string
	}{
		{name: "defaults", want: config.Serve{Listen: "127.0.0.1:8080", GarageName: "Shadetree"}},
		{name: "API on every interface", apiListen: ":8081",
			want: config.Serve{Listen: "127.0.0.1:8080", APIListen: ":8081", GarageName: "Shadetree"}},
		{name: "API on an IPv4 address", apiListen: "0.0.0.0:8081",
			want: config.Serve{Listen: "127.0.0.1:8080", APIListen: "0.0.0.0:8081", GarageName: "Shadetree"}},
		{name: "API on an IPv6 address", apiListen: "[::]:8081",
			want: config.Serve{Listen: "127.0.0.1:8080", APIListen: "[::]:8081", GarageName: "Shadetree"}},
		{name: "API on a host name", apiListen: "api.example.com:8081", wantErr: config.APIListenEnv},
		{name: "API without a port", apiListen: "0.0.0.0", wantErr: config.APIListenEnv},
		{name: "API on port 0", apiListen: ":0", wantErr: "1 to 65535"},
		{name: "API on a service name", apiListen: ":http", wantErr: "1 to 65535"},
		{name: "API on the pages port", apiListen: ":8080", wantErr: "different port"},
		{name: "API on the pages port with a leading zero", apiListen: ":08080", wantErr: "different port"},
		{name: "pages and API ports both with leading zeros", listen: "127.0.0.1:09000", apiListen: "[::]:009000", wantErr: "different port"},
		{name: "IPv4 loopback", listen: "127.0.0.1:9000", garage: " Example Garage ", want: config.Serve{Listen: "127.0.0.1:9000", GarageName: "Example Garage"}},
		{name: "IPv6 loopback", listen: "[::1]:8080", want: config.Serve{Listen: "[::1]:8080", GarageName: "Shadetree"}},
		{name: "all interfaces", listen: ":8080", want: config.Serve{Listen: ":8080", GarageName: "Shadetree"}},
		{name: "unspecified address", listen: "0.0.0.0:8080", want: config.Serve{Listen: "0.0.0.0:8080", GarageName: "Shadetree"}},
		{name: "LAN address", listen: "192.168.1.5:8080", want: config.Serve{Listen: "192.168.1.5:8080", GarageName: "Shadetree"}},
		{name: "host name", listen: "localhost:8080", wantErr: "literal IP address"},
		{name: "no port", listen: "127.0.0.1", wantErr: config.ListenEnv},
		{name: "highest port", listen: "127.0.0.1:65535", want: config.Serve{Listen: "127.0.0.1:65535", GarageName: "Shadetree"}},
		{name: "lowest port", listen: "127.0.0.1:1", want: config.Serve{Listen: "127.0.0.1:1", GarageName: "Shadetree"}},
		{name: "empty port", listen: "127.0.0.1:", wantErr: "1 to 65535"},
		{name: "non-numeric port", listen: "127.0.0.1:abc", wantErr: "1 to 65535"},
		{name: "service name", listen: "127.0.0.1:http", wantErr: "1 to 65535"},
		{name: "signed port", listen: "127.0.0.1:+80", wantErr: "1 to 65535"},
		{name: "port 0", listen: "127.0.0.1:0", wantErr: "1 to 65535"},
		{name: "port 65536", listen: "127.0.0.1:65536", wantErr: "1 to 65535"},
		{name: "IPv6 empty port", listen: "[::1]:", wantErr: "1 to 65535"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			env := map[string]string{config.ListenEnv: test.listen, config.GarageNameEnv: test.garage, config.APIListenEnv: test.apiListen}
			got, err := config.LoadServe(func(key string) string { return env[key] })
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("LoadServe() error = %v, want %q", err, test.wantErr)
				}
				return
			}
			if err != nil || got != test.want {
				t.Fatalf("LoadServe() = %+v, %v; want %+v", got, err, test.want)
			}
		})
	}
}

func TestLoadPublicURL(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, value, want string
		wantErr           bool
	}{
		{name: "unset"},
		{name: "https host", value: "https://shadetree.example.com", want: "https://shadetree.example.com"},
		{name: "trailing slash", value: "https://shadetree.example.com/", want: "https://shadetree.example.com"},
		{name: "http with a port", value: "http://127.0.0.1:8080", want: "http://127.0.0.1:8080"},
		{name: "a path", value: "https://example.com/shadetree", wantErr: true},
		{name: "a query", value: "https://example.com/?sentinel=1", wantErr: true},
		{name: "an empty query", value: "https://example.com/?", wantErr: true},
		{name: "a fragment", value: "https://example.com/#sentinel", wantErr: true},
		{name: "an empty fragment", value: "https://example.com/#", wantErr: true},
		{name: "user info", value: "https://sentinel@example.com", wantErr: true},
		{name: "another scheme", value: "ftp://example.com", wantErr: true},
		{name: "no scheme", value: "example.com", wantErr: true},
		{name: "no host", value: "https://", wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got, err := config.LoadPublicURL(func(key string) string {
				if key == config.PublicURLEnv {
					return test.value
				}
				return ""
			})
			if test.wantErr {
				if err == nil || !strings.Contains(err.Error(), config.PublicURLEnv) ||
					strings.Contains(err.Error(), "sentinel") {
					t.Fatalf("LoadPublicURL() error = %v, want one naming %s without the value", err, config.PublicURLEnv)
				}
				return
			}
			if err != nil || got != test.want {
				t.Fatalf("LoadPublicURL() = %q, %v; want %q", got, err, test.want)
			}
		})
	}
}

// TestLoadServeDataDir checks the rules on the file store's directory, and
// that no refusal repeats the value, which may be something pasted into the
// wrong variable. Each refused value but / and // holds "sentinel" to make
// that check meaningful; those two have nothing in them to hide.
func TestLoadServeDataDir(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, dir, wantErr string
	}{
		{name: "unset"},
		{name: "a volume's mount point", dir: "/data"},
		{name: "a nested directory", dir: "/srv/shadetree/data"},
		{name: "a relative path", dir: "sentinel/data", wantErr: "absolute"},
		{name: "a path from the working directory", dir: "./sentinel", wantErr: "absolute"},
		{name: "a trailing slash", dir: "/sentinel/", wantErr: "trailing slash"},
		{name: "a repeated slash", dir: "/srv//sentinel", wantErr: "repeated slash"},
		{name: "a . element", dir: "/srv/./sentinel", wantErr: ". or .. element"},
		{name: "a .. element", dir: "/srv/../sentinel", wantErr: ". or .. element"},
		{name: "the root directory", dir: "/", wantErr: "root directory"},
		{name: "the root directory twice", dir: "//", wantErr: "repeated slash"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got, err := config.LoadServe(func(key string) string {
				if key == config.DataDirEnv {
					return test.dir
				}
				return ""
			})
			if test.wantErr != "" {
				if err == nil || !strings.HasPrefix(err.Error(), config.DataDirEnv+" ") || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("LoadServe() error = %v, want one naming %s and mentioning %q", err, config.DataDirEnv, test.wantErr)
				}
				if strings.Contains(err.Error(), "sentinel") {
					t.Fatalf("LoadServe() error %q repeats the value", err)
				}
				return
			}
			want := config.Serve{Listen: config.DefaultListen, GarageName: "Shadetree", DataDir: test.dir}
			if err != nil || got != want {
				t.Fatalf("LoadServe() = %+v, %v; want %+v", got, err, want)
			}
		})
	}
}
