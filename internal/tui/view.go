package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/forria/plata/internal/query"
)

const minTerminalWidth = 60
const minTerminalHeight = 12

// View renders the whole terminal frame.
func (m *App) View() tea.View {
	view := tea.NewView(m.renderFrame())
	if m.theme.isPlain {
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
		return truncateDisplay(m.theme.bold(m.theme.warning,
			fmt.Sprintf("terminal too small (minimum %dx%d)", minTerminalWidth, minTerminalHeight)), m.width)
	}
	if m.overlay == overlayHelp {
		return m.renderHelp()
	}
	bodyHeight := m.bodyHeight()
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
	if m.screen == screenPrograms && m.isFilterEditing {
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
		if m.filter != "" {
			line += separator + label("SEARCH ") + m.theme.bold(m.theme.accent, sanitizeText(m.filter))
		}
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
	updated, cached := m.provenance()
	updatedText := formatDisplayTime(updated)
	if cached {
		updatedText += " CACHED"
	}
	if m.currentIsStale() {
		updatedText += " STALE"
	}
	line := m.theme.bold(m.theme.accent, "PLATA v"+version) +
		m.theme.render(m.theme.muted, "  |  ") +
		m.theme.render(m.theme.muted, "UPDATED: ") +
		m.theme.bold(m.theme.meta, updatedText)
	if m.isSpinning {
		label := "loading"
		if m.currentHasData() {
			label = "refreshing"
		}
		if !m.theme.isPlain {
			label = m.spinner.View() + " " + label
		}
		line += m.theme.render(m.theme.muted, "  |  ") + m.theme.render(m.theme.meta, label)
	}
	return truncateDisplay(line, m.width)
}

func (m *App) provenance() (time.Time, bool) {
	var raw string
	var cached bool
	switch m.screen {
	case screenPlatforms:
		raw = m.platforms.data.CheckedAt
	case screenPrograms:
		raw = m.programs.data.FetchedAt
		cached = m.programs.data.Cached
	case screenROE:
		raw = m.roe.data.FetchedAt
		cached = m.roe.data.Cached
	}
	if parsed, ok := parseStoredTimestamp(raw); ok {
		return parsed, cached
	}
	return m.currentUpdatedAt(), cached
}

func (m *App) footerLine() string {
	hint := "j/k move  enter open  r refresh  ? help  q quit"
	switch m.screen {
	case screenPlatforms:
	case screenPrograms:
		hint = "j/k move  enter roe  / search  x clear  esc back  r refresh  ? help  q quit"
		if m.filter != "" {
			hint = "j/k move  enter roe  / search  x clear  esc clear  r refresh  ? help  q quit"
		}
	case screenROE:
		hint = "j/k scroll  esc back  r refresh  ? help  q quit"
	}
	if m.isFilterEditing {
		hint = "type to search  enter apply  esc cancel"
	}
	return truncateDisplay(m.theme.render(m.theme.muted, hint), m.width)
}

func (m *App) alertLine() string {
	alert := m.alertFor(m.screen)
	text := ""
	style := m.theme.warning
	if m.screen == screenPrograms && m.filter != "" {
		text = "filter active: matching programs only; press x to clear"
	}
	if alert != nil {
		if text != "" {
			text += "  |  " + alert.text
		} else {
			text = alert.text
		}
		if alert.level == alertError {
			style = m.theme.err
		}
	}
	if text == "" {
		return ""
	}
	return truncateDisplay(m.theme.bold(style, text), m.width)
}

func (m *App) platformBody(visible int) []string {
	rows := m.visiblePlatforms()
	if len(rows) == 0 {
		if m.platforms.status == loadLoading {
			return []string{"loading platforms..."}
		}
		if m.platforms.status == loadError && !m.platforms.hasData {
			return []string{"failed to load platforms"}
		}
		return []string{"no platforms configured"}
	}
	start := m.platformOffset
	if start < 0 {
		start = 0
	}
	out := []string{
		truncateDisplay(m.theme.bold(m.theme.meta,
			"  "+cell("NAME", 11)+" "+cell("ENABLED", 8)+" "+
				cell("REACHABLE", 10)+" "+cell("AUTH", 10)), m.width),
		m.dividerLine(),
	}
	for i := start; i < len(rows) && len(out) < visible; i++ {
		row := rows[i]
		selected := i == clampCursor(m.platformCursor, len(rows))
		marker := "  "
		if selected {
			marker = "> "
		}
		line := marker + cell(platformLabelFor(row), 11) + " " +
			cell(fmt.Sprintf("%t", row.Enabled), 8) + " " +
			cell(boolText(row.Reachable), 10) + " " +
			cell(boolText(row.Authenticated), 10)
		if selected {
			line = m.theme.bold(m.theme.accent, line)
		}
		out = append(out, truncateDisplay(line, m.width))
	}
	return out
}

type tableColumn[T any] struct {
	title    string
	width    int
	minWidth int
	flexible bool
	// dropRank orders removal when columns do not fit: higher drops first,
	// zero means the column is never dropped.
	dropRank int
	value    func(T) string
}

func fitColumns[T any](columns []tableColumn[T], width int) []tableColumn[T] {
	fitted := make([]tableColumn[T], len(columns))
	copy(fitted, columns)
	for {
		total := 2
		for i := range fitted {
			total += fitted[i].width
			if i > 0 {
				total++
			}
		}
		if total <= width {
			return fitted
		}
		shrunk := false
		for i := len(fitted) - 1; i >= 0; i-- {
			if fitted[i].flexible && fitted[i].width > fitted[i].minWidth {
				fitted[i].width--
				shrunk = true
				break
			}
		}
		if shrunk {
			continue
		}
		dropIndex := -1
		dropRank := 0
		for i := range fitted {
			if fitted[i].dropRank > dropRank {
				dropRank = fitted[i].dropRank
				dropIndex = i
			}
		}
		if dropIndex < 0 {
			return fitted
		}
		fitted = append(fitted[:dropIndex], fitted[dropIndex+1:]...)
	}
}

func renderTableHeader[T any](columns []tableColumn[T]) string {
	parts := make([]string, 0, len(columns))
	for _, column := range columns {
		parts = append(parts, cell(column.title, column.width))
	}
	return "  " + strings.Join(parts, " ")
}

func renderTableRow[T any](marker string, columns []tableColumn[T], row T) string {
	parts := make([]string, 0, len(columns))
	for _, column := range columns {
		parts = append(parts, cell(column.value(row), column.width))
	}
	return marker + strings.Join(parts, " ")
}

func programColumns() []tableColumn[query.Program] {
	return []tableColumn[query.Program]{
		{
			title: "HANDLE", width: 36, minWidth: 12, flexible: true,
			value: func(program query.Program) string { return program.Handle },
		},
		{
			title: "NAME", width: 60, minWidth: 12, flexible: true,
			value: func(program query.Program) string { return stringValue(program.Name) },
		},
		{
			title: "SUBMISSION", width: 24, dropRank: 1,
			value: func(program query.Program) string { return stringValue(program.SubmissionState) },
		},
		{
			title: "BOUNTY", width: 14, dropRank: 2,
			value: func(program query.Program) string { return fmt.Sprintf("%t", program.OffersBounties) },
		},
		{
			title: "STARTED", width: 24, dropRank: 3,
			value: func(program query.Program) string {
				return formatTimestampString(stringValue(program.StartedAcceptingAt))
			},
		},
	}
}

func (m *App) programBody(visible int) []string {
	rows := m.visiblePrograms()
	if m.programs.status == loadLoading && !m.programs.hasData {
		return []string{"loading programs..."}
	}
	if len(rows) == 0 {
		if m.programs.status == loadError && !m.programs.hasData {
			return []string{"failed to load programs"}
		}
		if m.filter != "" {
			return []string{"no programs match"}
		}
		return []string{"no programs"}
	}
	start := m.programOffset
	if start < 0 {
		start = 0
	}
	columns := fitColumns(programColumns(), m.width)
	out := []string{
		truncateDisplay(m.theme.bold(m.theme.meta, renderTableHeader(columns)), m.width),
		m.dividerLine(),
	}
	for i := start; i < len(rows) && len(out) < visible; i++ {
		row := rows[i]
		selected := i == clampCursor(m.programCursor, len(rows))
		marker := "  "
		if selected {
			marker = "> "
		}
		line := renderTableRow(marker, columns, row)
		if selected {
			line = m.theme.bold(m.theme.accent, line)
		}
		out = append(out, truncateDisplay(line, m.width))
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

func scopeColumns() []tableColumn[scopeRow] {
	return []tableColumn[scopeRow]{
		{
			title: "ASSET", width: 48, minWidth: 12, flexible: true,
			value: func(asset scopeRow) string { return asset.Identifier },
		},
		{
			title: "TYPE", width: 22, dropRank: 5,
			value: func(asset scopeRow) string { return stringValue(asset.Type) },
		},
		{
			title: "BOUNTY", width: 14, dropRank: 3,
			value: func(asset scopeRow) string { return fmt.Sprintf("%t", asset.BountyEligible) },
		},
		{
			title: "SUBMIT", width: 14, dropRank: 4,
			value: func(asset scopeRow) string { return fmt.Sprintf("%t", asset.SubmissionEligible) },
		},
		{
			title: "MAX", width: 20, dropRank: 2,
			value: func(asset scopeRow) string { return stringValue(asset.MaxSeverity) },
		},
		{
			title: "INSTRUCTION", width: 48, minWidth: 12, flexible: true, dropRank: 1,
			value: func(asset scopeRow) string { return stringValue(asset.Instruction) },
		},
	}
}

func (m *App) roeLines() []string {
	if m.roe.status == loadLoading && !m.roe.hasData {
		return []string{"loading ROE..."}
	}
	if !m.roe.hasData {
		if m.roe.status == loadError {
			return []string{"failed to load ROE"}
		}
		return []string{"no ROE loaded"}
	}
	view := m.roe.data
	lines := []string{
		m.theme.bold(m.theme.accent, "Scope:"),
		"",
	}
	scope, ok := decodeRows[scopeRow](view.Scope)
	if !ok {
		lines = append(lines, "  (unable to render scope; raw data follows)", "")
		raw := ""
		if text, isText := view.Scope.(string); isText {
			raw = text
		} else if encoded, err := json.Marshal(view.Scope); err == nil {
			raw = string(encoded)
		}
		lines = append(lines, wrapText(raw, m.width-2)...)
	} else if len(scope) == 0 {
		lines = append(lines, "  (none)")
	} else {
		tableDivider := m.theme.render(m.theme.muted,
			strings.Repeat("·", max(1, m.width-1)))
		columns := fitColumns(scopeColumns(), m.width)
		lines = append(lines,
			tableDivider,
			truncateDisplay(m.theme.bold(m.theme.meta, renderTableHeader(columns)), m.width),
			tableDivider)
		for _, asset := range scope {
			line := renderTableRow("  ", columns, asset)
			lines = append(lines, truncateDisplay(line, m.width))
		}
	}
	lines = append(lines, "", m.theme.bold(m.theme.accent, "Policy:"), "")
	policyLines := wrapText(stringValue(view.Policy), m.width-2)
	for i, line := range policyLines {
		policyLines[i] = m.stylePolicyLinks(line)
	}
	lines = append(lines, policyLines...)
	return lines
}

func (m *App) stylePolicyLinks(line string) string {
	content := strings.TrimLeft(line, " ")
	if content == "" {
		return line
	}
	indent := line[:len(line)-len(content)]
	words := strings.Fields(content)
	styled := make([]string, 0, len(words))
	for _, word := range words {
		styled = append(styled, m.stylePolicyWord(word))
	}
	return indent + strings.Join(styled, " ")
}

func (m *App) stylePolicyWord(word string) string {
	prefix, link, trailing := splitLinkWord(word)
	if link == "" {
		return m.theme.render(m.theme.text, word)
	}
	styled := ""
	if prefix != "" {
		styled = m.theme.render(m.theme.text, prefix)
	}
	styled += m.theme.render(m.theme.link, link)
	if trailing != "" {
		styled += m.theme.render(m.theme.text, trailing)
	}
	return styled
}

func splitLinkWord(word string) (string, string, string) {
	trimmedLeft := strings.TrimLeft(word, "([{<'\"")
	prefix := word[:len(word)-len(trimmedLeft)]
	trimmed := strings.TrimRight(trimmedLeft, ".,;:!?)]}>'\"")
	trailing := trimmedLeft[len(trimmed):]
	var schemeEnd int
	switch {
	case strings.HasPrefix(trimmed, "https://"):
		schemeEnd = len("https://")
	case strings.HasPrefix(trimmed, "http://"):
		schemeEnd = len("http://")
	default:
		return "", "", word
	}
	if len(trimmed) <= schemeEnd {
		return "", "", word
	}
	return prefix, trimmed, trailing
}

func (m *App) roeBody(visible int) []string {
	lines := m.roeLines()
	offset := m.roeOffset
	maxOffset := len(lines) - visible
	if maxOffset < 0 {
		maxOffset = 0
	}
	if offset > maxOffset {
		offset = maxOffset
	}
	if offset < 0 {
		offset = 0
	}
	out := make([]string, 0, visible)
	for i := offset; i < len(lines) && len(out) < visible; i++ {
		out = append(out, lines[i])
	}
	return out
}

func decodeRows[T any](value any) ([]T, bool) {
	if value == nil {
		return nil, true
	}
	data, err := json.Marshal(value)
	if err == nil {
		var rows []T
		if json.Unmarshal(data, &rows) == nil {
			return rows, true
		}
	}
	if text, ok := value.(string); ok {
		var rows []T
		if json.Unmarshal([]byte(text), &rows) == nil {
			return rows, true
		}
	}
	return nil, false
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
	for paragraph := range strings.SplitSeq(normalized, "\n") {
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
	for word := range strings.FieldsSeq(text) {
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

func (m *App) currentIsStale() bool {
	switch m.screen {
	case screenPlatforms:
		return m.platforms.isStale
	case screenPrograms:
		return m.programs.isStale
	case screenROE:
		return m.roe.isStale
	}
	return false
}

func (m *App) currentHasData() bool {
	switch m.screen {
	case screenPlatforms:
		return m.platforms.hasData
	case screenPrograms:
		return m.programs.hasData
	case screenROE:
		return m.roe.hasData
	}
	return false
}

func (m *App) currentUpdatedAt() time.Time {
	switch m.screen {
	case screenPlatforms:
		return m.platforms.updatedAt
	case screenPrograms:
		return m.programs.updatedAt
	case screenROE:
		return m.roe.updatedAt
	}
	return time.Time{}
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
	sawEscape := false
	for i := 0; i < len(text); {
		if text[i] == 0x1b {
			end := skipEscapeSequence(text, i)
			builder.WriteString(text[i:end])
			sawEscape = true
			i = end
			continue
		}
		r, size := utf8.DecodeRuneInString(text[i:])
		w := lipgloss.Width(string(r))
		if used+w > limit {
			break
		}
		builder.WriteString(text[i : i+size])
		used += w
		i += size
	}
	if sawEscape {
		builder.WriteString("\x1b[0m")
	}
	builder.WriteString("...")
	return builder.String()
}
