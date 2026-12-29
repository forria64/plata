package config

import (
	"fmt"
	"os"
	"path/filepath"
)

// Paths holds every location plata reads from or writes to.
type Paths struct {
	// ConfigDir is the config tree root: the binary-owned default.toml
	// plus operator *.toml files directly under it.
	ConfigDir string
	// SecretsPath is the separate credentials file next to the config
	// tree; PLATA_CONFIG relocates it together with ConfigDir.
	SecretsPath string
	// DataDir holds the shared database. XDG-resolved, independent of
	// the config override.
	DataDir string
}

// ResolvePaths computes the three locations from the platform defaults
// and the PLATA_CONFIG override, which relocates the config tree and
// the secrets file as a unit. Nothing is created here; Seed does that.
func ResolvePaths() (Paths, error) {
	configHome, err := os.UserConfigDir()
	if err != nil {
		return Paths{}, fmt.Errorf("resolving config dir: %w", err)
	}
	base := filepath.Join(configHome, "plata")
	if override := os.Getenv("PLATA_CONFIG"); override != "" {
		base = override
	}

	dataDir, err := userDataDir()
	if err != nil {
		return Paths{}, fmt.Errorf("resolving data dir: %w", err)
	}

	paths := Paths{
		ConfigDir:   filepath.Join(base, "config"),
		SecretsPath: filepath.Join(base, "secrets.toml"),
		DataDir:     filepath.Join(dataDir, "plata"),
	}
	return paths, nil
}

// userDataDir mirrors the XDG data-home resolution Go's UserConfigDir
// applies to config-home: XDG_DATA_HOME when set, else ~/.local/share.
func userDataDir() (string, error) {
	if dataHome := os.Getenv("XDG_DATA_HOME"); dataHome != "" {
		return dataHome, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolving home dir: %w", err)
	}
	return filepath.Join(home, ".local", "share"), nil
}

// Seed materializes the binary-owned default layer on disk,
// unconditionally, every startup: the embedded config template into
// <ConfigDir>/default.toml and the embedded theme into
// <ConfigDir>/themes/default.toml. Operator files, meaning anything
// else under the config and theme directories, are never touched.
//
// The write is atomic: the content lands in a unique temp file next to
// the target, is flushed and closed, then renamed over it, so a
// concurrent reader never observes a torn base file.
func Seed(paths Paths) error {
	themesDir := ThemesDir(paths.ConfigDir)
	for _, dir := range []string{paths.ConfigDir, themesDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("creating %s: %w", dir, err)
		}
	}
	if err := writeBase(filepath.Join(paths.ConfigDir, "default.toml"),
		[]byte(defaultConfigTOML)); err != nil {
		return err
	}
	return writeBase(filepath.Join(themesDir, "default.toml"), []byte(defaultThemeTOML))
}

// writeBase replaces the file at path atomically.
func writeBase(path string, content []byte) error {
	dir := filepath.Dir(path)
	temp, err := os.CreateTemp(dir, ".plata-base-*")
	if err != nil {
		return fmt.Errorf("seeding %s: %w", path, err)
	}
	tempName := temp.Name()
	cleanup := func() {
		_ = temp.Close()
		_ = os.Remove(tempName)
	}
	if err := temp.Chmod(0o644); err != nil {
		cleanup()
		return fmt.Errorf("seeding %s: %w", path, err)
	}
	if _, err := temp.Write(content); err != nil {
		cleanup()
		return fmt.Errorf("seeding %s: %w", path, err)
	}
	if err := temp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("seeding %s: %w", path, err)
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(tempName)
		return fmt.Errorf("seeding %s: %w", path, err)
	}
	if err := os.Rename(tempName, path); err != nil {
		_ = os.Remove(tempName)
		return fmt.Errorf("replacing %s: %w", path, err)
	}
	return nil
}
