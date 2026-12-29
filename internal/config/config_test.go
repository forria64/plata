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
	dir := writeSeededConfigDir(t)
	writeConfigFile(t, filepath.Join(dir, "10-unknown.toml"),
		"[future_section]\nkey = 1\n")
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
	dir := writeSeededConfigDir(t)
	writeConfigFile(t, filepath.Join(dir, "10-unknown.toml"),
		"[cache]\nttl_hours = 24\nwrong_key = 2\n")
	_, err := Load(dir)
	if err == nil || !strings.Contains(err.Error(), "cache.wrong_key") {
		t.Fatalf("wrong error: %v", err)
	}
}

func TestOperatorValuesOverrideTemplate(t *testing.T) {
	dir := writeSeededConfigDir(t)
	writeConfigFile(t, filepath.Join(dir, "10-operator.toml"),
		"[cache]\nttl_hours = 3\n")
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Cache.TTLHours != 3 {
		t.Fatalf("operator value lost: %d", cfg.Cache.TTLHours)
	}
	if cfg.H1.PageSize < 1 || cfg.H1.PageSize > 100 {
		t.Fatalf("template page size outside API clamp: %d", cfg.H1.PageSize)
	}
}

func TestValidationRejectsBadValues(t *testing.T) {
	dir := writeSeededConfigDir(t)
	writeConfigFile(t, filepath.Join(dir, "10-bad.toml"),
		"[cache]\nttl_hours = 0\n")
	_, err := Load(dir)
	if err == nil || !strings.Contains(err.Error(), "ttl_hours") {
		t.Fatalf("zero ttl must fail validation: %v", err)
	}
}

func TestValidationRejectsPageSizePastClamp(t *testing.T) {
	dir := writeSeededConfigDir(t)
	writeConfigFile(t, filepath.Join(dir, "10-bad.toml"),
		"[h1]\npage_size = 200\n")
	_, err := Load(dir)
	if err == nil || !strings.Contains(err.Error(), "page_size") {
		t.Fatalf("page size past the API clamp must fail: %v", err)
	}
}

func TestValidationRejectsFastScopePace(t *testing.T) {
	dir := writeSeededConfigDir(t)
	writeConfigFile(t, filepath.Join(dir, "10-bad.toml"),
		"[h1]\nscope_pace_seconds = 0.5\n")
	_, err := Load(dir)
	if err == nil || !strings.Contains(err.Error(), "scope_pace_seconds") {
		t.Fatalf("scope pace above the 50/min rate must fail: %v", err)
	}
}

func TestDefaultsLoad(t *testing.T) {
	cfg, err := LoadDefault()
	if err != nil {
		t.Fatalf("LoadDefault: %v", err)
	}
	if cfg.Cache.TTLHours <= 0 || cfg.List.DefaultLimit <= 0 {
		t.Fatalf("read defaults must be positive: cache=%d list=%d",
			cfg.Cache.TTLHours, cfg.List.DefaultLimit)
	}
	if !cfg.H1.Enabled || cfg.H1.PageSize < 1 || cfg.H1.PageSize > 100 ||
		cfg.H1.MaxPages <= 0 || cfg.H1.ScopePaceSeconds <= 0 {
		t.Fatalf("h1 defaults outside validated bounds: %+v", cfg.H1)
	}
}

func writeSeededConfigDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "config")
	if err := Seed(Paths{ConfigDir: dir}); err != nil {
		t.Fatal(err)
	}
	return dir
}

func writeConfigFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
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
	themePath := filepath.Join(ThemesDir(paths.ConfigDir), "default.toml")
	if _, err := os.Stat(themePath); err != nil {
		t.Fatalf("Seed must write the default theme: %v", err)
	}
	if err := os.WriteFile(templatePath, []byte("# tampered\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(themePath, []byte("# tampered theme\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	overlayPath := filepath.Join(paths.ConfigDir, "20-operator.toml")
	if err := os.WriteFile(overlayPath, []byte("# operator overlay\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	themeOverlayPath := filepath.Join(ThemesDir(paths.ConfigDir), "default", "10-operator.toml")
	if err := os.MkdirAll(filepath.Dir(themeOverlayPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(themeOverlayPath, []byte("# theme overlay\n"), 0o644); err != nil {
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
	restoredTheme, err := os.ReadFile(themePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(restoredTheme) != defaultThemeTOML {
		t.Fatal("modified theme template not restored")
	}
	themeOverlay, err := os.ReadFile(themeOverlayPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(themeOverlay) != "# theme overlay\n" {
		t.Fatal("seed touched a theme overlay")
	}
}

// TestLoadLayersOperatorFilesOverDefault pins the directory layering:
// later operator files win field-level replacement, keys only in an
// earlier file survive, and an unknown key fails naming its file.
func TestLoadLayersOperatorFilesOverDefault(t *testing.T) {
	dir := writeSeededConfigDir(t)
	first := filepath.Join(dir, "10-first.toml")
	firstContent := "[cache]\nttl_hours = 12\n\n[list]\ndefault_limit = 40\n"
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
	if cfg.List.DefaultLimit != 40 {
		t.Fatalf("key only in the earlier file lost: %v", cfg.List.DefaultLimit)
	}

	if err := os.WriteFile(second, []byte("[cache]\nwrong_key = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err = Load(dir); err == nil ||
		!strings.Contains(err.Error(), "20-second.toml") {
		t.Fatalf("unknown key in the second operator file must fail naming its file: %v", err)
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
	if !secrets.H1.Complete() {
		t.Fatal("complete credentials must report complete")
	}
	ownerReadOnly := filepath.Join(dir, "owner-read-only.toml")
	if err := os.WriteFile(ownerReadOnly, []byte(content), 0o400); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSecrets(ownerReadOnly); err != nil {
		t.Fatalf("owner-only 0400 permissions must pass: %v", err)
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
	if secrets.H1.Complete() {
		t.Fatal("blank token must not count as complete")
	}
	whitespace := filepath.Join(dir, "whitespace.toml")
	if err := os.WriteFile(whitespace,
		[]byte("[h1]\nidentifier = \"u\"\ntoken = \"   \"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	secrets, err = LoadSecrets(whitespace)
	if err != nil {
		t.Fatalf("LoadSecrets whitespace: %v", err)
	}
	if secrets.H1.Complete() {
		t.Fatal("whitespace token must not count as complete")
	}
	noIdentifier := filepath.Join(dir, "no-identifier.toml")
	if err := os.WriteFile(noIdentifier,
		[]byte("[h1]\ntoken = \"t\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	secrets, err = LoadSecrets(noIdentifier)
	if err != nil {
		t.Fatalf("LoadSecrets no identifier: %v", err)
	}
	if secrets.H1.Complete() {
		t.Fatal("missing identifier must not count as complete")
	}
}

func TestDefaultThemeLoads(t *testing.T) {
	if _, err := DefaultTheme(); err != nil {
		t.Fatalf("DefaultTheme: %v", err)
	}
}

func TestLoadThemeOverlayOrderAndBaseInheritance(t *testing.T) {
	dir := writeSeededConfigDir(t)
	overlayDir := filepath.Join(ThemesDir(dir), "default")
	writeConfigFile(t, filepath.Join(overlayDir, "10-first.toml"),
		"[dark]\ntext = \"#111111\"\naccent = \"#123456\"\n"+
			"link = { fg = \"#333333\", underline = true }\nmeta = \"#444444\"\n")
	writeConfigFile(t, filepath.Join(overlayDir, "20-second.toml"),
		"[dark]\ntext = \"#222222\"\n")

	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Theme.Dark.Text.Fg != "#222222" {
		t.Fatalf("later theme overlay must win: %q", cfg.Theme.Dark.Text.Fg)
	}
	if cfg.Theme.Dark.Accent.Fg != "#123456" {
		t.Fatalf("earlier-only overlay key lost: %q", cfg.Theme.Dark.Accent.Fg)
	}
	if cfg.Theme.Dark.Link.Fg != "#333333" || !cfg.Theme.Dark.Link.Underline {
		t.Fatalf("link overlay lost: %+v", cfg.Theme.Dark.Link)
	}
	if cfg.Theme.Dark.Meta.Fg != "#444444" {
		t.Fatalf("meta overlay lost: %q", cfg.Theme.Dark.Meta.Fg)
	}
	if cfg.Theme.Light.Text.Fg == "" {
		t.Fatal("unrelated mode lost its base theme colors")
	}
}

func TestLoadThemeStringReplacesTokenAttributes(t *testing.T) {
	dir := writeSeededConfigDir(t)
	overlayDir := filepath.Join(ThemesDir(dir), "default")
	writeConfigFile(t, filepath.Join(overlayDir, "10-first.toml"),
		"[dark]\nlink = { fg = \"#333333\", underline = true }\n")
	writeConfigFile(t, filepath.Join(overlayDir, "20-second.toml"),
		"[dark]\nlink = \"#444444\"\n")
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Theme.Dark.Link.Fg != "#444444" {
		t.Fatalf("later string color must win: %+v", cfg.Theme.Dark.Link)
	}
	if cfg.Theme.Dark.Link.Underline {
		t.Fatalf("string color must replace token attributes: %+v", cfg.Theme.Dark.Link)
	}
}

func TestLoadThemeRejectsIncompleteCustomTheme(t *testing.T) {
	dir := writeSeededConfigDir(t)
	writeConfigFile(t, filepath.Join(ThemesDir(dir), "custom.toml"),
		"schema_version = 1\nname = \"custom\"\n")
	writeConfigFile(t, filepath.Join(dir, "10-theme.toml"),
		"[tui]\ntheme_name = \"custom\"\n")
	_, err := Load(dir)
	if err == nil || !strings.Contains(err.Error(), "light.text.fg is required") {
		t.Fatalf("custom theme without tokens must fail: %v", err)
	}
}

func TestLoadThemeRejectsMissingCustomThemeName(t *testing.T) {
	dir := writeSeededConfigDir(t)
	writeConfigFile(t, filepath.Join(ThemesDir(dir), "custom.toml"),
		"schema_version = 1\n")
	writeConfigFile(t, filepath.Join(dir, "10-theme.toml"),
		"[tui]\ntheme_name = \"custom\"\n")
	_, err := Load(dir)
	if err == nil || !strings.Contains(err.Error(), "theme name \"\"") {
		t.Fatalf("missing custom theme name must name the missing value: %v", err)
	}
}

func TestLoadThemeRejectsUnknownKeysAndInvalidColor(t *testing.T) {
	dir := writeSeededConfigDir(t)
	overlayDir := filepath.Join(ThemesDir(dir), "default")
	writeConfigFile(t, filepath.Join(overlayDir, "10-bad.toml"),
		"[dark]\nunexpected = 1\n")
	_, err := Load(dir)
	if err == nil || !strings.Contains(err.Error(), "unknown theme keys") ||
		!strings.Contains(err.Error(), "dark.unexpected") {
		t.Fatalf("unknown theme key must fail: %v", err)
	}

	invalidDir := writeSeededConfigDir(t)
	invalidOverlay := filepath.Join(ThemesDir(invalidDir), "default", "10-bad.toml")
	writeConfigFile(t, invalidOverlay, "[dark]\ntext = \"red\"\n")
	_, err = Load(invalidDir)
	if err == nil || !strings.Contains(err.Error(), "dark.text.fg") ||
		!strings.Contains(err.Error(), "10-bad.toml") {
		t.Fatalf("invalid theme color must fail naming the source: %v", err)
	}
}

func TestLoadThemeRejectsNameMismatchAndMissingFile(t *testing.T) {
	dir := writeSeededConfigDir(t)
	overlayDir := filepath.Join(ThemesDir(dir), "default")
	writeConfigFile(t, filepath.Join(overlayDir, "10-name.toml"), "name = \"other\"\n")
	_, err := Load(dir)
	if err == nil || !strings.Contains(err.Error(), "does not match selected theme") {
		t.Fatalf("theme name mismatch must fail: %v", err)
	}

	missingDir := writeSeededConfigDir(t)
	writeConfigFile(t, filepath.Join(missingDir, "10-theme.toml"),
		"[tui]\ntheme_name = \"missing\"\n")
	_, err = Load(missingDir)
	if err == nil || !strings.Contains(err.Error(), "missing.toml") {
		t.Fatalf("missing theme file must fail: %v", err)
	}
}

func TestValidationRejectsBadTUIValues(t *testing.T) {
	cases := []struct {
		name    string
		overlay string
		want    string
	}{
		{name: "theme mode", overlay: "[tui]\ntheme = \"neon\"\n", want: "tui.theme"},
		{name: "theme name", overlay: "[tui]\ntheme_name = \"../evil\"\n", want: "tui.theme_name"},
		{name: "non loopback listen", overlay: "[tui]\nssh_listen = \"0.0.0.0:23235\"\n", want: "loopback"},
		{name: "bad port", overlay: "[tui]\nssh_listen = \"127.0.0.1:99999\"\n", want: "1-65535"},
		{name: "relative host key", overlay: "[tui]\nssh_host_key_path = \"relative/key\"\n", want: "ssh_host_key_path"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			dir := writeSeededConfigDir(t)
			writeConfigFile(t, filepath.Join(dir, "10-test.toml"), testCase.overlay)
			_, err := Load(dir)
			if err == nil || !strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("bad TUI value must fail with %q: %v", testCase.want, err)
			}
		})
	}
}

func TestValidationGatesSSHFieldsOnServiceEnabled(t *testing.T) {
	cases := []struct {
		name    string
		overlay string
	}{
		{name: "tui disabled", overlay: "[tui]\nenabled = false\nssh_host_key_path = \"relative/key\"\n"},
		{name: "ssh disabled host key", overlay: "[tui]\nssh_enabled = false\nssh_host_key_path = \"relative/key\"\n"},
		{name: "ssh disabled listen", overlay: "[tui]\nssh_enabled = false\nssh_listen = \"0.0.0.0:1\"\n"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			dir := writeSeededConfigDir(t)
			writeConfigFile(t, filepath.Join(dir, "10-test.toml"), testCase.overlay)
			if _, err := Load(dir); err != nil {
				t.Fatalf("disabled SSH service must not validate SSH fields: %v", err)
			}
		})
	}
}
