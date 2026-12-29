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
	Warning ThemeTokenSpec
	Error   ThemeTokenSpec
}

// ThemeSpec holds the light and dark palettes of one loaded theme.
type ThemeSpec struct {
	Light ThemeColors
	Dark  ThemeColors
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
