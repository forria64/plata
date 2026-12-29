package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/forria/plata/internal/query"
)

const minTerminalWidth = 60
const minTerminalHeight = 10

// View renders the whole terminal frame.
func (m *App) View() tea.View {
	view := tea.NewView(m.renderFrame())
	if m.theme.plain {
		view.AltScreen = false
		view.WindowTitle = ""
	} else {
		view.AltScreen = true
		view.WindowTitle = "plata"
	}
	return view
}

func (m *App) renderFrame() string {
	if m.width <= 0 || m.height <= 0 {
		return "loading..."
	}
	if m.width < minTerminalWidth || m.height < minTerminalHeight {
		return m.theme.bold(m.theme.warning,
			fmt.Sprintf("terminal too small (minimum %dx%d)", minTerminalWidth, minTerminalHeight))
	}
	if m.overlay == overlayHelp {
		return m.renderHelp()
	}
	bodyHeight := m.bodyHeight()
	if bodyHeight < 1 {
		bodyHeight = 1
	}
	var body []string
	switch m.screen {
	case screenPlatforms:
		body = m.platformBody(bodyHeight)
	case screenPrograms:
		body = m.programBody(bodyHeight)
	case screenROE:
		body = m.roeBody(bodyHeight)
	}
	for len(body) < bodyHeight {
		body = append(body, "")
	}
	if len(body) > bodyHeight {
		body = body[:bodyHeight]
	}
	for i, line := range body {
		if !strings.ContainsRune(line, 0x1b) {
			body[i] = m.theme.render(m.theme.text, line)
		}
	}
	if m.screen == screenPrograms && m.filterEditing {
		body = renderSearchOverlay(m.theme, body, m.width, bodyHeight,
			"Search programs", m.filterInput)
	}

	lines := make([]string, 0, m.height)
	lines = append(lines, m.headerLine())
	lines = append(lines, m.dividerLine())
	lines = append(lines, m.breadcrumbLine())
	lines = append(lines, m.dividerLine())
	lines = append(lines, body...)
	lines = append(lines, m.dividerLine())
	lines = append(lines, m.footerLine())
	lines = append(lines, m.dividerLine())
	lines = append(lines, m.alertLine())
	for len(lines) < m.height {
		lines = append(lines, "")
	}
	if len(lines) > m.height {
		lines = lines[:m.height]
	}
	return strings.Join(lines, "\n")
}

func (m *App) dividerLine() string {
	return m.theme.render(m.theme.muted, strings.Repeat("·", m.width))
}

func (m *App) breadcrumbLine() string {
	label := func(text string) string {
		return m.theme.render(m.theme.muted, text)
	}
	separator := label(" | ")
	switch m.screen {
	case screenPlatforms:
		return truncateDisplay(m.theme.bold(m.theme.accent, "PLATFORMS"), m.width)
	case screenPrograms:
		line := label("PLATFORM ") +
			m.theme.bold(m.theme.accent, sanitizeText(platformLabelForName(m.platformLabel, m.platform)))
		return truncateDisplay(line, m.width)
	case screenROE:
		line := label("PLATFORM ") +
			m.theme.bold(m.theme.accent, sanitizeText(platformLabelForName(m.platformLabel, m.platform))) + separator +
			label("PROGRAM ") + m.theme.bold(m.theme.accent, sanitizeText(m.handle))
		return truncateDisplay(line, m.width)
	}
	return ""
}

func (m *App) headerLine() string {
	version := strings.TrimPrefix(m.version, "v")
	updated := m.lastUpdated()
	updatedText := formatDisplayTime(updated)
	stale := " "
	if m.isStale() {
		stale = " STALE"
	}
	line := m.theme.bold(m.theme.accent, "PLATA v"+version) +
		m.theme.render(m.theme.muted, "  |  ") +
		m.theme.render(m.theme.muted, "UPDATED: ") +
		m.theme.bold(m.theme.info, updatedText+stale)
	return truncateDisplay(line, m.width)
}

func (m *App) footerLine() string {
	hint := "j/k move  enter open  / search  r refresh  ? help  q quit"
	switch m.screen {
	case screenPlatforms:
	case screenPrograms:
		hint = "j/k move  enter roe  / search  esc back  r refresh  ? help  q quit"
	case screenROE:
		hint = "j/k scroll  esc back  r refresh  ? help  q quit"
	}
	if m.filterEditing {
		hint = "type to search  enter apply  esc cancel"
	}
	return truncateDisplay(m.theme.render(m.theme.muted, hint), m.width)
}

func (m *App) alertLine() string {
	if len(m.alerts) == 0 {
		return ""
	}
	last := m.alerts[len(m.alerts)-1]
	style := m.theme.warning
	if last.level == alertError {
		style = m.theme.err
	}
	return truncateDisplay(m.theme.bold(style, last.text), m.width)
}

func (m *App) platformBody(visible int) []string {
	rows := m.visiblePlatforms()
	if m.filterEditing {
		prefix := m.theme.bold(m.theme.accent, "search: ")
		return []string{truncateDisplay(prefix+m.filterInput, m.width)}
	}
	if len(rows) == 0 {
		if m.platforms.status == loadLoading {
			return []string{"loading platforms..."}
		}
		if m.filter != "" {
			return []string{"no platforms match"}
		}
		return []string{"no platforms configured"}
	}
	start := m.platformOffset
	if start < 0 {
		start = 0
	}
	out := []string{
		truncateDisplay(m.theme.bold(m.theme.text,
			"  NAME        ENABLED  REACHABLE  AUTH"), m.width),
		m.dividerLine(),
	}
	for i := start; i < len(rows) && len(out) < visible; i++ {
		row := rows[i]
		selected := i == clampCursor(m.platformCursor, len(rows))
		marker := "  "
		if selected {
			marker = "> "
		}
		line := marker + fmt.Sprintf("%-11s %-8t %-10s %-10s",
			sanitizeText(platformLabelFor(row)), row.Enabled,
			boolText(row.Reachable), boolText(row.Authenticated))
		if selected {
			line = m.theme.bold(m.theme.accent, line)
		}
		out = append(out, truncateDisplay(line, m.width))
	}
	return out
}

func (m *App) programBody(visible int) []string {
	rows := m.visiblePrograms()
	if m.programs.status == loadLoading && !m.programs.hasData {
		return []string{"loading programs..."}
	}
	if len(rows) == 0 {
		if m.filter != "" {
			return []string{"no programs match"}
		}
		return []string{"no programs"}
	}
	start := m.programOffset
	if start < 0 {
		start = 0
	}
	const (
		handleWidth     = 36
		nameWidth       = 60
		submissionWidth = 24
		bountyWidth     = 14
	)
	out := []string{
		truncateDisplay(m.theme.bold(m.theme.text,
			fmt.Sprintf("  %s %s %s %s %s",
				cell("HANDLE", handleWidth), cell("NAME", nameWidth),
				cell("SUBMISSION", submissionWidth), cell("BOUNTY", bountyWidth),
				"STARTED")), m.width),
		m.dividerLine(),
	}
	for i := start; i < len(rows) && len(out) < visible; i++ {
		row := rows[i]
		selected := i == clampCursor(m.programCursor, len(rows))
		marker := "  "
		if selected {
			marker = "> "
		}
		line := marker + fmt.Sprintf("%s %s %s %s %s",
			cell(row.Handle, handleWidth),
			cell(deref(row.Name), nameWidth),
			cell(deref(row.SubmissionState), submissionWidth),
			cell(fmt.Sprintf("%t", row.OffersBounties), bountyWidth),
			cell(formatTimestampString(deref(row.StartedAcceptingAt)), 24))
		if selected {
			line = m.theme.bold(m.theme.accent, line)
		}
		out = append(out, truncateDisplay(line, m.width))
	}
	if m.programs.data.Count > 0 {
		out = append(out, m.theme.render(m.theme.muted,
			fmt.Sprintf("count: %d (total matches %d)", len(rows), m.programs.data.Count)))
	}
	return out
}

func (m *App) roeBody(visible int) []string {
	if m.roe.status == loadLoading && !m.roe.hasData {
		return []string{"loading ROE..."}
	}
	if !m.roe.hasData {
		return []string{"no ROE loaded"}
	}
	view := m.roe.data
	scope := decodeRows[scopeRow](view.Scope)
	lines := []string{m.theme.bold(m.theme.accent, "Scope:"), ""}
	if len(scope) == 0 {
		lines = append(lines, "  (none)")
	} else {
		const (
			assetWidth       = 48
			typeWidth        = 22
			bountyWidth      = 14
			submitWidth      = 14
			maxSeverityWidth = 20
		)
		tableDivider := m.theme.render(m.theme.muted,
			strings.Repeat("·", max(1, m.width-1)))
		lines = append(lines,
			tableDivider,
			truncateDisplay(m.theme.bold(m.theme.text,
				fmt.Sprintf("  %s %s %s %s %s %s",
					cell("ASSET", assetWidth), cell("TYPE", typeWidth),
					cell("BOUNTY", bountyWidth), cell("SUBMIT", submitWidth),
					cell("MAX", maxSeverityWidth), "INSTRUCTION")),
				m.width),
			tableDivider)
		for _, asset := range scope {
			line := fmt.Sprintf("  %s %s %s %s %s %s",
				cell(asset.Identifier, assetWidth),
				cell(deref(asset.Type), typeWidth),
				cell(fmt.Sprintf("%t", asset.BountyEligible), bountyWidth),
				cell(fmt.Sprintf("%t", asset.SubmissionEligible), submitWidth),
				cell(deref(asset.MaxSeverity), maxSeverityWidth),
				cell(deref(asset.Instruction), m.width))
			lines = append(lines, truncateDisplay(line, m.width))
		}
	}
	lines = append(lines, "", m.theme.bold(m.theme.accent, "Policy:"), "")
	lines = append(lines, wrapText(deref(view.Policy), m.width-2)...)
	if m.toast != "" {
		lines = append([]string{m.toast}, lines...)
	}
	offset := m.roeOffset
	if offset > len(lines)-1 {
		offset = len(lines) - 1
	}
	if offset < 0 {
		offset = 0
	}
	out := make([]string, 0, visible)
	for i := offset; i < len(lines) && len(out) < visible; i++ {
		line := lines[i]
		if !strings.ContainsRune(line, 0x1b) {
			line = truncateDisplay(sanitizeText(line), m.width)
		}
		out = append(out, line)
	}
	return out
}

type scopeRow struct {
	Identifier         string  `json:"asset_identifier"`
	Type               *string `json:"asset_type"`
	BountyEligible     bool    `json:"bounty_eligible"`
	SubmissionEligible bool    `json:"submission_eligible"`
	MaxSeverity        *string `json:"max_severity"`
	Instruction        *string `json:"instruction"`
}

func decodeRows[T any](value any) []T {
	if value == nil {
		return nil
	}
	data, err := json.Marshal(value)
	if err == nil {
		var rows []T
		if json.Unmarshal(data, &rows) == nil {
			return rows
		}
	}
	if text, ok := value.(string); ok {
		var rows []T
		if json.Unmarshal([]byte(text), &rows) == nil {
			return rows
		}
	}
	return nil
}

func wrapText(text string, width int) []string {
	if text == "" {
		return []string{"  (none)"}
	}
	if width < 12 {
		width = 12
	}
	const indent = "  "
	available := width - len(indent)
	if available < 1 {
		available = 1
	}
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	lines := make([]string, 0, 1)
	for _, paragraph := range strings.Split(normalized, "\n") {
		cleaned := strings.TrimSpace(sanitizeText(paragraph))
		if cleaned == "" {
			lines = append(lines, "")
			continue
		}
		lines = append(lines, wrapParagraph(cleaned, indent, available)...)
	}
	if len(lines) == 0 {
		return []string{indent}
	}
	return lines
}

func wrapParagraph(text, indent string, available int) []string {
	lines := make([]string, 0, 1)
	current := ""
	flush := func() {
		if current != "" {
			lines = append(lines, indent+current)
			current = ""
		}
	}
	for _, word := range strings.Fields(text) {
		for lipgloss.Width(word) > available {
			if current != "" {
				flush()
			}
			chunk, rest := splitDisplayWidth(word, available)
			lines = append(lines, indent+chunk)
			word = rest
		}
		if word == "" {
			continue
		}
		if current == "" {
			current = word
			continue
		}
		if lipgloss.Width(current)+1+lipgloss.Width(word) > available {
			flush()
			current = word
			continue
		}
		current += " " + word
	}
	flush()
	return lines
}

func splitDisplayWidth(text string, width int) (string, string) {
	var builder strings.Builder
	used := 0
	for i, r := range text {
		w := lipgloss.Width(string(r))
		if used+w > width && builder.Len() > 0 {
			return builder.String(), text[i:]
		}
		builder.WriteRune(r)
		used += w
	}
	return builder.String(), ""
}

func (m *App) renderHelp() string {
	entries := m.keys.entries()
	lines := []string{m.theme.bold(m.theme.accent, "plata keys")}
	for i := m.helpOffset; i < len(entries) && len(lines) < m.height-2; i++ {
		lines = append(lines, m.theme.render(m.theme.text,
			fmt.Sprintf("  %-12s %s", entries[i].key, entries[i].desc)))
	}
	lines = append(lines, "", m.theme.render(m.theme.muted, "esc/? close help"))
	for len(lines) < m.height {
		lines = append(lines, "")
	}
	out := make([]string, 0, m.height)
	for _, line := range lines[:m.height] {
		if line != "" && !strings.ContainsRune(line, 0x1b) {
			line = m.theme.render(m.theme.text, line)
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func (m *App) isStale() bool {
	return m.platforms.stale || m.programs.stale || m.roe.stale
}

func (m *App) lastUpdated() time.Time {
	latest := m.platforms.at
	for _, candidate := range []time.Time{m.programs.at, m.roe.at} {
		if candidate.After(latest) {
			latest = candidate
		}
	}
	return latest
}

func platformLabelFor(row query.PlatformStatus) string {
	return platformLabelForName(row.DisplayName, row.Name)
}

func platformLabelForName(label, name string) string {
	if label != "" {
		return label
	}
	return name
}

func boolText(value *bool) string {
	if value == nil {
		return "null"
	}
	if *value {
		return "true"
	}
	return "false"
}

func cell(text string, width int) string {
	text = truncateDisplay(sanitizeText(text), width)
	if pad := width - lipgloss.Width(text); pad > 0 {
		text += strings.Repeat(" ", pad)
	}
	return text
}

func truncateDisplay(text string, width int) string {
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(text) <= width {
		return text
	}
	if width <= 3 {
		return strings.Repeat(" ", width)
	}
	limit := width - 3
	var builder strings.Builder
	used := 0
	for _, r := range text {
		w := lipgloss.Width(string(r))
		if used+w > limit {
			break
		}
		builder.WriteRune(r)
		used += w
	}
	builder.WriteString("...")
	return builder.String()
}
