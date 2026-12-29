package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/forria64/plata/internal/query"
)

type fakeService struct {
	platforms       query.PlatformList
	programs        query.ProgramList
	roe             query.ROEView
	err             error
	lastFilters     query.ProgramFilters
	lastPlatform    string
	lastROEPlatform string
	lastROEHandle   string
	platformLoads   int
	programLoads    int
	roeLoads        int
}

func (f *fakeService) Platforms(context.Context) (query.PlatformList, error) {
	f.platformLoads++
	if f.err != nil {
		return query.PlatformList{}, f.err
	}
	return f.platforms, nil
}

func (f *fakeService) Programs(
	_ context.Context, platform string, filters query.ProgramFilters,
) (query.ProgramList, error) {
	f.programLoads++
	f.lastPlatform = platform
	f.lastFilters = filters
	if f.err != nil {
		return query.ProgramList{}, f.err
	}
	shown, count, err := query.FilterProgramList(f.programs.Programs, filters)
	if err != nil {
		return query.ProgramList{}, err
	}
	result := f.programs
	result.Programs = shown
	result.Count = count
	return result, nil
}

func (f *fakeService) ROE(_ context.Context, platform, handle string) (query.ROEView, error) {
	f.roeLoads++
	f.lastROEPlatform = platform
	f.lastROEHandle = handle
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
	service := newFakeService()
	app := newTestApp(t, service)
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
	if service.lastPlatform != "h1" {
		t.Fatalf("programs platform = %q, want h1", service.lastPlatform)
	}
	if app.programs.status != loadLoaded {
		t.Fatalf("programs status = %v, want loaded", app.programs.status)
	}

	_, cmd = app.Update(specialKey(tea.KeyEnter))
	if app.screen != screenROE {
		t.Fatalf("screen = %v, want roe", app.screen)
	}
	feed(app, cmd)
	if service.lastROEPlatform != "h1" || service.lastROEHandle != "alpha" {
		t.Fatalf("ROE arguments = (%q, %q), want (h1, alpha)",
			service.lastROEPlatform, service.lastROEHandle)
	}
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

func TestLoadingIndicatorRendered(t *testing.T) {
	app := NewModel(newFakeService(), Options{IsPlain: true, Version: "2.0.0"})
	_, _ = app.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	_ = app.Init()
	if !app.isSpinning {
		t.Fatal("init must mark the model as loading")
	}
	if !strings.Contains(app.View().Content, "loading") {
		t.Fatalf("loading indicator missing: %s", app.View().Content)
	}
}

func TestPlainViewSanitizesPlatformData(t *testing.T) {
	service := newFakeService()
	name := "bad\x1b[31mname\x07"
	service.programs.Programs[0].Name = &name
	app := newTestApp(t, service)
	feed(app, app.Init())
	_, cmd := app.Update(specialKey(tea.KeyEnter))
	feed(app, cmd)
	view := app.View().Content
	if strings.ContainsRune(view, 0x1b) {
		t.Fatalf("plain view leaked escape bytes: %q", view)
	}
	if !strings.Contains(view, "badname") {
		t.Fatalf("sanitized platform text missing: %s", view)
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
	if app.alertFor(screenPrograms) == nil {
		t.Fatal("failed refresh must record an alert")
	}
}

func TestStaleGenerationIsDropped(t *testing.T) {
	app := newTestApp(t, newFakeService())
	feed(app, app.Init())
	currentGeneration := app.platforms.generation
	_, _ = app.Update(platformsLoadedMsg{
		generation: currentGeneration - 1, data: query.PlatformList{},
		err: errors.New("stale failure"),
	})
	if len(app.platforms.data.Platforms) == 0 {
		t.Fatal("stale generation must not overwrite loaded data")
	}
	if app.alertFor(screenPlatforms) != nil {
		t.Fatalf("stale failure must not set an alert: %+v", app.alertFor(screenPlatforms))
	}
}

func TestMismatchedReplyTargetsAreDropped(t *testing.T) {
	service := newFakeService()
	app := newTestApp(t, service)
	feed(app, app.Init())
	_, cmd := app.Update(specialKey(tea.KeyEnter))
	feed(app, cmd)
	programsBefore := app.programs.data
	_, _ = app.Update(programsLoadedMsg{
		platform: "other", generation: app.programs.generation,
		data: query.ProgramList{Count: 99}, updatedAt: time.Now(),
	})
	if app.programs.data.Count == 99 {
		t.Fatal("reply for another platform must be dropped")
	}
	if app.programs.data.Count != programsBefore.Count {
		t.Fatal("programs data changed on mismatched platform reply")
	}
	_, cmd = app.Update(specialKey(tea.KeyEnter))
	feed(app, cmd)
	roeBefore := app.roe.data
	_, _ = app.Update(roeLoadedMsg{
		platform: app.platform, handle: "other", generation: app.roe.generation,
		data: query.ROEView{Handle: "other"}, updatedAt: time.Now(),
	})
	if app.roe.data.Handle != roeBefore.Handle {
		t.Fatal("reply for another handle must be dropped")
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
	programView := app.View().Content
	if strings.Contains(programView, "count:") || strings.Contains(programView, "total matches") {
		t.Fatalf("program list must not render entry count: %s", programView)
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
	_, _ = app.Update(specialKey(tea.KeyBackspace))
	if app.filterInput != "b" {
		t.Fatalf("backspace must trim the last rune: %q", app.filterInput)
	}
	_, cmd = app.Update(specialKey(tea.KeyEnter))
	feed(app, cmd)
	if app.filter != "b" {
		t.Fatalf("filter = %q, want b", app.filter)
	}
	if !strings.Contains(app.View().Content, "SEARCH b") {
		t.Fatalf("active filter must be visible: %s", app.View().Content)
	}
	if !strings.Contains(app.View().Content, "esc clear") {
		t.Fatalf("programs footer must advertise esc clear: %s", app.View().Content)
	}
	if !strings.Contains(app.View().Content, "filter active") {
		t.Fatalf("filtered programs must show disclaimer: %s", app.View().Content)
	}
	if !strings.Contains(app.View().Content, "press esc to clear") {
		t.Fatalf("filtered disclaimer must point at esc: %s", app.View().Content)
	}
	_, cmd = app.Update(specialKey(tea.KeyEsc))
	feed(app, cmd)
	if app.filter != "" || service.lastFilters.Query != "" {
		t.Fatalf("esc must clear the filter: %+v", app.filter)
	}
	if strings.Contains(app.View().Content, "filter active") {
		t.Fatalf("disclaimer must disappear after clear: %s", app.View().Content)
	}
}

func TestEscapeClearsFilterBeforeLeavingPrograms(t *testing.T) {
	service := newFakeService()
	app := newTestApp(t, service)
	feed(app, app.Init())
	_, cmd := app.Update(specialKey(tea.KeyEnter))
	feed(app, cmd)
	_, _ = app.Update(specialKey('/'))
	_, _ = app.Update(tea.KeyPressMsg{Code: 'a', Text: "a"})
	_, _ = app.Update(tea.KeyPressMsg{Code: 'l', Text: "l"})
	_, cmd = app.Update(specialKey(tea.KeyEnter))
	feed(app, cmd)
	if app.filter != "al" {
		t.Fatalf("filter = %q, want al", app.filter)
	}
	_, cmd = app.Update(specialKey(tea.KeyEsc))
	feed(app, cmd)
	if app.screen != screenPrograms || app.filter != "" || service.lastFilters.Query != "" {
		t.Fatalf("first esc must clear filter and stay on programs: screen=%v filter=%q filters=%+v",
			app.screen, app.filter, service.lastFilters)
	}
	_, _ = app.Update(specialKey(tea.KeyEsc))
	if app.screen != screenPlatforms {
		t.Fatalf("second esc must leave programs screen: %v", app.screen)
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
	view := app.View().Content
	if !strings.Contains(view, "terminal too") {
		t.Fatalf("small terminal must show explicit message: %q", view)
	}
	if lipgloss.Width(view) > 20 {
		t.Fatalf("small terminal message must fit width: %q", view)
	}
}

func TestMinimumTerminalShowsRowsAndExactHeight(t *testing.T) {
	app := NewModel(newFakeService(), Options{IsPlain: true, Version: "2.0.0"})
	_, _ = app.Update(tea.WindowSizeMsg{Width: 60, Height: 12})
	feed(app, app.Init())
	platformView := app.View().Content
	if !strings.Contains(platformView, "HACKER ONE") {
		t.Fatalf("minimum-size platform view must show a row: %s", platformView)
	}
	if lines := strings.Count(platformView, "\n") + 1; lines != 12 {
		t.Fatalf("platform frame height = %d, want 12", lines)
	}
	_, cmd := app.Update(specialKey(tea.KeyEnter))
	feed(app, cmd)
	programView := app.View().Content
	if !strings.Contains(programView, "alpha") || !strings.Contains(programView, "Alpha Labs") {
		t.Fatalf("minimum-size program view must show the selected row: %s", programView)
	}
	if lines := strings.Count(programView, "\n") + 1; lines != 12 {
		t.Fatalf("program frame height = %d, want 12", lines)
	}
}

func TestDisabledPlatformWarns(t *testing.T) {
	service := newFakeService()
	service.platforms.Platforms[0].Enabled = false
	app := newTestApp(t, service)
	feed(app, app.Init())
	_, _ = app.Update(specialKey(tea.KeyEnter))
	if app.screen != screenPlatforms {
		t.Fatalf("disabled platform must not open: %v", app.screen)
	}
	if app.alertFor(screenPlatforms) == nil {
		t.Fatal("disabled platform must warn")
	}
	if !strings.Contains(app.View().Content, "disabled") {
		t.Fatalf("disabled warning must render: %s", app.View().Content)
	}
}

func TestProgramWindowScrollsWithCursor(t *testing.T) {
	service := newFakeService()
	for _, handle := range []string{"beta", "gamma"} {
		name := handle + " name"
		service.programs.Programs = append(service.programs.Programs, query.Program{
			Handle: handle, Name: &name, Platform: "h1", OffersBounties: true,
		})
	}
	app := NewModel(service, Options{IsPlain: true, Version: "2.0.0"})
	_, _ = app.Update(tea.WindowSizeMsg{Width: 60, Height: 12})
	feed(app, app.Init())
	_, cmd := app.Update(specialKey(tea.KeyEnter))
	feed(app, cmd)
	_, _ = app.Update(specialKey(tea.KeyDown))
	_, _ = app.Update(specialKey(tea.KeyDown))
	view := app.View().Content
	if !strings.Contains(view, "gamma") || strings.Contains(view, "alpha name") {
		t.Fatalf("program window did not scroll with cursor: %s", view)
	}
}

func TestAlertIsolationAcrossScreens(t *testing.T) {
	app := newTestApp(t, newFakeService())
	app.addError(screenPlatforms, "platform failure")
	app.addError(screenPrograms, "program failure")
	app.clearAlert(screenPrograms)
	if app.alertFor(screenPrograms) != nil {
		t.Fatal("cleared program alert must be gone")
	}
	if app.alertFor(screenPlatforms) == nil {
		t.Fatal("platform alert must survive program alert clear")
	}
}

func TestBeginReadCancelsPreviousRequest(t *testing.T) {
	app := newTestApp(t, newFakeService())
	first := app.beginRead(&app.roeCancel)
	second := app.beginRead(&app.roeCancel)
	select {
	case <-first.Done():
	default:
		t.Fatal("starting a new read must cancel the previous request")
	}
	select {
	case <-second.Done():
		t.Fatal("new read context must be live")
	default:
	}
	app.finishRead(&app.roeCancel)
	select {
	case <-second.Done():
	default:
		t.Fatal("finishing a read must release its context")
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

func TestROEMalformedScopeStaysVisible(t *testing.T) {
	service := newFakeService()
	service.roe.Scope = "not-json"
	app := newTestApp(t, service)
	feed(app, app.Init())
	_, cmd := app.Update(specialKey(tea.KeyEnter))
	feed(app, cmd)
	_, cmd = app.Update(specialKey(tea.KeyEnter))
	feed(app, cmd)
	view := app.View().Content
	if !strings.Contains(view, "unable to render scope") ||
		!strings.Contains(view, "not-json") {
		t.Fatalf("malformed scope must stay visible: %s", view)
	}
	if strings.Contains(view, "(none)") {
		t.Fatalf("malformed scope must not render as empty: %s", view)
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
	topBody := strings.Join(app.roeBody(app.bodyHeight()), "\n")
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
	if scrolledBody := strings.Join(app.roeBody(app.bodyHeight()), "\n"); scrolledBody == topBody {
		t.Fatal("scrolling must change the rendered ROE body")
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
	service := newFakeService()
	app := newTestApp(t, service)
	feed(app, app.Init())
	loadsBefore := service.platformLoads + service.programLoads + service.roeLoads
	_, _ = app.Update(tea.WindowSizeMsg{Width: 100, Height: 12})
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
	if service.platformLoads+service.programLoads+service.roeLoads != loadsBefore {
		t.Fatal("help modal must not trigger background loads")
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
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")
	for _, width := range []int{60, 100} {
		service := newFakeService()
		beta := "Beta Corp with a deliberately long program name"
		service.programs.Programs = append(service.programs.Programs, query.Program{
			Handle: "beta-with-a-long-handle", Name: &beta,
			Platform: "h1", OffersBounties: true,
		})
		policy := strings.Repeat("policy words ", 60)
		service.roe.Policy = &policy
		app := NewModel(service, Options{Version: "2.0.0", ThemeMode: "dark"})
		_, _ = app.Update(tea.WindowSizeMsg{Width: width, Height: 30})
		feed(app, app.Init())
		_, cmd := app.Update(specialKey(tea.KeyEnter))
		feed(app, cmd)
		assertFrameFits(t, app.View().Content, width, 30)
		_, cmd = app.Update(specialKey(tea.KeyEnter))
		feed(app, cmd)
		assertFrameFits(t, app.View().Content, width, 30)
		_, _ = app.Update(specialKey('/'))
		assertFrameFits(t, app.View().Content, width, 30)
	}
}

func assertFrameFits(t *testing.T, view string, width, height int) {
	t.Helper()
	lines := strings.Split(view, "\n")
	if len(lines) != height {
		t.Fatalf("frame height = %d, want %d", len(lines), height)
	}
	for _, line := range lines {
		if lipgloss.Width(line) > width {
			t.Fatalf("width %d line exceeds terminal: %q", width, line)
		}
	}
}

func TestTruncateDisplayPreservesANSISequences(t *testing.T) {
	inputs := []string{
		"\x1b[31m" + strings.Repeat("x", 20) + "\x1b[0m",
		"ok \x1b[31m" + strings.Repeat("x", 20) + "\x1b[0m",
	}
	for _, input := range inputs {
		got := truncateDisplay(input, 10)
		if !strings.Contains(got, "\x1b[31m") {
			t.Fatalf("opening SGR lost: %q", got)
		}
		if !strings.HasSuffix(got, "\x1b[0m...") {
			t.Fatalf("reset must close truncated styling: %q", got)
		}
		if lipgloss.Width(got) > 10 {
			t.Fatalf("truncated width = %d, want <= 10", lipgloss.Width(got))
		}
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
	if app.alertFor(screenPlatforms) == nil {
		t.Fatal("failed load must set an alert")
	}
	service.err = nil
	_, cmd := app.Update(specialKey('r'))
	feed(app, cmd)
	if app.alertFor(screenPlatforms) != nil {
		t.Fatalf("successful refresh must clear the alert: %+v", app.alertFor(screenPlatforms))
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
