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
		name, listen, garage, publicURL string
		want                            config.Serve
		wantErr                         string
	}{
		{name: "defaults", want: config.Serve{Listen: "127.0.0.1:8080", GarageName: "Shadetree"}},
		{name: "IPv4 loopback", listen: "127.0.0.1:9000", garage: " Example Garage ", want: config.Serve{Listen: "127.0.0.1:9000", GarageName: "Example Garage"}},
		{name: "IPv6 loopback", listen: "[::1]:8080", want: config.Serve{Listen: "[::1]:8080", GarageName: "Shadetree"}},
		{name: "all interfaces", listen: ":8080", wantErr: "loopback"},
		{
			name: "all interfaces behind a proxy", listen: ":8080", publicURL: "https://shadetree.example.net",
			want: config.Serve{Listen: ":8080", GarageName: "Shadetree", PublicHost: "shadetree.example.net"},
		},
		{name: "unspecified address", listen: "0.0.0.0:8080", wantErr: "loopback"},
		{name: "LAN address", listen: "192.168.1.5:8080", wantErr: "loopback"},
		{name: "host name", listen: "localhost:8080", wantErr: "loopback"},
		{name: "no port", listen: "127.0.0.1", wantErr: config.ListenEnv},
		{
			name: "tailnet public URL", publicURL: "https://Shadetree.Example.ts.net/",
			want: config.Serve{Listen: "127.0.0.1:8080", GarageName: "Shadetree", PublicHost: "shadetree.example.ts.net"},
		},
		{
			name: "public URL with port", publicURL: "http://shadetree.example.ts.net:8443",
			want: config.Serve{Listen: "127.0.0.1:8080", GarageName: "Shadetree", PublicHost: "shadetree.example.ts.net"},
		},
		{name: "public URL without scheme", publicURL: "shadetree.example.ts.net", wantErr: config.PublicURLEnv},
		{name: "public URL with path", publicURL: "https://example.ts.net/shadetree", wantErr: config.PublicURLEnv},
		{name: "public URL with a user", publicURL: "https://user@example.ts.net", wantErr: config.PublicURLEnv},
		{name: "public URL of another scheme", publicURL: "ftp://example.ts.net", wantErr: config.PublicURLEnv},
		{name: "highest port", listen: "127.0.0.1:65535", want: config.Serve{Listen: "127.0.0.1:65535", GarageName: "Shadetree"}},
		{name: "lowest port", listen: "127.0.0.1:1", want: config.Serve{Listen: "127.0.0.1:1", GarageName: "Shadetree"}},
		{name: "empty port", listen: "127.0.0.1:", wantErr: "1 to 65535"},
		{name: "non-numeric port", listen: "127.0.0.1:abc", wantErr: "1 to 65535"},
		{name: "service name", listen: "127.0.0.1:http", wantErr: "1 to 65535"},
		{name: "signed port", listen: "127.0.0.1:+80", wantErr: "1 to 65535"},
		{name: "port 0", listen: "127.0.0.1:0", wantErr: "1 to 65535"},
		{name: "port 65536", listen: "127.0.0.1:65536", wantErr: "1 to 65535"},
		{name: "IPv6 empty port", listen: "[::1]:", wantErr: "1 to 65535"},
		{name: "empty port behind a proxy", listen: ":", publicURL: "https://shadetree.example.ts.net", wantErr: "1 to 65535"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			env := map[string]string{config.ListenEnv: test.listen, config.GarageNameEnv: test.garage, config.PublicURLEnv: test.publicURL}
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
