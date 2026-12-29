package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
)

func cardWidth(screenWidth int) int {
	width := screenWidth
	if width > 96 {
		width = 96
	}
	if width < 40 {
		width = screenWidth
	}
	return width
}

func cardTopLine(theme Theme, title string, width int) string {
	titleText := "─ " + sanitizeText(title) + " "
	maxTitle := width - 4
	if maxTitle < 0 {
		maxTitle = 0
	}
	titleText = truncateDisplay(titleText, maxTitle)
	fill := width - 2 - lipgloss.Width(titleText)
	if fill < 0 {
		fill = 0
	}
	return theme.bold(theme.accent, "╭"+titleText+strings.Repeat("─", fill)+"╮")
}

func cardBottomLine(theme Theme, width int) string {
	n := width - 2
	if n < 0 {
		n = 0
	}
	return theme.bold(theme.accent, "╰"+strings.Repeat("─", n)+"╯")
}

func cardContentLine(theme Theme, content string, width int) string {
	inner := width - 4
	if inner < 1 {
		inner = 1
	}
	return theme.render(theme.accent, "│ ") +
		padRight(truncateDisplay(content, inner), inner) +
		theme.render(theme.accent, " │")
}

func overlayCardLine(card string, left, cardWidth, totalWidth int) string {
	right := totalWidth - left - cardWidth
	if right < 0 {
		right = 0
	}
	return spaces(left) + card + spaces(right)
}

func spaces(count int) string {
	if count <= 0 {
		return ""
	}
	return strings.Repeat(" ", count)
}

func padRight(text string, width int) string {
	current := lipgloss.Width(text)
	if current >= width {
		return text
	}
	return text + spaces(width-current)
}

func renderSearchOverlay(theme Theme, lines []string, width, height int, title, input string) []string {
	boxW := cardWidth(width)
	searchText := truncateDisplay("Search: "+sanitizeText(input)+"_", boxW-4)
	box := []string{
		cardTopLine(theme, title, boxW),
		cardContentLine(theme, theme.render(theme.accent, searchText), boxW),
		cardContentLine(theme, theme.render(theme.muted, "enter apply  esc cancel"), boxW),
		cardBottomLine(theme, boxW),
	}
	start := (height - len(box)) / 2
	if start < 0 {
		start = 0
	}
	for len(lines) < start+len(box) {
		lines = append(lines, "")
	}
	left := (width - boxW) / 2
	if left < 0 {
		left = 0
	}
	for i, boxLine := range box {
		lines[start+i] = overlayCardLine(boxLine, left, boxW, width)
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	return lines
}
