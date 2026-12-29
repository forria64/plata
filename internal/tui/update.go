package tui

import (
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"

	"github.com/forria/plata/internal/query"
)

// Update routes input, async replies, and spinner ticks through the model.
func (m *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(spinner.TickMsg); ok {
		if !m.needsSpinner() {
			m.spinning = false
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		m.spinning = true
		if cmd == nil && m.needsSpinner() {
			cmd = m.spinner.Tick
		}
		return m, cmd
	}
	model, cmd := m.update(msg)
	if m.needsSpinner() {
		if !m.spinning {
			m.spinning = true
			cmd = tea.Batch(cmd, m.spinner.Tick)
		}
	} else {
		m.spinning = false
	}
	return model, cmd
}

func (m *App) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch typed := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = typed.Width
		m.height = typed.Height
		m.clampCursors()
		return m, nil
	case tea.KeyPressMsg:
		return m, m.handleKey(typed)
	case platformsLoadedMsg:
		applyLoaded(&m.platforms, typed.gen, typed.data, typed.err, typed.at)
		if typed.err != nil {
			m.addError(typed.err.Error())
		}
		m.clampCursors()
		return m, nil
	case programsLoadedMsg:
		if typed.platform != m.platform {
			return m, nil
		}
		applyLoaded(&m.programs, typed.gen, typed.data, typed.err, typed.at)
		if typed.err != nil {
			m.addError(typed.err.Error())
		}
		m.programCursor = 0
		m.programOffset = 0
		return m, nil
	case roeLoadedMsg:
		if typed.platform != m.platform || typed.handle != m.handle {
			return m, nil
		}
		applyLoaded(&m.roe, typed.gen, typed.data, typed.err, typed.at)
		if typed.err != nil {
			m.addError(typed.err.Error())
		}
		m.roeOffset = 0
		return m, nil
	}
	return m, nil
}

func (m *App) needsSpinner() bool {
	return m.platforms.status == loadLoading ||
		m.programs.status == loadLoading ||
		m.roe.status == loadLoading
}

func (m *App) handleKey(msg tea.KeyPressMsg) tea.Cmd {
	if msg.String() == "ctrl+c" {
		return m.quit()
	}
	if m.toast != "" {
		m.toast = ""
	}
	if m.overlay == overlayHelp {
		switch {
		case msg.String() == "esc" || msg.String() == "?" || msg.String() == "enter":
			m.overlay = overlayNone
		case key.Matches(msg, m.keys.Quit):
			return m.quit()
		case key.Matches(msg, m.keys.Up):
			m.helpOffset--
		case key.Matches(msg, m.keys.Down):
			m.helpOffset++
		case key.Matches(msg, m.keys.Home):
			m.helpOffset = 0
		}
		if m.helpOffset < 0 {
			m.helpOffset = 0
		}
		return nil
	}
	if m.filterEditing {
		return m.handleFilterInput(msg)
	}
	if key.Matches(msg, m.keys.Quit) {
		return m.quit()
	}
	if key.Matches(msg, m.keys.Help) {
		m.overlay = overlayHelp
		m.helpOffset = 0
		return nil
	}
	switch m.screen {
	case screenPlatforms:
		return m.handlePlatformKey(msg)
	case screenPrograms:
		return m.handleProgramKey(msg)
	case screenROE:
		return m.handleROEKey(msg)
	}
	return nil
}

func (m *App) handlePlatformKey(msg tea.KeyPressMsg) tea.Cmd {
	rows := m.visiblePlatforms()
	visible := m.layout()
	switch {
	case key.Matches(msg, m.keys.Up):
		m.platformCursor = clampCursor(m.platformCursor-1, len(rows))
	case key.Matches(msg, m.keys.Down):
		m.platformCursor = clampCursor(m.platformCursor+1, len(rows))
	case key.Matches(msg, m.keys.PageUp):
		m.platformCursor = clampCursor(m.platformCursor-visible, len(rows))
	case key.Matches(msg, m.keys.PageDown):
		m.platformCursor = clampCursor(m.platformCursor+visible, len(rows))
	case key.Matches(msg, m.keys.Home):
		m.platformCursor = 0
	case key.Matches(msg, m.keys.End):
		m.platformCursor = clampCursor(len(rows)-1, len(rows))
	case key.Matches(msg, m.keys.Refresh):
		return m.reloadPlatforms()
	case key.Matches(msg, m.keys.Enter):
		row, ok := m.currentPlatform()
		if !ok {
			return nil
		}
		if !row.Enabled {
			m.addWarning("platform " + row.Name + " is disabled")
			return nil
		}
		m.platform = row.Name
		m.platformLabel = row.DisplayName
		if m.platformLabel == "" {
			m.platformLabel = row.Name
		}
		m.filter = ""
		m.filterInput = ""
		m.programCursor = 0
		m.programOffset = 0
		m.screen = screenPrograms
		m.programs = loadState[query.ProgramList]{status: loadLoading}
		return m.reloadPrograms()
	}
	m.ensurePlatformWindow()
	return nil
}

func (m *App) handleProgramKey(msg tea.KeyPressMsg) tea.Cmd {
	rows := m.visiblePrograms()
	visible := m.layout()
	switch {
	case key.Matches(msg, m.keys.Up):
		m.programCursor = clampCursor(m.programCursor-1, len(rows))
	case key.Matches(msg, m.keys.Down):
		m.programCursor = clampCursor(m.programCursor+1, len(rows))
	case key.Matches(msg, m.keys.PageUp):
		m.programCursor = clampCursor(m.programCursor-visible, len(rows))
	case key.Matches(msg, m.keys.PageDown):
		m.programCursor = clampCursor(m.programCursor+visible, len(rows))
	case key.Matches(msg, m.keys.Home):
		m.programCursor = 0
	case key.Matches(msg, m.keys.End):
		m.programCursor = clampCursor(len(rows)-1, len(rows))
	case key.Matches(msg, m.keys.Filter):
		m.filterEditing = true
		m.filterInput = m.filter
	case key.Matches(msg, m.keys.Clear):
		m.filter = ""
		m.filterInput = ""
		m.clampCursors()
	case key.Matches(msg, m.keys.Refresh):
		return m.reloadPrograms()
	case key.Matches(msg, m.keys.Back):
		m.screen = screenPlatforms
		m.filter = ""
		m.filterInput = ""
		m.clampCursors()
	case key.Matches(msg, m.keys.Enter):
		row, ok := m.currentProgram()
		if !ok {
			return nil
		}
		m.handle = row.Handle
		m.screen = screenROE
		m.roe = loadState[query.ROEView]{status: loadLoading}
		gen := m.nextGen()
		m.roe.gen = gen
		return loadROECmd(m.readContext(), m.svc, m.platform, m.handle, gen)
	}
	m.ensureProgramWindow()
	return nil
}

func (m *App) handleROEKey(msg tea.KeyPressMsg) tea.Cmd {
	switch {
	case key.Matches(msg, m.keys.Back):
		m.screen = screenPrograms
	case key.Matches(msg, m.keys.Refresh):
		return m.handleROERefresh()
	case key.Matches(msg, m.keys.Up):
		if m.roeOffset > 0 {
			m.roeOffset--
		}
	case key.Matches(msg, m.keys.Down):
		m.roeOffset++
	case key.Matches(msg, m.keys.PageUp):
		m.roeOffset -= m.layout()
		if m.roeOffset < 0 {
			m.roeOffset = 0
		}
	case key.Matches(msg, m.keys.PageDown):
		m.roeOffset += m.layout()
	case key.Matches(msg, m.keys.Home):
		m.roeOffset = 0
	}
	return nil
}

func (m *App) handleFilterInput(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.filterEditing = false
		m.filterInput = m.filter
		return nil
	case "enter":
		m.filter = sanitizeText(strings.TrimSpace(m.filterInput))
		m.filterEditing = false
		m.programCursor = 0
		m.programOffset = 0
		m.clampCursors()
		return nil
	case "backspace":
		m.filterInput = trimLastRune(m.filterInput)
		return nil
	default:
		if msg.Text != "" {
			m.filterInput += sanitizeText(msg.Text)
		}
		return nil
	}
}

func (m *App) reloadPlatforms() tea.Cmd {
	gen := m.nextGen()
	beginLoad(&m.platforms, gen)
	return loadPlatformsCmd(m.readContext(), m.svc, gen)
}

func (m *App) reloadPrograms() tea.Cmd {
	gen := m.nextGen()
	beginLoad(&m.programs, gen)
	return loadProgramsCmd(m.readContext(), m.svc, m.platform, query.ProgramFilters{
		Sort:  query.SortAge,
		Limit: -1,
	}, gen)
}

func (m *App) handleROERefresh() tea.Cmd {
	gen := m.nextGen()
	beginLoad(&m.roe, gen)
	return loadROECmd(m.readContext(), m.svc, m.platform, m.handle, gen)
}

func trimLastRune(value string) string {
	runes := []rune(value)
	if len(runes) == 0 {
		return ""
	}
	return string(runes[:len(runes)-1])
}

func beginLoad[T any](state *loadState[T], gen uint64) {
	state.gen = gen
	state.err = nil
	state.stale = false
	state.status = loadLoading
}

func applyLoaded[T any](state *loadState[T], gen uint64, data T, err error, at time.Time) {
	if state.gen != gen {
		return
	}
	if err != nil {
		state.stale = state.hasData
		state.status = loadError
		state.err = err
		return
	}
	state.data = data
	state.hasData = true
	state.status = loadLoaded
	state.err = nil
	state.stale = false
	state.at = at
}

func (m *App) addWarning(text string) {
	m.addAlert(alertWarning, sanitizeText(text))
}

func (m *App) addError(text string) {
	m.addAlert(alertError, sanitizeText(text))
}

func (m *App) addAlert(level alertLevel, text string) {
	m.alerts = append(m.alerts, alert{level: level, text: text})
}
