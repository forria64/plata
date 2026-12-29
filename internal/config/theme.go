package config

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

//go:embed default_theme.toml
var defaultThemeTOML string

const themeSchemaVersion = 1

var (
	themeNamePattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	themeColorPattern = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)
)

// ThemeStyle is one styled token: a foreground color with optional
// background color and text attributes. TOML accepts either a color
// string shorthand or a table with fg/bg/bold/italic/underline/faint/reverse.
type ThemeStyle struct {
	Fg        string
	Bg        string
	Bold      bool
	Italic    bool
	Underline bool
	Faint     bool
	Reverse   bool
}

func (s *ThemeStyle) UnmarshalTOML(value any) error {
	switch typed := value.(type) {
	case string:
		// A color string replaces the whole token, including any
		// attributes inherited from an earlier layer.
		*s = ThemeStyle{Fg: typed}
		return nil
	case map[string]any:
		for key, raw := range typed {
			switch key {
			case "fg", "bg":
				text, ok := raw.(string)
				if !ok {
					return fmt.Errorf("theme style %s must be a string", key)
				}
				if key == "fg" {
					s.Fg = text
				} else {
					s.Bg = text
				}
			case "bold", "italic", "underline", "faint", "reverse":
				flag, ok := raw.(bool)
				if !ok {
					return fmt.Errorf("theme style %s must be a boolean", key)
				}
				switch key {
				case "bold":
					s.Bold = flag
				case "italic":
					s.Italic = flag
				case "underline":
					s.Underline = flag
				case "faint":
					s.Faint = flag
				case "reverse":
					s.Reverse = flag
				}
			default:
				return fmt.Errorf("unknown theme style key %q", key)
			}
		}
		return nil
	default:
		return fmt.Errorf("theme style must be a color string or table, got %T", value)
	}
}

// ThemeColors holds one background mode's semantic style tokens.
type ThemeColors struct {
	Text    ThemeStyle `toml:"text"`
	Muted   ThemeStyle `toml:"muted"`
	Accent  ThemeStyle `toml:"accent"`
	Link    ThemeStyle `toml:"link"`
	Meta    ThemeStyle `toml:"meta"`
	Warning ThemeStyle `toml:"warning"`
	Error   ThemeStyle `toml:"error"`
}

// ThemeFile is one resolved TUI theme with both background modes.
type ThemeFile struct {
	SchemaVersion int         `toml:"schema_version"`
	Name          string      `toml:"name"`
	Light         ThemeColors `toml:"light"`
	Dark          ThemeColors `toml:"dark"`
}

// ThemesDir returns the theme tree under a config directory.
func ThemesDir(configDir string) string {
	return filepath.Join(configDir, "themes")
}

// DefaultTheme decodes and validates the embedded default theme.
func DefaultTheme() (ThemeFile, error) {
	var theme ThemeFile
	if err := decodeThemeContent(defaultThemeTOML, "embedded default theme", &theme); err != nil {
		return ThemeFile{}, err
	}
	if err := validateTheme(theme, "default", "embedded default theme"); err != nil {
		return ThemeFile{}, err
	}
	return theme, nil
}

// LoadTheme resolves one theme from config/themes/<name>.toml plus
// lexicographically sorted overlay files under config/themes/<name>/.
// The base file must define schema_version, name, and a complete light
// and dark palette; overlays may omit keys to keep base values.
func LoadTheme(configDir, name string) (ThemeFile, error) {
	if !themeNamePattern.MatchString(name) {
		return ThemeFile{}, fmt.Errorf("tui.theme_name %q is not a valid theme name", name)
	}
	themesDir := ThemesDir(configDir)
	root, err := os.OpenRoot(themesDir)
	if err != nil {
		return ThemeFile{}, fmt.Errorf("opening %s: %w", themesDir, err)
	}
	defer func() { _ = root.Close() }()

	var theme ThemeFile
	baseName := name + ".toml"
	basePath := filepath.Join(themesDir, baseName)
	if _, err := root.Stat(baseName); err != nil {
		return ThemeFile{}, fmt.Errorf("reading %s: %w", basePath, err)
	}
	baseContent, err := root.ReadFile(baseName)
	if err != nil {
		return ThemeFile{}, fmt.Errorf("reading %s: %w", basePath, err)
	}
	if err := decodeThemeContent(string(baseContent), basePath, &theme); err != nil {
		return ThemeFile{}, err
	}
	sources := []string{basePath}

	overlayDir := filepath.Join(themesDir, name)
	overlayHandle, err := root.Open(name)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return ThemeFile{}, fmt.Errorf("reading %s: %w", overlayDir, err)
	}
	var overlays []string
	if err == nil {
		entries, readErr := overlayHandle.ReadDir(-1)
		closeErr := overlayHandle.Close()
		if readErr != nil {
			return ThemeFile{}, fmt.Errorf("reading %s: %w", overlayDir, readErr)
		}
		if closeErr != nil {
			return ThemeFile{}, fmt.Errorf("closing %s: %w", overlayDir, closeErr)
		}
		for _, entry := range entries {
			if entry.IsDir() || filepath.Ext(entry.Name()) != ".toml" {
				continue
			}
			overlays = append(overlays, filepath.Join(name, entry.Name()))
		}
	}
	sort.Strings(overlays)
	for _, rel := range overlays {
		path := filepath.Join(themesDir, rel)
		content, err := root.ReadFile(rel)
		if err != nil {
			return ThemeFile{}, fmt.Errorf("reading %s: %w", path, err)
		}
		if err := decodeThemeContent(string(content), path, &theme); err != nil {
			return ThemeFile{}, err
		}
		sources = append(sources, path)
	}
	if err := validateTheme(theme, name, strings.Join(sources, ", ")); err != nil {
		return ThemeFile{}, err
	}
	return theme, nil
}

func decodeThemeContent(content, label string, theme *ThemeFile) error {
	metadata, err := toml.Decode(content, theme)
	if err != nil {
		return fmt.Errorf("decoding %s: %w", label, err)
	}
	if err := strictThemeCheck(metadata); err != nil {
		return fmt.Errorf("%s: %w", label, err)
	}
	return nil
}

func strictThemeCheck(metadata toml.MetaData) error {
	keys := undecodedKeys(metadata)
	if len(keys) == 0 {
		return nil
	}
	return fmt.Errorf("unknown theme keys: %s", strings.Join(keys, ", "))
}

func validateTheme(theme ThemeFile, name, label string) error {
	if theme.SchemaVersion != themeSchemaVersion {
		return fmt.Errorf("%s: theme schema_version must be %d, got %d",
			label, themeSchemaVersion, theme.SchemaVersion)
	}
	if theme.Name != name {
		return fmt.Errorf("%s: theme name %q does not match selected theme %q",
			label, theme.Name, name)
	}
	modes := []struct {
		name   string
		colors ThemeColors
	}{
		{"light", theme.Light},
		{"dark", theme.Dark},
	}
	for _, mode := range modes {
		tokens := []struct {
			name  string
			style ThemeStyle
		}{
			{"text", mode.colors.Text},
			{"muted", mode.colors.Muted},
			{"accent", mode.colors.Accent},
			{"link", mode.colors.Link},
			{"meta", mode.colors.Meta},
			{"warning", mode.colors.Warning},
			{"error", mode.colors.Error},
		}
		for _, token := range tokens {
			if err := validateThemeStyle(label, mode.name+"."+token.name, token.style); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateThemeStyle(label, name string, style ThemeStyle) error {
	if style.Fg == "" {
		return fmt.Errorf("%s: theme %s.fg is required", label, name)
	}
	if !themeColorPattern.MatchString(style.Fg) {
		return fmt.Errorf("%s: theme %s.fg must be #rgb or #rrggbb, got %q", label, name, style.Fg)
	}
	if style.Bg != "" && !themeColorPattern.MatchString(style.Bg) {
		return fmt.Errorf("%s: theme %s.bg must be #rgb or #rrggbb, got %q", label, name, style.Bg)
	}
	return nil
}
