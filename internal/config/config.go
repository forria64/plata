// Package config loads the plata TOML configuration with strict key
// checking and validates every value before the process touches the
// network.
//
// Loading is layered: the embedded defaults decode first, then the
// binary-owned default.toml, then every operator *.toml directly under
// the config directory decodes on top in lexicographic order, so a key
// the operator removed keeps its base value and a key set by a later
// operator file wins. Any key a file carries that the struct does not
// know fails startup and names the offending key and section. Platform
// credentials never live in this tree; they load from the separate
// secrets file (secrets.go).
package config

import (
	_ "embed"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
)

//go:embed default_config.toml
var defaultConfigTOML string

// minimumScopePaceSeconds keeps structured-scope requests at or below
// the API ceiling of 50 requests per minute.
const minimumScopePaceSeconds = 60.0 / 50.0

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
}

// MCPConfig gates the MCP stdio service in the default supervisor.
type MCPConfig struct {
	Enabled bool `toml:"enabled"`
}

// TUIConfig gates the terminal browser and its loopback SSH transport.
type TUIConfig struct {
	Enabled        bool   `toml:"enabled"`
	Theme          string `toml:"theme"`
	ThemeName      string `toml:"theme_name"`
	SSHEnabled     bool   `toml:"ssh_enabled"`
	SSHListen      string `toml:"ssh_listen"`
	SSHHostKeyPath string `toml:"ssh_host_key_path"`
}

// Config is the full configuration. Treat it as read-only after Load
// returns; the server shares one instance for the process lifetime.
type Config struct {
	Cache CacheConfig `toml:"cache"`
	List  ListConfig  `toml:"list"`
	H1    H1Config    `toml:"h1"`
	MCP   MCPConfig   `toml:"mcp"`
	TUI   TUIConfig   `toml:"tui"`
	Theme ThemeFile   `toml:"-"`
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
	theme, err := DefaultTheme()
	if err != nil {
		return nil, err
	}
	cfg.Theme = theme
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
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	theme, err := LoadTheme(dir, cfg.TUI.ThemeName)
	if err != nil {
		return nil, err
	}
	cfg.Theme = theme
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
	keys := undecodedKeys(metadata)
	if len(keys) == 0 {
		return nil
	}
	return fmt.Errorf("unknown config keys: %s", strings.Join(keys, ", "))
}

func undecodedKeys(metadata toml.MetaData) []string {
	undecoded := metadata.Undecoded()
	if len(undecoded) == 0 {
		return nil
	}
	keys := make([]string, 0, len(undecoded))
	for _, key := range undecoded {
		keys = append(keys, strings.Join(key, "."))
	}
	return keys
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
	if !math.IsNaN(c.H1.ScopePaceSeconds) && !math.IsInf(c.H1.ScopePaceSeconds, 0) &&
		c.H1.ScopePaceSeconds > 0 && c.H1.ScopePaceSeconds < minimumScopePaceSeconds {
		errs = append(errs, fmt.Errorf(
			"h1.scope_pace_seconds must be at least %.1f to stay within 50 requests per minute, got %v",
			minimumScopePaceSeconds, c.H1.ScopePaceSeconds))
	}

	switch c.TUI.Theme {
	case "auto", "light", "dark":
	default:
		errs = append(errs, fmt.Errorf("tui.theme must be auto, light, or dark, got %q", c.TUI.Theme))
	}
	if !themeNamePattern.MatchString(c.TUI.ThemeName) {
		errs = append(errs, fmt.Errorf(
			"tui.theme_name must match %s, got %q", themeNamePattern, c.TUI.ThemeName))
	}
	serviceEnabled := c.TUI.Enabled && c.TUI.SSHEnabled
	if serviceEnabled {
		host, portText, err := net.SplitHostPort(c.TUI.SSHListen)
		if err != nil {
			errs = append(errs, fmt.Errorf("tui.ssh_listen %q is not host:port", c.TUI.SSHListen))
		} else {
			port, portErr := strconv.Atoi(portText)
			if portErr != nil || port < 1 || port > 65535 {
				errs = append(errs, fmt.Errorf("tui.ssh_listen port must be 1-65535, got %q", portText))
			}
			if !isLoopbackListenHost(host) {
				errs = append(errs, fmt.Errorf(
					"tui.ssh_listen host must be loopback while SSH auth is disabled, got %q", host))
			}
		}
		if _, err := HostKeyPath(c.TUI.SSHHostKeyPath); err != nil {
			errs = append(errs, fmt.Errorf("tui.%w", err))
		}
	}

	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

func isLoopbackListenHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// HostKeyPath is the canonical tui.ssh_host_key_path validator shared by
// config validation and the SSH wiring. Empty means the default path
// under the data directory.
func HostKeyPath(configured string) (string, error) {
	if configured == "" {
		return "", nil
	}
	if strings.TrimSpace(configured) != configured {
		return "", fmt.Errorf("ssh_host_key_path must not have surrounding whitespace, got %q", configured)
	}
	if strings.ContainsRune(configured, '\x00') {
		return "", fmt.Errorf("ssh_host_key_path contains a NUL byte")
	}
	if strings.ContainsRune(configured, '$') {
		return "", fmt.Errorf("ssh_host_key_path must not contain '$': %q", configured)
	}
	if !filepath.IsAbs(configured) {
		return "", fmt.Errorf("ssh_host_key_path must be absolute, got %q", configured)
	}
	clean := filepath.Clean(configured)
	if clean != configured {
		return "", fmt.Errorf("ssh_host_key_path must be clean, got %q", configured)
	}
	if clean == string(filepath.Separator) {
		return "", fmt.Errorf("ssh_host_key_path must name a file, not a directory root")
	}
	return clean, nil
}
