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
	platforms query.PlatformList
	programs  query.ProgramList
	roe       query.ROEView
	err       error
}

func (f *fakeService) Platforms(context.Context) (query.PlatformList, error) {
	if f.err != nil {
		return query.PlatformList{}, f.err
	}
	return f.platforms, nil
}

func (f *fakeService) Programs(
	context.Context, string, query.ProgramFilters,
) (query.ProgramList, error) {
	if f.err != nil {
		return query.ProgramList{}, f.err
	}
	return f.programs, nil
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
				Name: "h1", Enabled: true, Reachable: &yes,
				Authenticated: &yes, Detail: "credentials accepted",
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
			Meta: query.Program{Handle: "alpha", Platform: "h1", OffersBounties: true},
		},
	}
}

func newTestApp(t *testing.T, svc Service) *App {
	t.Helper()
	app := NewModel(svc, Options{Version: "2.0.0", PlainMode: true})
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
	if view := app.View().Content; !strings.Contains(view, "Policy:") {
		t.Fatalf("roe view missing detail: %s", view)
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

	gen := app.nextGen()
	app.programs.gen = gen
	_, _ = app.Update(programsLoadedMsg{
		platform: "h1", gen: gen, err: errors.New("network down"),
	})
	if !app.programs.stale || !app.programs.hasData {
		t.Fatalf("failed refresh must keep stale data: %+v", app.programs)
	}
	if app.programs.data.Platform != "h1" {
		t.Fatalf("old data lost: %+v", app.programs.data)
	}
}

func TestStaleGenerationIsDropped(t *testing.T) {
	app := newTestApp(t, newFakeService())
	feed(app, app.Init())
	oldGen := app.platforms.gen
	_, _ = app.Update(platformsLoadedMsg{
		gen: oldGen + 1, data: query.PlatformList{},
	})
	if len(app.platforms.data.Platforms) == 0 {
		t.Fatal("stale generation must not overwrite loaded data")
	}
}

func TestFilterEditingAppliesOnEnter(t *testing.T) {
	svc := newFakeService()
	beta := "Beta Corp"
	svc.programs.Programs = append(svc.programs.Programs, query.Program{
		Handle: "beta", Name: &beta, Platform: "h1", OffersBounties: true,
	})
	app := newTestApp(t, svc)
	feed(app, app.Init())
	_, cmd := app.Update(specialKey(tea.KeyEnter))
	feed(app, cmd)
	if app.screen != screenPrograms {
		t.Fatalf("screen = %v, want programs", app.screen)
	}
	_, _ = app.Update(specialKey('/'))
	_, _ = app.Update(tea.KeyPressMsg{Code: 'b', Text: "b"})
	_, _ = app.Update(tea.KeyPressMsg{Code: 'e', Text: "e"})
	_, _ = app.Update(specialKey(tea.KeyEnter))
	if app.filter != "be" {
		t.Fatalf("filter = %q, want be", app.filter)
	}
	if len(app.visiblePrograms()) != 1 || app.visiblePrograms()[0].Handle != "beta" {
		t.Fatalf("filtered programs wrong: %+v", app.visiblePrograms())
	}
	_, _ = app.Update(specialKey(tea.KeyEsc))
	if app.filterEditing {
		t.Fatal("esc must leave filter editing")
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

func TestTooSmallTerminalRendersMessage(t *testing.T) {
	app := NewModel(newFakeService(), Options{PlainMode: true})
	_, _ = app.Update(tea.WindowSizeMsg{Width: 20, Height: 5})
	if !strings.Contains(app.View().Content, "terminal too small") {
		t.Fatalf("small terminal must show explicit message: %q", app.View().Content)
	}
}

func TestROEScopeRendersAsTable(t *testing.T) {
	svc := newFakeService()
	svc.roe.Scope = []any{map[string]any{
		"asset_identifier": "example.com", "asset_type": "URL",
		"bounty_eligible": true, "submission_eligible": true,
		"max_severity": "critical", "instruction": "stay inside scope",
	}}
	app := newTestApp(t, svc)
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
	got := sanitizeText("ok\x1b[31mRED\x1b[0m\x07\x00\nline")
	if strings.ContainsRune(got, 0x1b) || strings.ContainsRune(got, 0x07) ||
		strings.ContainsRune(got, 0x00) {
		t.Fatalf("control bytes survived: %q", got)
	}
	if !strings.Contains(got, "okRED line") {
		t.Fatalf("printable text lost: %q", got)
	}
}

func specialKey(code rune) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: code}
}
