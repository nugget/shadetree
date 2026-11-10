// Package config reads the settings that Shadetree's commands share from the
// environment and fails closed on missing or invalid values.
package config

import (
	"errors"
	"fmt"
	"time"
)

// Environment variable names.
const (
	DatabaseURLEnv = "SHADETREE_DATABASE_URL"
	TimezoneEnv    = "SHADETREE_TIMEZONE"
)

// Config holds the settings that `serve` and `import` share.
type Config struct {
	// DatabaseURL is the Shadetree database's connection URL. It can hold a
	// password, so it never appears in errors or logs.
	DatabaseURL string
	// Location is the garage timezone, used to read a source's naive local
	// times and dates.
	Location *time.Location
}

// Load reads the configuration through getenv, normally os.Getenv.
func Load(getenv func(string) string) (Config, error) {
	databaseURL := getenv(DatabaseURLEnv)
	if databaseURL == "" {
		return Config{}, fmt.Errorf("%s is required", DatabaseURLEnv)
	}
	location, err := loadLocation(getenv(TimezoneEnv))
	if err != nil {
		return Config{}, err
	}
	return Config{DatabaseURL: databaseURL, Location: location}, nil
}

// loadLocation requires an IANA timezone name. time.LoadLocation would read ""
// as UTC and "Local" as the host's zone, so both are refused.
func loadLocation(name string) (*time.Location, error) {
	if name == "" {
		return nil, fmt.Errorf("%s is required", TimezoneEnv)
	}
	if name == "Local" {
		return nil, errors.New(TimezoneEnv + ` must be an IANA timezone name, not "Local"`)
	}
	location, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", TimezoneEnv, err)
	}
	return location, nil
}
