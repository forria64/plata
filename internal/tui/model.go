// Package tui implements the read-only plata terminal browser.
package tui

import (
	"context"
	"fmt"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"

	"github.com/forria/plata/internal/query"
)

// Service is the read-only data port consumed by the TUI model. It is
// satisfied by *query.Service, so the TUI and the MCP tools share one
// read path.
type Service interface {
	Platforms(ctx context.Context) (query.PlatformList, error)
	Programs(ctx context.Context, platform string, filters query.ProgramFilters) (
		query.ProgramList, error)
	ROE(ctx context.Context, platform, handle string) (query.ROEView, error)
}

type screenID int

const (
	screenPlatforms screenID = iota + 1
	screenPrograms
	screenROE
)

type alertLevel int

const (
	alertWarning alertLevel = iota + 1
	alertError
)

type alert struct {
	level alertLevel
	text  string
}

type overlayID int

const (
	overlayNone overlayID = iota
	overlayHelp
)

// Options tunes one TUI program instance.
type Options struct {
	Version   string
	ThemeMode string
	Theme     ThemeSpec
	PlainMode bool
}

// App is the root Bubble Tea model.
type App struct {
	svc      Service
	theme    Theme
	width    int
	height   int
	screen   screenID
	overlay  overlayID
	keys     keyMap
	version  string
	gen      uint64
	ctx      context.Context
	cancel   context.CancelFunc
	spinner  spinner.Model
	spinning bool

	platforms loadState[query.PlatformList]
	programs  loadState[query.ProgramList]
	roe       loadState[query.ROEView]

	platform       string
	platformLabel  string
	handle         string
	platformCursor int
	platformOffset int
	programCursor  int
	programOffset  int
	roeOffset      int

	filter        string
	filterEditing bool
	filterInput   string

	alerts     []alert
	helpOffset int
	toast      string
}

// NewModel builds the root model with the given service and options.
func NewModel(svc Service, opts Options) *App {
	version := opts.Version
	if version == "" {
		version = "0.0.0"
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &App{
		svc:       svc,
		theme:     newThemeFromSpec(opts.Theme, opts.ThemeMode, opts.PlainMode),
		keys:      defaultKeys(),
		version:   version,
		ctx:       ctx,
		cancel:    cancel,
		spinner:   spinner.New(spinner.WithSpinner(spinner.MiniDot)),
		screen:    screenPlatforms,
		overlay:   overlayNone,
		platforms: loadState[query.PlatformList]{status: loadLoading},
	}
}

// Init starts the first read and the spinner.
func (m *App) Init() tea.Cmd {
	m.gen++
	m.platforms.gen = m.gen
	m.platforms.status = loadLoading
	m.spinning = true
	return tea.Batch(loadPlatformsCmd(m.readContext(), m.svc, m.gen), m.spinner.Tick)
}

func (m *App) nextGen() uint64 {
	m.gen++
	if m.gen == 0 {
		m.gen = 1
	}
	return m.gen
}

func (m *App) readContext() context.Context {
	if m.ctx != nil {
		return m.ctx
	}
	return context.Background()
}

func (m *App) quit() tea.Cmd {
	if m.cancel != nil {
		m.cancel()
	}
	return tea.Quit
}

func (m *App) bodyHeight() int {
	height := m.height - 9
	if height < 1 {
		return 1
	}
	return height
}

func (m *App) visiblePlatforms() []query.PlatformStatus {
	rows := m.platforms.data.Platforms
	if m.filter == "" {
		return rows
	}
	needle := m.filter
	out := make([]query.PlatformStatus, 0, len(rows))
	for _, row := range rows {
		if containsFold(row.Name, needle) || containsFold(row.Detail, needle) {
			out = append(out, row)
		}
	}
	return out
}

func (m *App) visiblePrograms() []query.Program {
	rows := m.programs.data.Programs
	if m.filter == "" {
		return rows
	}
	needle := m.filter
	out := make([]query.Program, 0, len(rows))
	for _, row := range rows {
		haystack := row.Handle + " " + deref(row.Name) + " " +
			deref(row.SubmissionState) + " " + deref(row.StartedAcceptingAt) + " " +
			fmt.Sprintf("%t", row.OffersBounties)
		if containsFold(haystack, needle) {
			out = append(out, row)
		}
	}
	return out
}

func (m *App) currentPlatform() (query.PlatformStatus, bool) {
	rows := m.visiblePlatforms()
	if len(rows) == 0 {
		return query.PlatformStatus{}, false
	}
	cursor := clampCursor(m.platformCursor, len(rows))
	return rows[cursor], true
}

func (m *App) currentProgram() (query.Program, bool) {
	rows := m.visiblePrograms()
	if len(rows) == 0 {
		return query.Program{}, false
	}
	cursor := clampCursor(m.programCursor, len(rows))
	return rows[cursor], true
}

func (m *App) layout() (bodyHeight int) {
	return m.bodyHeight()
}

func (m *App) clampCursors() {
	m.platformCursor = clampCursor(m.platformCursor, len(m.visiblePlatforms()))
	m.programCursor = clampCursor(m.programCursor, len(m.visiblePrograms()))
	m.ensurePlatformWindow()
	m.ensureProgramWindow()
}

func (m *App) listRowSlots() int {
	slots := m.bodyHeight() - 2
	if slots < 1 {
		return 1
	}
	return slots
}

func ensureWindow(cursor, offset, count, rows int) (int, int) {
	cursor = clampCursor(cursor, count)
	if rows < 1 {
		rows = 1
	}
	if cursor < offset {
		offset = cursor
	}
	if cursor >= offset+rows {
		offset = cursor - rows + 1
	}
	maxOffset := count - rows
	if maxOffset < 0 {
		maxOffset = 0
	}
	if offset > maxOffset {
		offset = maxOffset
	}
	if offset < 0 {
		offset = 0
	}
	return cursor, offset
}

func (m *App) ensurePlatformWindow() {
	rows := m.listRowSlots()
	m.platformCursor, m.platformOffset = ensureWindow(
		m.platformCursor, m.platformOffset, len(m.visiblePlatforms()), rows)
}

func (m *App) ensureProgramWindow() {
	rows := m.listRowSlots()
	m.programCursor, m.programOffset = ensureWindow(
		m.programCursor, m.programOffset, len(m.visiblePrograms()), rows)
}

func clampCursor(cursor, count int) int {
	if count <= 0 {
		return 0
	}
	if cursor < 0 {
		return 0
	}
	if cursor >= count {
		return count - 1
	}
	return cursor
}

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func containsFold(haystack, needle string) bool {
	return len(needle) == 0 ||
		len(haystack) >= len(needle) && indexFold(haystack, needle) >= 0
}

func indexFold(haystack, needle string) int {
	lower := make([]rune, 0, len(needle))
	for _, r := range needle {
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		lower = append(lower, r)
	}
	h := make([]rune, 0, len(haystack))
	for _, r := range haystack {
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		h = append(h, r)
	}
	for i := 0; i+len(lower) <= len(h); i++ {
		match := true
		for j := range lower {
			if h[i+j] != lower[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}
