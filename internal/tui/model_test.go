package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/forria/plata/internal/query"
)

type fakeService struct {
	platforms   query.PlatformList
	programs    query.ProgramList
	roe         query.ROEView
	err         error
	lastFilters query.ProgramFilters
}

func (f *fakeService) Platforms(context.Context) (query.PlatformList, error) {
	if f.err != nil {
		return query.PlatformList{}, f.err
	}
	return f.platforms, nil
}

func (f *fakeService) Programs(
	_ context.Context, _ string, filters query.ProgramFilters,
) (query.ProgramList, error) {
	f.lastFilters = filters
	if f.err != nil {
		return query.ProgramList{}, f.err
	}
	if filters.Query == "" {
		return f.programs, nil
	}
	needle := strings.ToLower(filters.Query)
	filtered := f.programs
	filtered.Programs = nil
	for _, program := range f.programs.Programs {
		if strings.Contains(strings.ToLower(program.Handle), needle) ||
			strings.Contains(strings.ToLower(stringValue(program.Name)), needle) {
			filtered.Programs = append(filtered.Programs, program)
		}
	}
	return filtered, nil
}

func (f *fakeService) ROE(context.Context, string, string) (query.ROEView, error) {
	if f.err != nil {
		return query.ROEView{}, f.err
	}
	return f.roe, nil
}

func newFakeService() *fakeService {
	yes := true
	policy := "read the rules"
	name := "Alpha Labs"
	return &fakeService{
		platforms: query.PlatformList{
			CheckedAt: "2026-12-10T12:00:00Z",
			Platforms: []query.PlatformStatus{{
				Name: "h1", DisplayName: "HACKER ONE", Enabled: true,
				Reachable: &yes, Authenticated: &yes, Detail: "credentials accepted",
			}},
		},
		programs: query.ProgramList{
			Platform: "h1", FetchedAt: "2026-12-10T12:00:00Z", Cached: true, Count: 1,
			Programs: []query.Program{{
				Handle: "alpha", Name: &name, Platform: "h1",
				OffersBounties: true,
			}},
		},
		roe: query.ROEView{
			Platform: "h1", Handle: "alpha", FetchedAt: "2026-12-10T12:00:00Z",
			Cached: true, Policy: &policy,
			Meta: query.Program{
				Handle: "alpha", Name: &name, Platform: "h1", OffersBounties: true,
			},
		},
	}
}

func newTestApp(t *testing.T, service Service) *App {
	t.Helper()
	app := NewModel(service, Options{Version: "2.0.0", IsPlain: true})
	_, _ = app.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	return app
}

func runCmd(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if msg == nil {
		return nil
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, sub := range batch {
			out = append(out, runCmd(sub)...)
		}
		return out
	}
	return []tea.Msg{msg}
}

func feed(app *App, cmd tea.Cmd) {
	for _, msg := range runCmd(cmd) {
		_, _ = app.Update(msg)
	}
}

func TestFlowPlatformsProgramsROE(t *testing.T) {
	app := newTestApp(t, newFakeService())
	feed(app, app.Init())
	if app.platforms.status != loadLoaded {
		t.Fatalf("platforms status = %v, want loaded", app.platforms.status)
	}

	_, cmd := app.Update(specialKey(tea.KeyEnter))
	if app.screen != screenPrograms {
		t.Fatalf("screen = %v, want programs", app.screen)
	}
	if app.programs.status != loadLoading {
		t.Fatalf("programs status = %v, want loading", app.programs.status)
	}
	feed(app, cmd)
	if app.programs.status != loadLoaded {
		t.Fatalf("programs status = %v, want loaded", app.programs.status)
	}

	_, cmd = app.Update(specialKey(tea.KeyEnter))
	if app.screen != screenROE {
		t.Fatalf("screen = %v, want roe", app.screen)
	}
	feed(app, cmd)
	if app.roe.status != loadLoaded || app.roe.data.Handle != "alpha" {
		t.Fatalf("roe state wrong: %+v", app.roe)
	}
	if view := app.View().Content; !strings.Contains(view, "Policy:") ||
		!strings.Contains(view, "Scope:") {
		t.Fatalf("roe view missing detail: %s", view)
	}
	if view := app.View().Content; strings.Contains(view, "Program:") {
		t.Fatalf("roe view must not repeat program section: %s", view)
	}
}

func TestLoadErrorKeepsStaleData(t *testing.T) {
	app := newTestApp(t, newFakeService())
	feed(app, app.Init())
	_, cmd := app.Update(specialKey(tea.KeyEnter))
	feed(app, cmd)
	if !app.programs.hasData {
		t.Fatal("programs must be loaded first")
	}

	generation := app.nextGeneration()
	app.programs.generation = generation
	_, _ = app.Update(programsLoadedMsg{
		platform: "h1", generation: generation, err: errors.New("network down"),
	})
	if !app.programs.isStale || !app.programs.hasData {
		t.Fatalf("failed refresh must keep stale data: %+v", app.programs)
	}
	if app.programs.data.Platform != "h1" {
		t.Fatalf("old data lost: %+v", app.programs.data)
	}
	if app.alert == nil {
		t.Fatal("failed refresh must record an alert")
	}
}

func TestStaleGenerationIsDropped(t *testing.T) {
	app := newTestApp(t, newFakeService())
	feed(app, app.Init())
	oldGeneration := app.platforms.generation
	_, _ = app.Update(platformsLoadedMsg{
		generation: oldGeneration + 1, data: query.PlatformList{},
		err: errors.New("stale failure"),
	})
	if len(app.platforms.data.Platforms) == 0 {
		t.Fatal("stale generation must not overwrite loaded data")
	}
	if app.alert != nil {
		t.Fatalf("stale failure must not set an alert: %+v", app.alert)
	}
}

func TestFilterEditingAppliesOnEnter(t *testing.T) {
	service := newFakeService()
	beta := "Beta Corp"
	service.programs.Programs = append(service.programs.Programs, query.Program{
		Handle: "beta", Name: &beta, Platform: "h1", OffersBounties: true,
	})
	app := newTestApp(t, service)
	feed(app, app.Init())
	_, cmd := app.Update(specialKey(tea.KeyEnter))
	feed(app, cmd)
	if app.screen != screenPrograms {
		t.Fatalf("screen = %v, want programs", app.screen)
	}
	if !service.lastFilters.Unlimited || service.lastFilters.Sort != query.SortAge {
		t.Fatalf("program load must use the shared unlimited age filter: %+v",
			service.lastFilters)
	}

	_, _ = app.Update(specialKey('/'))
	_, _ = app.Update(tea.KeyPressMsg{Code: 'b', Text: "b"})
	_, _ = app.Update(tea.KeyPressMsg{Code: 'e', Text: "e"})
	_, _ = app.Update(specialKey(tea.KeyEsc))
	if app.isFilterEditing || app.screen != screenPrograms || app.filter != "" {
		t.Fatalf("esc must cancel editing without changing screen or filter: %+v", app)
	}

	_, _ = app.Update(specialKey('/'))
	_, _ = app.Update(tea.KeyPressMsg{Code: 'b', Text: "b"})
	_, _ = app.Update(tea.KeyPressMsg{Code: 'e', Text: "e"})
	_, cmd = app.Update(specialKey(tea.KeyEnter))
	feed(app, cmd)
	if app.filter != "be" {
		t.Fatalf("filter = %q, want be", app.filter)
	}
	if service.lastFilters.Query != "be" {
		t.Fatalf("filter must be applied through the shared query: %+v", service.lastFilters)
	}
	if len(app.visiblePrograms()) != 1 || app.visiblePrograms()[0].Handle != "beta" {
		t.Fatalf("filtered programs wrong: %+v", app.visiblePrograms())
	}
}

func TestPlainViewHasNoEscapes(t *testing.T) {
	app := newTestApp(t, newFakeService())
	feed(app, app.Init())
	view := app.View().Content
	if strings.ContainsRune(view, 0x1b) {
		t.Fatalf("plain mode view contains escape bytes: %q", view)
	}
}

func TestPlainModeEnvironmentForcesPlainOutput(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
	}{
		{name: "NO_COLOR", env: map[string]string{"NO_COLOR": "1", "TERM": "xterm"}},
		{name: "TERM=dumb", env: map[string]string{"NO_COLOR": "", "TERM": "dumb"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Setenv("NO_COLOR", testCase.env["NO_COLOR"])
			t.Setenv("TERM", testCase.env["TERM"])
			app := NewModel(newFakeService(), Options{Version: "2.0.0", ThemeMode: "dark"})
			_, _ = app.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
			feed(app, app.Init())
			if strings.ContainsRune(app.View().Content, 0x1b) {
				t.Fatalf("plain environment leaked escapes: %q", app.View().Content)
			}
		})
	}
}

func TestTooSmallTerminalRendersMessage(t *testing.T) {
	app := NewModel(newFakeService(), Options{IsPlain: true})
	_, _ = app.Update(tea.WindowSizeMsg{Width: 20, Height: 5})
	if !strings.Contains(app.View().Content, "terminal too small") {
		t.Fatalf("small terminal must show explicit message: %q", app.View().Content)
	}
}

func TestROEScopeRendersAsTable(t *testing.T) {
	service := newFakeService()
	service.roe.Scope = []any{map[string]any{
		"asset_identifier": "example.com", "asset_type": "URL",
		"bounty_eligible": true, "submission_eligible": true,
		"max_severity": "critical", "instruction": "stay inside scope",
	}}
	app := newTestApp(t, service)
	feed(app, app.Init())
	_, cmd := app.Update(specialKey(tea.KeyEnter))
	feed(app, cmd)
	_, cmd = app.Update(specialKey(tea.KeyEnter))
	feed(app, cmd)
	view := app.View().Content
	if !strings.Contains(view, "Scope:") ||
		!strings.Contains(view, "example.com") ||
		!strings.Contains(view, "ASSET") {
		t.Fatalf("scope table missing: %s", view)
	}
	if strings.Contains(view, "asset_identifier") {
		t.Fatalf("raw scope JSON leaked: %s", view)
	}
}

func TestSplitLinkWord(t *testing.T) {
	cases := []struct {
		name       string
		word       string
		wantPrefix string
		wantLink   string
		wantTail   string
	}{
		{name: "https", word: "https://example.com", wantLink: "https://example.com"},
		{name: "http with trailing comma", word: "http://example.com,",
			wantLink: "http://example.com", wantTail: ","},
		{name: "wrapped in parentheses", word: "(https://example.com)",
			wantPrefix: "(", wantLink: "https://example.com", wantTail: ")"},
		{name: "plain word", word: "example.com", wantTail: "example.com"},
		{name: "scheme only", word: "https://", wantTail: "https://"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			prefix, link, tail := splitLinkWord(testCase.word)
			if prefix != testCase.wantPrefix || link != testCase.wantLink || tail != testCase.wantTail {
				t.Fatalf("splitLinkWord(%q) = (%q, %q, %q), want (%q, %q, %q)",
					testCase.word, prefix, link, tail,
					testCase.wantPrefix, testCase.wantLink, testCase.wantTail)
			}
		})
	}
}

func TestROEPolicyKeepsLinksInPlainMode(t *testing.T) {
	service := newFakeService()
	policy := "See https://example.com/rules, and read carefully."
	service.roe.Policy = &policy
	app := newTestApp(t, service)
	feed(app, app.Init())
	_, cmd := app.Update(specialKey(tea.KeyEnter))
	feed(app, cmd)
	_, cmd = app.Update(specialKey(tea.KeyEnter))
	feed(app, cmd)
	view := app.View().Content
	if !strings.Contains(view, "https://example.com/rules,") {
		t.Fatalf("plain policy link text lost: %s", view)
	}
	if strings.ContainsRune(view, 0x1b) {
		t.Fatalf("plain policy link leaked escapes: %q", view)
	}
}

func TestROEScrollOffsetClampsAndResizes(t *testing.T) {
	service := newFakeService()
	policy := strings.Repeat("word ", 1000)
	service.roe.Policy = &policy
	app := newTestApp(t, service)
	feed(app, app.Init())
	_, cmd := app.Update(specialKey(tea.KeyEnter))
	feed(app, cmd)
	_, cmd = app.Update(specialKey(tea.KeyEnter))
	feed(app, cmd)
	for range 200 {
		_, _ = app.Update(specialKey(tea.KeyDown))
	}
	maxOffset := len(app.roeLines()) - app.bodyHeight()
	if maxOffset <= 0 {
		t.Fatalf("test fixture must overflow the ROE body: lines=%d body=%d",
			len(app.roeLines()), app.bodyHeight())
	}
	if app.roeOffset != maxOffset {
		t.Fatalf("roeOffset = %d, want clamped max %d", app.roeOffset, maxOffset)
	}
	_, _ = app.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	resizedMax := len(app.roeLines()) - app.bodyHeight()
	if resizedMax <= 0 {
		t.Fatalf("resized fixture must still overflow: lines=%d body=%d",
			len(app.roeLines()), app.bodyHeight())
	}
	if app.roeOffset != resizedMax {
		t.Fatalf("resize did not clamp roeOffset: got %d want %d", app.roeOffset, resizedMax)
	}
	_, _ = app.Update(specialKey(tea.KeyUp))
	if app.roeOffset != resizedMax-1 {
		t.Fatalf("Up after clamp = %d, want %d", app.roeOffset, resizedMax-1)
	}
}

func TestHelpModalOwnsKeysAndClampsScroll(t *testing.T) {
	app := newTestApp(t, newFakeService())
	feed(app, app.Init())
	_, _ = app.Update(tea.WindowSizeMsg{Width: 100, Height: 10})
	expectedMax := len(app.keys.entries()) - (app.height - 3)
	if expectedMax <= 0 {
		t.Fatalf("help fixture must overflow: entries=%d height=%d",
			len(app.keys.entries()), app.height)
	}
	_, _ = app.Update(tea.KeyPressMsg{Code: '?', Text: "?"})
	if app.overlay != overlayHelp {
		t.Fatalf("overlay = %v, want help", app.overlay)
	}
	_, _ = app.Update(tea.KeyPressMsg{Code: 'r', Text: "r"})
	if app.overlay != overlayHelp {
		t.Fatal("help modal must swallow unhandled keys")
	}
	_, _ = app.Update(specialKey(tea.KeyEnd))
	if app.helpOffset != expectedMax {
		t.Fatalf("helpOffset = %d, want clamped max %d", app.helpOffset, expectedMax)
	}
	_, _ = app.Update(specialKey(tea.KeyEsc))
	if app.overlay != overlayNone {
		t.Fatal("esc must close help")
	}
}

func TestViewLinesFitTerminalWidth(t *testing.T) {
	for _, width := range []int{60, 100} {
		service := newFakeService()
		beta := "Beta Corp with a deliberately long program name"
		service.programs.Programs = append(service.programs.Programs, query.Program{
			Handle: "beta-with-a-long-handle", Name: &beta,
			Platform: "h1", OffersBounties: true,
		})
		app := NewModel(service, Options{Version: "2.0.0", ThemeMode: "dark"})
		_, _ = app.Update(tea.WindowSizeMsg{Width: width, Height: 30})
		feed(app, app.Init())
		_, cmd := app.Update(specialKey(tea.KeyEnter))
		feed(app, cmd)
		view := app.View().Content
		for _, line := range strings.Split(view, "\n") {
			if lipgloss.Width(line) > width {
				t.Fatalf("width %d line exceeds terminal: %q", width, line)
			}
		}
	}
}

func TestTruncateDisplayPreservesANSISequences(t *testing.T) {
	input := "\x1b[31m" + strings.Repeat("x", 20) + "\x1b[0m"
	got := truncateDisplay(input, 10)
	if !strings.Contains(got, "\x1b[31m") {
		t.Fatalf("opening SGR lost: %q", got)
	}
	if !strings.Contains(got, "\x1b[0m") {
		t.Fatalf("closing reset missing after truncation: %q", got)
	}
	if strings.Contains(got, "\x1b[") && !strings.Contains(got, "\x1b[0m...") {
		t.Fatalf("styling sequence split: %q", got)
	}
	if lipgloss.Width(got) > 10 {
		t.Fatalf("truncated width = %d, want <= 10", lipgloss.Width(got))
	}
}

func TestErrorStateRendersExplicitMessage(t *testing.T) {
	service := newFakeService()
	service.err = errors.New("boom")
	app := newTestApp(t, service)
	feed(app, app.Init())
	if !strings.Contains(app.View().Content, "failed to load platforms") {
		t.Fatalf("error state must not look empty: %q", app.View().Content)
	}
}

func TestSuccessfulRefreshClearsAlert(t *testing.T) {
	service := newFakeService()
	service.err = errors.New("down")
	app := newTestApp(t, service)
	feed(app, app.Init())
	if app.alert == nil {
		t.Fatal("failed load must set an alert")
	}
	service.err = nil
	_, cmd := app.Update(specialKey('r'))
	feed(app, cmd)
	if app.alert != nil {
		t.Fatalf("successful refresh must clear the alert: %+v", app.alert)
	}
}

func TestWrapTextBreaksLongWordsAndKeepsAllText(t *testing.T) {
	text := "alpha beta " + strings.Repeat("x", 40) + " omega"
	lines := wrapText(text, 20)
	for _, line := range lines {
		if lipgloss.Width(line) > 20 {
			t.Fatalf("line exceeds width: %q", line)
		}
	}
	joined := strings.Join(strings.Fields(strings.Join(lines, " ")), "")
	if joined != strings.ReplaceAll(text, " ", "") {
		t.Fatalf("wrapped text lost content: %q", lines)
	}
}

func TestSanitizeTextStripsControlsAndEscapes(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{name: "csi and c0", input: "ok\x1b[31mRED\x1b[0m\x07\x00\nline", want: "okRED line"},
		{name: "osc", input: "a\x1b]0;title\x07b", want: "ab"},
		{name: "c1 csi", input: "x\u009b31my", want: "xy"},
		{name: "c1 osc", input: "x\u009d0;t\u009cy", want: "xy"},
		{name: "malformed escape", input: "x\x1b[2y", want: "x"},
		{name: "printable unicode", input: "héllo 🚀", want: "héllo 🚀"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got := sanitizeText(testCase.input)
			if got != testCase.want {
				t.Fatalf("sanitizeText(%q) = %q, want %q", testCase.input, got, testCase.want)
			}
		})
	}
}

func specialKey(code rune) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: code}
}
