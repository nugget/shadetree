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
