// Package config loads the plata TOML configuration with strict key
// checking and validates every value before the process touches the
// network.
//
// Loading is layered: the binary-owned default.toml decodes first, then
// every operator *.toml directly under the config directory decodes on
// top in lexicographic order, so a key the operator removed keeps its
// base value and a key set by a later operator file wins. Any key a
// file carries that the struct does not know fails startup and names
// the offending key and section. Platform credentials never live in
// this tree; they load from the separate secrets file (secrets.go).
package config

import (
	_ "embed"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

//go:embed default_config.toml
var defaultConfigTOML string

// CacheConfig bounds the lazy TTL cache.
type CacheConfig struct {
	TTLHours int `toml:"ttl_hours"`
}

// ListConfig bounds the program list tool.
type ListConfig struct {
	DefaultLimit int `toml:"default_limit"`
}

// H1Config bounds and tunes the HackerOne platform client.
type H1Config struct {
	// Enabled gates tool registration and live health probing.
	Enabled bool `toml:"enabled"`
	// RequestTimeoutSeconds bounds one HTTP request.
	RequestTimeoutSeconds float64 `toml:"request_timeout_seconds"`
	// PageSize is the page[size] value; the API clamps it to 1-100.
	PageSize int `toml:"page_size"`
	// MaxPages is the hard pagination ceiling; exhausting it fails
	// loudly instead of truncating.
	MaxPages int `toml:"max_pages"`
	// ScopePaceSeconds spaces structured-scope requests (50/min limit).
	ScopePaceSeconds float64 `toml:"scope_pace_seconds"`
	// HacktivityDigestLimit caps the disclosed-report digest in an ROE
	// document.
	HacktivityDigestLimit int `toml:"hacktivity_digest_limit"`
}

// LogConfig bounds the engagement-log reads.
type LogConfig struct {
	DefaultPageSize int `toml:"default_page_size"`
	MaxPageSize     int `toml:"max_page_size"`
}

// Config is the full configuration. Treat it as read-only after Load
// returns; the server shares one instance for the process lifetime.
type Config struct {
	Cache CacheConfig `toml:"cache"`
	List  ListConfig  `toml:"list"`
	H1    H1Config    `toml:"h1"`
	Log   LogConfig   `toml:"log"`
}

// LoadDefault decodes the embedded template alone; the server layer's
// test harness uses it to build a fully-default config without touching
// the filesystem.
func LoadDefault() (*Config, error) {
	cfg := &Config{}
	if err := toml.Unmarshal([]byte(defaultConfigTOML), cfg); err != nil {
		return nil, fmt.Errorf("decoding embedded defaults: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Load reads the config tree layered over the embedded defaults and
// validates the result. The binary-owned default.toml must exist under
// dir; first-run seeding creates it before Load runs. Every operator
// *.toml directly under dir decodes on top in lexicographic order,
// later files winning field-level replacement, and nested directories
// are ignored. An empty dir fails loudly.
func Load(dir string) (*Config, error) {
	if dir == "" {
		return nil, errors.New("config dir is empty; set PLATA_CONFIG or allow first-run seeding")
	}

	cfg := &Config{}
	if err := toml.Unmarshal([]byte(defaultConfigTOML), cfg); err != nil {
		return nil, fmt.Errorf("decoding embedded defaults: %w", err)
	}

	defaultPath := filepath.Join(dir, "default.toml")
	if _, err := os.Stat(defaultPath); err != nil {
		return nil, fmt.Errorf("reading %s: %w", defaultPath, err)
	}
	files, err := operatorFiles(dir)
	if err != nil {
		return nil, err
	}
	paths := append([]string{defaultPath}, files...)
	for _, path := range paths {
		metadata, err := toml.DecodeFile(path, cfg)
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", path, err)
		}
		if err := strictCheck(metadata); err != nil {
			return nil, err
		}
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// operatorFiles lists the operator *.toml files directly under dir in
// lexicographic order, excluding the binary-owned default.toml. Nested
// directories are ignored.
func operatorFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", dir, err)
	}
	var files []string
	for _, entry := range entries {
		if entry.IsDir() || entry.Name() == "default.toml" {
			continue
		}
		if filepath.Ext(entry.Name()) != ".toml" {
			continue
		}
		files = append(files, filepath.Join(dir, entry.Name()))
	}
	return files, nil
}

func strictCheck(metadata toml.MetaData) error {
	undecoded := metadata.Undecoded()
	if len(undecoded) == 0 {
		return nil
	}
	keys := make([]string, 0, len(undecoded))
	for _, key := range undecoded {
		keys = append(keys, strings.Join(key, "."))
	}
	return fmt.Errorf("unknown config keys: %s", strings.Join(keys, ", "))
}

// Validate rejects values that would make the tools misbehave: zero or
// negative limits, and a page size past the API's documented clamp.
func (c *Config) Validate() error {
	var errs []error

	positiveInt := func(section, key string, value int) {
		if value <= 0 {
			errs = append(errs, fmt.Errorf("%s.%s must be positive, got %d",
				section, key, value))
		}
	}
	positiveFloat := func(section, key string, value float64) {
		if value <= 0 || math.IsNaN(value) || math.IsInf(value, 0) {
			errs = append(errs, fmt.Errorf(
				"%s.%s must be positive and finite, got %v", section, key, value))
		}
	}

	positiveInt("cache", "ttl_hours", c.Cache.TTLHours)
	positiveInt("list", "default_limit", c.List.DefaultLimit)

	positiveFloat("h1", "request_timeout_seconds", c.H1.RequestTimeoutSeconds)
	positiveInt("h1", "page_size", c.H1.PageSize)
	if c.H1.PageSize > 100 {
		errs = append(errs, fmt.Errorf(
			"h1.page_size exceeds the API clamp of 100, got %d", c.H1.PageSize))
	}
	positiveInt("h1", "max_pages", c.H1.MaxPages)
	positiveFloat("h1", "scope_pace_seconds", c.H1.ScopePaceSeconds)
	positiveInt("h1", "hacktivity_digest_limit", c.H1.HacktivityDigestLimit)

	positiveInt("log", "default_page_size", c.Log.DefaultPageSize)
	positiveInt("log", "max_page_size", c.Log.MaxPageSize)
	if c.Log.DefaultPageSize > c.Log.MaxPageSize {
		errs = append(errs, fmt.Errorf(
			"log.default_page_size %d exceeds log.max_page_size %d",
			c.Log.DefaultPageSize, c.Log.MaxPageSize))
	}

	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}
