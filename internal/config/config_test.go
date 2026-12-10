// Package config test: strict decode, layering, validation, seeding,
// and the secrets file contract.
package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStrictDecodeRejectsUnknownKeys(t *testing.T) {
	dir := writeConfigDir(t, defaultConfigTOML+"\n[future_section]\nkey = 1\n")
	_, err := Load(dir)
	if err == nil {
		t.Fatal("unknown section must fail")
	}
	if !strings.Contains(err.Error(), "unknown config keys") ||
		!strings.Contains(err.Error(), "future_section.key") {
		t.Fatalf("wrong error: %v", err)
	}
}

func TestStrictDecodeRejectsUnknownKeyInKnownSection(t *testing.T) {
	dir := writeConfigDir(t, strings.Replace(defaultConfigTOML,
		"ttl_hours = 24", "ttl_hours = 24\nwrong_key = 2", 1))
	_, err := Load(dir)
	if err == nil || !strings.Contains(err.Error(), "cache.wrong_key") {
		t.Fatalf("wrong error: %v", err)
	}
}

func TestOperatorValuesOverrideTemplate(t *testing.T) {
	dir := writeConfigDir(t, strings.Replace(defaultConfigTOML,
		"ttl_hours = 24", "ttl_hours = 3", 1))
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Cache.TTLHours != 3 {
		t.Fatalf("operator value lost: %d", cfg.Cache.TTLHours)
	}
	if cfg.Log.MaxPageSize != 200 {
		t.Fatalf("template default lost: %d", cfg.Log.MaxPageSize)
	}
}

func TestValidationRejectsBadValues(t *testing.T) {
	dir := writeConfigDir(t, strings.Replace(defaultConfigTOML,
		"ttl_hours = 24", "ttl_hours = 0", 1))
	_, err := Load(dir)
	if err == nil || !strings.Contains(err.Error(), "ttl_hours") {
		t.Fatalf("zero ttl must fail validation: %v", err)
	}
}

func TestValidationRejectsPageSizePastClamp(t *testing.T) {
	dir := writeConfigDir(t, strings.Replace(defaultConfigTOML,
		"page_size = 100", "page_size = 200", 1))
	_, err := Load(dir)
	if err == nil || !strings.Contains(err.Error(), "page_size") {
		t.Fatalf("page size past the API clamp must fail: %v", err)
	}
}

func TestValidationRejectsInvertedLogCaps(t *testing.T) {
	dir := writeConfigDir(t, strings.Replace(defaultConfigTOML,
		"max_page_size = 200", "max_page_size = 10", 1))
	_, err := Load(dir)
	if err == nil || !strings.Contains(err.Error(), "max_page_size") {
		t.Fatalf("default page size past the cap must fail: %v", err)
	}
}

func TestDefaultsLoad(t *testing.T) {
	cfg, err := LoadDefault()
	if err != nil {
		t.Fatalf("LoadDefault: %v", err)
	}
	if cfg.Cache.TTLHours != 24 {
		t.Fatalf("ttl_hours = %d, want 24", cfg.Cache.TTLHours)
	}
	if cfg.List.DefaultLimit != 50 {
		t.Fatalf("default_limit = %d, want 50", cfg.List.DefaultLimit)
	}
	if !cfg.H1.Enabled || cfg.H1.PageSize != 100 || cfg.H1.MaxPages != 200 {
		t.Fatalf("h1 defaults wrong: %+v", cfg.H1)
	}
	if cfg.H1.ScopePaceSeconds != 1.5 || cfg.H1.HacktivityDigestLimit != 25 {
		t.Fatalf("h1 pacing defaults wrong: %+v", cfg.H1)
	}
	if cfg.Log.DefaultPageSize != 25 || cfg.Log.MaxPageSize != 200 {
		t.Fatalf("log defaults wrong: %+v", cfg.Log)
	}
}

// writeConfigDir materializes a config tree with the given content as
// its default.toml.
func writeConfigDir(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "default.toml"),
		[]byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestResolvePathsHonorsEnvOverrides(t *testing.T) {
	xdgConfig := t.TempDir()
	xdgData := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdgConfig)
	t.Setenv("XDG_DATA_HOME", xdgData)
	override := t.TempDir()
	t.Setenv("PLATA_CONFIG", override)

	paths, err := ResolvePaths()
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	if filepath.Base(paths.ConfigDir) != "config" ||
		filepath.Dir(paths.ConfigDir) != override {
		t.Fatalf("PLATA_CONFIG override lost: %s", paths.ConfigDir)
	}
	if paths.SecretsPath != filepath.Join(override, "secrets.toml") {
		t.Fatalf("secrets file not relocated with the tree: %s", paths.SecretsPath)
	}
	if paths.DataDir != filepath.Join(xdgData, "plata") {
		t.Fatalf("data dir not XDG-resolved: %s", paths.DataDir)
	}
}

// TestSeedRestoresTemplateAndLeavesOperatorFiles pins the ownership
// contract: a tampered default.toml is rewritten from the embedded
// template, an operator overlay stays byte-identical.
func TestSeedRestoresTemplateAndLeavesOperatorFiles(t *testing.T) {
	base := t.TempDir()
	paths := Paths{
		ConfigDir:   filepath.Join(base, "config"),
		SecretsPath: filepath.Join(base, "secrets.toml"),
		DataDir:     t.TempDir(),
	}
	if err := Seed(paths); err != nil {
		t.Fatalf("Seed: %v", err)
	}
	templatePath := filepath.Join(paths.ConfigDir, "default.toml")
	original, err := os.ReadFile(templatePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(templatePath, []byte("# tampered\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	overlayPath := filepath.Join(paths.ConfigDir, "20-operator.toml")
	if err := os.WriteFile(overlayPath, []byte("# operator overlay\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := Seed(paths); err != nil {
		t.Fatalf("second Seed: %v", err)
	}
	restored, err := os.ReadFile(templatePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(restored) != string(original) {
		t.Fatal("modified template not restored")
	}
	overlay, err := os.ReadFile(overlayPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(overlay) != "# operator overlay\n" {
		t.Fatal("seed touched an operator overlay")
	}
}

// TestLoadLayersOperatorFilesOverDefault pins the directory layering:
// later operator files win field-level replacement, keys only in an
// earlier file survive, and an unknown key fails naming its file.
func TestLoadLayersOperatorFilesOverDefault(t *testing.T) {
	dir := writeConfigDir(t, defaultConfigTOML)
	first := filepath.Join(dir, "10-first.toml")
	firstContent := "[cache]\nttl_hours = 12\n\n[log]\ndefault_page_size = 40\n"
	if err := os.WriteFile(first, []byte(firstContent), 0o644); err != nil {
		t.Fatal(err)
	}
	second := filepath.Join(dir, "20-second.toml")
	secondContent := "[cache]\nttl_hours = 6\n"
	if err := os.WriteFile(second, []byte(secondContent), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Cache.TTLHours != 6 {
		t.Fatalf("later operator file must win: %d", cfg.Cache.TTLHours)
	}
	if cfg.Log.DefaultPageSize != 40 {
		t.Fatalf("key only in the earlier file lost: %v", cfg.Log.DefaultPageSize)
	}

	if err := os.WriteFile(second, []byte("[cache]\nwrong_key = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err = Load(dir); err == nil {
		t.Fatal("unknown key in the second operator file must fail")
	}
}

func TestLoadRejectsMissingDefault(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "missing"))
	if err == nil {
		t.Fatal("missing config default must fail")
	}
}

func TestLoadRejectsEmptyPath(t *testing.T) {
	_, err := Load("")
	if err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("empty path must fail: %v", err)
	}
}

func TestSecretsEnforceOwnerOnly(t *testing.T) {
	dir := t.TempDir()
	content := "[h1]\nidentifier = \"user\"\ntoken = \"tok\"\n"

	loose := filepath.Join(dir, "loose.toml")
	if err := os.WriteFile(loose, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSecrets(loose); err == nil ||
		!strings.Contains(err.Error(), "600") {
		t.Fatalf("group-readable secrets must fail: %v", err)
	}

	tight := filepath.Join(dir, "tight.toml")
	if err := os.WriteFile(tight, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	secrets, err := LoadSecrets(tight)
	if err != nil {
		t.Fatalf("LoadSecrets: %v", err)
	}
	if secrets.H1.Identifier != "user" || secrets.H1.Token != "tok" {
		t.Fatalf("credentials lost: %+v", secrets.H1)
	}
	if !secrets.Complete(secrets.H1) {
		t.Fatal("complete credentials must report complete")
	}
}

func TestSecretsRejectUnknownKeysAndBlankValues(t *testing.T) {
	dir := t.TempDir()

	unknown := filepath.Join(dir, "unknown.toml")
	if err := os.WriteFile(unknown,
		[]byte("[h1]\nidentifier = \"u\"\ntoken = \"t\"\nextra = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSecrets(unknown); err == nil ||
		!strings.Contains(err.Error(), "unknown keys") {
		t.Fatalf("unknown secrets key must fail: %v", err)
	}

	blank := filepath.Join(dir, "blank.toml")
	if err := os.WriteFile(blank,
		[]byte("[h1]\nidentifier = \"u\"\ntoken = \"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	secrets, err := LoadSecrets(blank)
	if err != nil {
		t.Fatalf("LoadSecrets: %v", err)
	}
	if secrets.Complete(secrets.H1) {
		t.Fatal("blank token must not count as complete")
	}
}
