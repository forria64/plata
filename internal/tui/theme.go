package tui

import (
	"os"

	"charm.land/lipgloss/v2"
)

// ThemeTokenSpec is one resolved style token before color parsing.
type ThemeTokenSpec struct {
	Fg        string
	Bg        string
	Bold      bool
	Italic    bool
	Underline bool
	Faint     bool
	Reverse   bool
}

// ThemeColors holds one background mode's semantic style tokens.
type ThemeColors struct {
	Text    ThemeTokenSpec
	Muted   ThemeTokenSpec
	Accent  ThemeTokenSpec
	Link    ThemeTokenSpec
	Meta    ThemeTokenSpec
	Info    ThemeTokenSpec
	Success ThemeTokenSpec
	Warning ThemeTokenSpec
	Error   ThemeTokenSpec
}

// ThemeSpec holds the light and dark palettes of one loaded theme.
type ThemeSpec struct {
	Light ThemeColors
	Dark  ThemeColors
}

func tokenSpec(fg string) ThemeTokenSpec {
	return ThemeTokenSpec{Fg: fg}
}

func defaultThemeSpec() ThemeSpec {
	return ThemeSpec{
		Light: ThemeColors{
			Text: tokenSpec("#2f2424"), Muted: tokenSpec("#6b5456"),
			Accent: tokenSpec("#b84b00"),
			Link:   ThemeTokenSpec{Fg: "#b03060", Underline: true},
			Meta:   tokenSpec("#7c6f64"), Info: tokenSpec("#9a3f6b"),
			Success: tokenSpec("#4f6b10"), Warning: tokenSpec("#8a5a00"),
			Error: tokenSpec("#b3261e"),
		},
		Dark: ThemeColors{
			Text: tokenSpec("#eccacc"), Muted: tokenSpec("#d4a8aa"),
			Accent: tokenSpec("#ff7001"),
			Link:   ThemeTokenSpec{Fg: "#ffa5a3", Underline: true},
			Meta:   tokenSpec("#bdae93"), Info: tokenSpec("#f79492"),
			Success: tokenSpec("#a9b665"), Warning: tokenSpec("#f0c040"),
			Error: tokenSpec("#ff5f5f"),
		},
	}
}

// Resolved fills missing mode palettes from the embedded default theme.
func (s ThemeSpec) Resolved() ThemeSpec {
	fallback := defaultThemeSpec()
	if themeColorsEmpty(s.Light) {
		s.Light = fallback.Light
	}
	if themeColorsEmpty(s.Dark) {
		s.Dark = fallback.Dark
	}
	return s
}

func themeColorsEmpty(colors ThemeColors) bool {
	return colors.Text == (ThemeTokenSpec{}) && colors.Muted == (ThemeTokenSpec{}) &&
		colors.Accent == (ThemeTokenSpec{}) && colors.Link == (ThemeTokenSpec{}) &&
		colors.Meta == (ThemeTokenSpec{}) && colors.Info == (ThemeTokenSpec{}) &&
		colors.Success == (ThemeTokenSpec{}) && colors.Warning == (ThemeTokenSpec{}) &&
		colors.Error == (ThemeTokenSpec{})
}

// Theme holds the resolved semantic styles for one TUI instance.
type Theme struct {
	isPlain bool
	text    lipgloss.Style
	muted   lipgloss.Style
	accent  lipgloss.Style
	link    lipgloss.Style
	meta    lipgloss.Style
	warning lipgloss.Style
	err     lipgloss.Style
	info    lipgloss.Style
}

func plainMode() bool {
	return os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb"
}

func styleFor(spec ThemeTokenSpec) lipgloss.Style {
	style := lipgloss.NewStyle()
	if spec.Fg != "" {
		style = style.Foreground(lipgloss.Color(spec.Fg))
	}
	if spec.Bg != "" {
		style = style.Background(lipgloss.Color(spec.Bg))
	}
	if spec.Bold {
		style = style.Bold(true)
	}
	if spec.Italic {
		style = style.Italic(true)
	}
	if spec.Underline {
		style = style.Underline(true)
	}
	if spec.Faint {
		style = style.Faint(true)
	}
	if spec.Reverse {
		style = style.Reverse(true)
	}
	return style
}

func newThemeFromSpec(spec ThemeSpec, isDark, isPlain bool) Theme {
	spec = spec.Resolved()
	colors := spec.Light
	if isDark {
		colors = spec.Dark
	}
	return Theme{
		isPlain: isPlain || plainMode(),
		text:    styleFor(colors.Text),
		muted:   styleFor(colors.Muted),
		accent:  styleFor(colors.Accent),
		link:    styleFor(colors.Link),
		meta:    styleFor(colors.Meta),
		warning: styleFor(colors.Warning),
		err:     styleFor(colors.Error),
		info:    styleFor(colors.Info),
	}
}

func (t Theme) render(style lipgloss.Style, text string) string {
	if t.isPlain {
		return text
	}
	return style.Render(text)
}

func (t Theme) bold(style lipgloss.Style, text string) string {
	if t.isPlain {
		return text
	}
	return style.Bold(true).Render(text)
}
