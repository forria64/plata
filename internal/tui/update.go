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
			m.isSpinning = false
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		m.isSpinning = true
		if cmd == nil && m.needsSpinner() {
			cmd = m.spinner.Tick
		}
		return m, cmd
	}
	model, cmd := m.update(msg)
	if m.needsSpinner() {
		if !m.isSpinning {
			m.isSpinning = true
			cmd = tea.Batch(cmd, m.spinner.Tick)
		}
	} else {
		m.isSpinning = false
	}
	return model, cmd
}

func (m *App) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch typed := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = typed.Width
		m.height = typed.Height
		m.clampCursors()
		m.clampROEOffset()
		m.clampHelpOffset()
		return m, nil
	case tea.BackgroundColorMsg:
		if m.themeMode == "auto" {
			m.isDark = typed.IsDark()
			m.theme = newThemeFromSpec(m.themeSpec, m.isDark, m.isPlain)
		}
		return m, nil
	case tea.KeyPressMsg:
		return m, m.handleKey(typed)
	case platformsLoadedMsg:
		if !applyLoaded(&m.platforms, typed.generation, typed.data, typed.err, typed.updatedAt) {
			return m, nil
		}
		m.finishRead(&m.platformsCancel)
		if typed.err != nil {
			m.addError(screenPlatforms, typed.err.Error())
		} else {
			m.clearAlert(screenPlatforms)
		}
		m.clampCursors()
		return m, nil
	case programsLoadedMsg:
		if typed.platform != m.platform {
			return m, nil
		}
		if !applyLoaded(&m.programs, typed.generation, typed.data, typed.err, typed.updatedAt) {
			return m, nil
		}
		m.finishRead(&m.programsCancel)
		if typed.err != nil {
			m.addError(screenPrograms, typed.err.Error())
		} else {
			m.clearAlert(screenPrograms)
		}
		m.ensureProgramWindow()
		return m, nil
	case roeLoadedMsg:
		if typed.platform != m.platform || typed.handle != m.handle {
			return m, nil
		}
		if !applyLoaded(&m.roe, typed.generation, typed.data, typed.err, typed.updatedAt) {
			return m, nil
		}
		m.finishRead(&m.roeCancel)
		if typed.err != nil {
			m.addError(screenROE, typed.err.Error())
		} else {
			m.clearAlert(screenROE)
		}
		m.clampROEOffset()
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
		case key.Matches(msg, m.keys.End):
			m.helpOffset = len(m.keys.entries())
		}
		m.clampHelpOffset()
		return nil
	}
	if m.isFilterEditing {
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
	visible := m.listRowSlots()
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
			m.addWarning(screenPlatforms, "platform "+row.Name+" is disabled")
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
	visible := m.listRowSlots()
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
		m.isFilterEditing = true
		m.filterInput = m.filter
	case key.Matches(msg, m.keys.Clear):
		if m.filter == "" && m.filterInput == "" {
			return nil
		}
		m.filter = ""
		m.filterInput = ""
		m.programCursor = 0
		m.programOffset = 0
		return m.reloadPrograms()
	case key.Matches(msg, m.keys.Refresh):
		return m.reloadPrograms()
	case key.Matches(msg, m.keys.Back):
		if m.filter != "" || m.filterInput != "" {
			m.filter = ""
			m.filterInput = ""
			m.programCursor = 0
			m.programOffset = 0
			return m.reloadPrograms()
		}
		m.finishRead(&m.programsCancel)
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
		m.roeOffset = 0
		m.screen = screenROE
		m.roe = loadState[query.ROEView]{}
		generation := m.nextGeneration()
		beginLoad(&m.roe, generation)
		return loadROECmd(m.beginRead(&m.roeCancel), m.service, m.platform, m.handle, generation)
	}
	m.ensureProgramWindow()
	return nil
}

func (m *App) handleROEKey(msg tea.KeyPressMsg) tea.Cmd {
	switch {
	case key.Matches(msg, m.keys.Back):
		m.finishRead(&m.roeCancel)
		m.screen = screenPrograms
		m.ensureProgramWindow()
	case key.Matches(msg, m.keys.Refresh):
		return m.handleROERefresh()
	case key.Matches(msg, m.keys.Up):
		m.roeOffset--
	case key.Matches(msg, m.keys.Down):
		m.roeOffset++
	case key.Matches(msg, m.keys.PageUp):
		m.roeOffset -= m.bodyHeight()
	case key.Matches(msg, m.keys.PageDown):
		m.roeOffset += m.bodyHeight()
	case key.Matches(msg, m.keys.Home):
		m.roeOffset = 0
	case key.Matches(msg, m.keys.End):
		m.roeOffset = len(m.roeLines())
	}
	m.clampROEOffset()
	return nil
}

func (m *App) handleFilterInput(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.isFilterEditing = false
		m.filterInput = m.filter
		return nil
	case "enter":
		m.filter = sanitizeText(strings.TrimSpace(m.filterInput))
		m.isFilterEditing = false
		m.programCursor = 0
		m.programOffset = 0
		return m.reloadPrograms()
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
	generation := m.nextGeneration()
	beginLoad(&m.platforms, generation)
	return loadPlatformsCmd(m.beginRead(&m.platformsCancel), m.service, generation)
}

func (m *App) reloadPrograms() tea.Cmd {
	generation := m.nextGeneration()
	beginLoad(&m.programs, generation)
	return loadProgramsCmd(m.beginRead(&m.programsCancel), m.service, m.platform, query.ProgramFilters{
		Query:     m.filter,
		Sort:      query.SortAge,
		Unlimited: true,
	}, generation)
}

func (m *App) handleROERefresh() tea.Cmd {
	generation := m.nextGeneration()
	beginLoad(&m.roe, generation)
	return loadROECmd(m.beginRead(&m.roeCancel), m.service, m.platform, m.handle, generation)
}

func trimLastRune(value string) string {
	runes := []rune(value)
	if len(runes) == 0 {
		return ""
	}
	return string(runes[:len(runes)-1])
}

func beginLoad[T any](state *loadState[T], generation uint64) {
	state.generation = generation
	state.status = loadLoading
	if !state.hasData {
		state.isStale = false
	}
}

func applyLoaded[T any](
	state *loadState[T], generation uint64, data T, err error, updatedAt time.Time,
) bool {
	if state.generation != generation {
		return false
	}
	if err != nil {
		state.isStale = state.hasData
		state.status = loadError
		return true
	}
	state.data = data
	state.hasData = true
	state.status = loadLoaded
	state.isStale = false
	state.updatedAt = updatedAt
	return true
}

func (m *App) clampROEOffset() {
	lines := len(m.roeLines())
	visible := m.bodyHeight()
	maxOffset := lines - visible
	if maxOffset < 0 {
		maxOffset = 0
	}
	if m.roeOffset > maxOffset {
		m.roeOffset = maxOffset
	}
	if m.roeOffset < 0 {
		m.roeOffset = 0
	}
}

func (m *App) clampHelpOffset() {
	visible := m.height - 3
	if visible < 1 {
		visible = 1
	}
	maxOffset := len(m.keys.entries()) - visible
	if maxOffset < 0 {
		maxOffset = 0
	}
	if m.helpOffset > maxOffset {
		m.helpOffset = maxOffset
	}
	if m.helpOffset < 0 {
		m.helpOffset = 0
	}
}

func (m *App) addWarning(screen screenID, text string) {
	m.addAlert(screen, alertWarning, text)
}

func (m *App) addError(screen screenID, text string) {
	m.addAlert(screen, alertError, text)
}

func (m *App) addAlert(screen screenID, level alertLevel, text string) {
	m.alerts[screen] = &alert{level: level, text: sanitizeText(text)}
}

func (m *App) alertFor(screen screenID) *alert {
	return m.alerts[screen]
}

func (m *App) clearAlert(screen screenID) {
	delete(m.alerts, screen)
}
