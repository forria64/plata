// Package tui implements the read-only plata terminal browser.
package tui

import (
	"context"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"

	"github.com/forria64/plata/internal/query"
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
	IsPlain   bool
	Context   context.Context
}

// App is the root Bubble Tea model.
type App struct {
	service    Service
	theme      Theme
	themeMode  string
	themeSpec  ThemeSpec
	isPlain    bool
	isDark     bool
	width      int
	height     int
	screen     screenID
	overlay    overlayID
	keys       keyMap
	version    string
	generation uint64
	ctx        context.Context
	cancel     context.CancelFunc
	spinner    spinner.Model
	isSpinning bool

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

	filter          string
	isFilterEditing bool
	filterInput     string

	alerts     map[screenID]*alert
	helpOffset int

	platformsCancel context.CancelFunc
	programsCancel  context.CancelFunc
	roeCancel       context.CancelFunc
}

// NewModel builds the root model with the given service and options.
func NewModel(service Service, options Options) *App {
	version := options.Version
	if version == "" {
		version = "0.0.0"
	}
	parent := options.Context
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	isDark := options.ThemeMode == "dark"
	return &App{
		service:   service,
		theme:     newThemeFromSpec(options.Theme, isDark, options.IsPlain),
		themeMode: options.ThemeMode,
		themeSpec: options.Theme,
		isPlain:   options.IsPlain,
		isDark:    isDark,
		keys:      defaultKeys(),
		version:   version,
		ctx:       ctx,
		cancel:    cancel,
		spinner:   spinner.New(spinner.WithSpinner(spinner.MiniDot)),
		screen:    screenPlatforms,
		overlay:   overlayNone,
		alerts:    map[screenID]*alert{},
		platforms: loadState[query.PlatformList]{status: loadLoading},
	}
}

// Close cancels the model read context.
func (m *App) Close() {
	if m.cancel != nil {
		m.cancel()
	}
}

// Init starts the first read, the spinner, and the background probe
// when the theme resolves the terminal background automatically.
func (m *App) Init() tea.Cmd {
	generation := m.nextGeneration()
	beginLoad(&m.platforms, generation)
	m.isSpinning = true
	commands := []tea.Cmd{
		loadPlatformsCmd(m.beginRead(&m.platformsCancel), m.service, generation),
		m.spinner.Tick,
	}
	if m.themeMode == "auto" {
		commands = append(commands, tea.RequestBackgroundColor)
	}
	return tea.Batch(commands...)
}

func (m *App) beginRead(cancel *context.CancelFunc) context.Context {
	if *cancel != nil {
		(*cancel)()
	}
	ctx, stop := context.WithCancel(m.readContext())
	*cancel = stop
	return ctx
}

func (m *App) finishRead(cancel *context.CancelFunc) {
	if *cancel != nil {
		(*cancel)()
		*cancel = nil
	}
}

func (m *App) nextGeneration() uint64 {
	m.generation++
	if m.generation == 0 {
		m.generation = 1
	}
	return m.generation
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
	height := m.height - 8
	if height < 1 {
		return 1
	}
	return height
}

func (m *App) visiblePlatforms() []query.PlatformStatus {
	return m.platforms.data.Platforms
}

func (m *App) visiblePrograms() []query.Program {
	return m.programs.data.Programs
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

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
