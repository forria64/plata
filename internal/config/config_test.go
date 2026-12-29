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
	if cfg.List.DefaultLimit != 50 {
		t.Fatalf("template default lost: %d", cfg.List.DefaultLimit)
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
	if cfg.H1.ScopePaceSeconds != 1.5 {
		t.Fatalf("h1 pacing defaults wrong: %+v", cfg.H1)
	}
}

// writeConfigDir materializes a seeded config tree and then replaces
// its default.toml with the test-provided content.
func writeConfigDir(t *testing.T, content string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "config")
	if err := Seed(Paths{ConfigDir: dir}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "default.toml"),
		[]byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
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
	dir := writeConfigDir(t, defaultConfigTOML)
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

func TestDefaultThemeLoads(t *testing.T) {
	theme, err := DefaultTheme()
	if err != nil {
		t.Fatalf("DefaultTheme: %v", err)
	}
	if theme.Name != "default" || theme.SchemaVersion != themeSchemaVersion {
		t.Fatalf("default theme identity wrong: %+v", theme)
	}
	for mode, colors := range map[string]ThemeColors{"light": theme.Light, "dark": theme.Dark} {
		if colors.Link.Fg == "" || colors.Meta.Fg == "" {
			t.Fatalf("%s theme must define link and meta tokens: %+v", mode, colors)
		}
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
