package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/forria/plata/internal/platforms"
	"github.com/forria/plata/internal/store"
)

// logHarness seeds one program's log with entries the pagination tests
// walk.
type logHarness struct {
	h *harness
}

func newLogHarness(t *testing.T) *logHarness {
	return &logHarness{h: newHarness(t)}
}

func (l *logHarness) append(program, phase, scope, action string) appendLogOutput {
	l.h.t.Helper()
	res, err := l.h.server.appendLog(context.Background(), testRequest(typedJSON(appendLogInput{
		Platform: "h1", Program: program, Phase: phase,
		Target:   "https://example.com/" + action,
		Action:   action,
		Observed: "observed for " + action, Scope: scope,
	})))
	if err != nil {
		l.h.t.Fatalf("appendLog failed: %v", err)
	}
	if res.IsError {
		l.h.t.Fatalf("appendLog refused: %s", res.Content)
	}
	var out appendLogOutput
	decodeStructured(l.h.t, res, &out)
	return out
}

func (l *logHarness) read(input readLogsInput) readLogsOutput {
	l.h.t.Helper()
	res, err := l.h.server.readLogs(context.Background(), testRequest(typedJSON(input)))
	if err != nil {
		l.h.t.Fatalf("readLogs failed: %v", err)
	}
	if res.IsError {
		l.h.t.Fatalf("readLogs refused: %s", res.Content)
	}
	var out readLogsOutput
	decodeStructured(l.h.t, res, &out)
	return out
}

// stale ages the cache clock past the TTL, forcing the next Programs
// call onto the refetch path.
func (l *logHarness) stale() {
	l.h.cache.now = func() time.Time {
		return time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	}
}

// TestLogPaginationWalkPinsCursorSemantics walks five entries in both
// directions: the cursor is the page's last id, next_cursor is null on
// the final page, and the recent walk reads newest first.
func TestLogPaginationWalkPinsCursorSemantics(t *testing.T) {
	l := newLogHarness(t)
	for i := range 5 {
		action := []string{"one", "two", "three", "four", "five"}[i]
		l.append("alpha", store.PhaseRecon, store.ScopeInScope, action)
	}

	page1 := l.read(readLogsInput{
		Platform: "h1", Program: "alpha", Order: "recent", Limit: 2,
	})
	if page1.Count != 2 || len(page1.Entries) != 2 || page1.NextCursor == nil {
		t.Fatalf("page 1 wrong: %+v", page1)
	}
	if page1.Entries[0].ID != 5 || page1.Entries[1].ID != 4 {
		t.Fatalf("recent walk must read newest first: %+v", page1.Entries)
	}

	page2 := l.read(readLogsInput{
		Platform: "h1", Program: "alpha", Order: "recent", Limit: 2,
		Cursor: *page1.NextCursor,
	})
	if page2.Count != 2 || page2.NextCursor == nil ||
		page2.Entries[0].ID != 3 {
		t.Fatalf("page 2 wrong: %+v", page2)
	}

	page3 := l.read(readLogsInput{
		Platform: "h1", Program: "alpha", Order: "recent", Limit: 2,
		Cursor: *page2.NextCursor,
	})
	if page3.Count != 1 || page3.NextCursor != nil ||
		page3.Entries[0].ID != 1 {
		t.Fatalf("page 3 must be the last: %+v", page3)
	}

	chrono := l.read(readLogsInput{
		Platform: "h1", Program: "alpha", Order: "chrono", Limit: 2,
	})
	if chrono.Entries[0].ID != 1 || chrono.NextCursor == nil {
		t.Fatalf("chrono walk must read oldest first: %+v", chrono)
	}
	chrono2 := l.read(readLogsInput{
		Platform: "h1", Program: "alpha", Order: "chrono", Limit: 5,
		Cursor: *chrono.NextCursor,
	})
	if chrono2.Entries[0].ID != 3 || chrono2.NextCursor != nil {
		t.Fatalf("chrono continuation wrong: %+v", chrono2)
	}
}

// TestLogLimitClampedToMax pins the read_logs ceiling.
func TestLogLimitClampedToMax(t *testing.T) {
	l := newLogHarness(t)
	for _, action := range []string{"a", "b", "c"} {
		l.append("alpha", store.PhaseRecon, store.ScopeInScope, action)
	}
	out := l.read(readLogsInput{
		Platform: "h1", Program: "alpha", Limit: l.h.cfg.Log.MaxPageSize * 10,
	})
	if out.Count != 3 {
		t.Fatalf("clamped read wrong: %+v", out)
	}
}

// TestLogEntryDefaultsAndVocabulary pins the append defaults and the
// refusal vocabulary end to end.
func TestLogEntryDefaultsAndVocabulary(t *testing.T) {
	l := newLogHarness(t)
	out := l.append("alpha", store.PhaseCapture, store.ScopePassive, "capture")
	if out.ID != 1 {
		t.Fatalf("entry id %d, want 1", out.ID)
	}
	entries := l.read(readLogsInput{
		Platform: "h1", Program: "alpha",
	})
	if len(entries.Entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(entries.Entries))
	}
	entry := entries.Entries[0]
	if entry.Refs != "none" {
		t.Fatalf("default refs not applied: %+v", entry)
	}
	if entry.TS == "" {
		t.Fatal("timestamp missing")
	}

	res, _ := l.h.server.appendLog(context.Background(), testRequest(typedJSON(appendLogInput{
		Platform: "h1", Program: "alpha", Phase: "wishful",
		Target: "t", Action: "a", Observed: "o",
		Scope: store.ScopeInScope,
	})))
	outcome := decodeOutcome(l.h.t, res)
	if outcome.Status != StatusRefused || outcome.Reason != ReasonInvalidVocabulary {
		t.Fatalf("bad phase must refuse: %+v", outcome)
	}

	res, _ = l.h.server.appendLog(context.Background(), testRequest(typedJSON(appendLogInput{
		Platform: "h1", Program: "bad/handle", Phase: store.PhaseRecon,
		Target: "t", Action: "a", Observed: "o",
		Scope: store.ScopeInScope,
	})))
	outcome = decodeOutcome(l.h.t, res)
	if outcome.Status != StatusRefused || outcome.Reason != ReasonInvalidInput {
		t.Fatalf("bad handle must refuse: %+v", outcome)
	}
}

// TestLogProgramExistenceRefused pins the unknown-program boundary on
// the log tools: a valid handle the platform does not list refuses
// with unknown_program, and no log database is materialized for it.
func TestLogProgramExistenceRefused(t *testing.T) {
	l := newLogHarness(t)

	res, _ := l.h.server.appendLog(context.Background(), testRequest(typedJSON(appendLogInput{
		Platform: "h1", Program: "ghost", Phase: store.PhaseRecon,
		Target: "t", Action: "a", Observed: "o", Scope: store.ScopeInScope,
	})))
	outcome := decodeOutcome(l.h.t, res)
	if outcome.Status != StatusRefused || outcome.Reason != ReasonUnknownProgram {
		l.h.t.Fatalf("append to unknown program must refuse: %+v", outcome)
	}

	res, _ = l.h.server.readLogs(context.Background(), testRequest(typedJSON(readLogsInput{
		Platform: "h1", Program: "ghost",
	})))
	outcome = decodeOutcome(l.h.t, res)
	if outcome.Status != StatusRefused || outcome.Reason != ReasonUnknownProgram {
		l.h.t.Fatalf("read of unknown program must refuse: %+v", outcome)
	}

	if _, err := os.Stat(filepath.Join(l.h.st.Dir(), "logs", "h1", "ghost.db")); err == nil {
		l.h.t.Fatal("refused append must not create a log database")
	}
}

// TestLogExistenceCheckPaysOneColdFetch pins the cache interaction:
// the check refetches a cold cache and rides a fresh one, so repeated
// appends after the first never re-probe the platform list.
func TestLogExistenceCheckPaysOneColdFetch(t *testing.T) {
	l := newLogHarness(t)
	l.append("alpha", store.PhaseRecon, store.ScopeInScope, "first")
	fetchesAfterFirst := l.h.fake.fetchCount()

	l.append("alpha", store.PhaseRecon, store.ScopeInScope, "second")
	l.read(readLogsInput{Platform: "h1", Program: "alpha"})
	if l.h.fake.fetchCount() != fetchesAfterFirst {
		l.h.t.Fatalf("warm cache must not refetch: %d fetches",
			l.h.fake.fetchCount())
	}
}

// TestLogExistenceFailureSurfacesAsTransport pins the availability
// contract: a cold cache plus a broken platform fails the call rather
// than logging to an unverified handle, and the failure maps to
// transport.
func TestLogExistenceFailureSurfacesAsTransport(t *testing.T) {
	l := newLogHarness(t)
	l.h.fake.programsErr = errFakeTransport

	res, _ := l.h.server.appendLog(context.Background(), testRequest(typedJSON(appendLogInput{
		Platform: "h1", Program: "alpha", Phase: store.PhaseRecon,
		Target: "t", Action: "a", Observed: "o", Scope: store.ScopeInScope,
	})))
	outcome := decodeOutcome(l.h.t, res)
	if outcome.Status != StatusFailed || outcome.Reason != ReasonTransport {
		l.h.t.Fatalf("existence check failure must read transport: %+v", outcome)
	}
	if _, err := os.Stat(filepath.Join(l.h.st.Dir(), "logs", "h1", "alpha.db")); err == nil {
		l.h.t.Fatal("failed existence check must not create a log database")
	}
}

// TestLogFiltersExact pins the exact-match phase and scope filters.
func TestLogFiltersExact(t *testing.T) {
	l := newLogHarness(t)
	l.append("alpha", store.PhaseRecon, store.ScopeInScope, "recon one")
	l.append("alpha", store.PhaseCapture, store.ScopePassive, "capture one")
	l.append("alpha", store.PhaseRecon, store.ScopeInScope, "recon two")

	filtered := l.read(readLogsInput{
		Platform: "h1", Program: "alpha", Phase: store.PhaseRecon,
	})
	if filtered.Count != 2 {
		t.Fatalf("phase filter wrong: %+v", filtered)
	}
	filtered = l.read(readLogsInput{
		Platform: "h1", Program: "alpha", Scope: store.ScopePassive,
	})
	if filtered.Count != 1 || filtered.Entries[0].Action != "capture one" {
		t.Fatalf("scope filter wrong: %+v", filtered)
	}
}

// TestLogPerProgramIsolation pins the per-program database boundary: one
// program's log never leaks into another's.
func TestLogPerProgramIsolation(t *testing.T) {
	l := newLogHarness(t)
	l.append("alpha", store.PhaseRecon, store.ScopeInScope, "alpha entry")
	l.append("beta", store.PhaseRecon, store.ScopeInScope, "beta entry")

	alpha := l.read(readLogsInput{Platform: "h1", Program: "alpha"})
	if alpha.Count != 1 || alpha.Entries[0].Action != "alpha entry" {
		t.Fatalf("alpha log wrong: %+v", alpha)
	}
	beta := l.read(readLogsInput{Platform: "h1", Program: "beta"})
	if beta.Count != 1 || beta.Entries[0].Action != "beta entry" {
		t.Fatalf("beta log wrong: %+v", beta)
	}
}

// TestLogIDsSequencedPerProgram pins the per-program counter: each
// program's log starts at id 1.
func TestLogIDsSequencedPerProgram(t *testing.T) {
	l := newLogHarness(t)
	first := l.append("alpha", store.PhaseRecon, store.ScopeInScope, "one")
	second := l.append("alpha", store.PhaseRecon, store.ScopeInScope, "two")
	if first.ID != 1 || second.ID != 2 {
		t.Fatalf("alpha sequence wrong: %d then %d", first.ID, second.ID)
	}
	other := l.append("beta", store.PhaseRecon, store.ScopeInScope, "beta one")
	if other.ID != 1 {
		t.Fatalf("beta must start its own counter: %d", other.ID)
	}
}

// TestClearLogsRefusesWithoutConfirmAndUnknownProgram pins the
// destructive gate and the existence check: no confirm refuses with
// confirm_required and deletes nothing, an unknown handle refuses with
// unknown_program, and neither path materializes a log database.
func TestClearLogsRefusesWithoutConfirmAndUnknownProgram(t *testing.T) {
	l := newLogHarness(t)
	l.append("alpha", store.PhaseRecon, store.ScopeInScope, "keep me")

	res, _ := l.h.server.clearLogs(context.Background(), testRequest(typedJSON(clearLogsInput{
		Platform: "h1", Program: "alpha", Confirm: false,
	})))
	outcome := decodeOutcome(l.h.t, res)
	if outcome.Status != StatusRefused || outcome.Reason != ReasonConfirmRequired {
		l.h.t.Fatalf("clear without confirm must refuse: %+v", outcome)
	}
	if got := l.read(readLogsInput{Platform: "h1", Program: "alpha"}); got.Count != 1 {
		l.h.t.Fatalf("refused clear must not delete: %d entries", got.Count)
	}

	res, _ = l.h.server.clearLogs(context.Background(), testRequest(typedJSON(clearLogsInput{
		Platform: "h1", Program: "ghost", Confirm: true,
	})))
	outcome = decodeOutcome(l.h.t, res)
	if outcome.Status != StatusRefused || outcome.Reason != ReasonUnknownProgram {
		l.h.t.Fatalf("clear of unknown program must refuse: %+v", outcome)
	}
	if _, err := os.Stat(filepath.Join(l.h.st.Dir(), "logs", "h1", "ghost.db")); err == nil {
		l.h.t.Fatal("refused clear must not create a log database")
	}
}

// TestClearLogsProgramScopeClearsOnlyThatProgram pins the program
// scoping: the named program empties, every other program's log
// survives.
func TestClearLogsProgramScopeClearsOnlyThatProgram(t *testing.T) {
	l := newLogHarness(t)
	l.append("alpha", store.PhaseRecon, store.ScopeInScope, "alpha one")
	l.append("alpha", store.PhaseRecon, store.ScopeInScope, "alpha two")
	l.append("beta", store.PhaseRecon, store.ScopeInScope, "beta one")

	res, err := l.h.server.clearLogs(context.Background(), testRequest(typedJSON(clearLogsInput{
		Platform: "h1", Program: "alpha", Confirm: true,
	})))
	if err != nil {
		l.h.t.Fatalf("program clear failed: %v", err)
	}
	if res.IsError {
		l.h.t.Fatalf("program clear refused: %s", res.Content)
	}
	var out clearLogsOutput
	decodeStructured(l.h.t, res, &out)
	if out.Cleared != 2 || out.Platform != "h1" || out.Program != "alpha" {
		l.h.t.Fatalf("program clear output wrong: %+v", out)
	}
	if got := l.read(readLogsInput{Platform: "h1", Program: "alpha"}); got.Count != 0 {
		l.h.t.Fatalf("alpha must be empty after the clear: %+v", got)
	}
	if got := l.read(readLogsInput{Platform: "h1", Program: "beta"}); got.Count != 1 {
		l.h.t.Fatalf("beta must survive a program-scoped clear: %+v", got)
	}
}

// TestClearLogsPlatformScopeClearsEveryProgram pins the platform-wide
// clear: every program's log empties in one call, a platform with no
// logs at all clears zero, and the id counter resets with the rows so
// a cleared log's new entries start at 1 again.
func TestClearLogsPlatformScopeClearsEveryProgram(t *testing.T) {
	l := newLogHarness(t)
	l.append("alpha", store.PhaseRecon, store.ScopeInScope, "alpha one")
	l.append("beta", store.PhaseRecon, store.ScopeInScope, "beta one")

	res, err := l.h.server.clearLogs(context.Background(), testRequest(typedJSON(clearLogsInput{
		Platform: "h1", Confirm: true,
	})))
	if err != nil {
		l.h.t.Fatalf("platform clear failed: %v", err)
	}
	if res.IsError {
		l.h.t.Fatalf("platform clear refused: %s", res.Content)
	}
	var out clearLogsOutput
	decodeStructured(l.h.t, res, &out)
	if out.Cleared != 2 || out.Platform != "h1" || out.Program != "" {
		l.h.t.Fatalf("platform clear output wrong: %+v", out)
	}
	for _, program := range []string{"alpha", "beta"} {
		if got := l.read(readLogsInput{Platform: "h1", Program: program}); got.Count != 0 {
			l.h.t.Fatalf("%s must be empty after the platform clear: %+v", program, got)
		}
	}

	next := l.append("alpha", store.PhaseRecon, store.ScopeInScope, "after clear")
	if next.ID != 1 {
		l.h.t.Fatalf("ids must restart at 1 after a clear: %d", next.ID)
	}

	res, err = l.h.server.clearLogs(context.Background(), testRequest(typedJSON(clearLogsInput{
		Platform: "h1", Program: "gamma-off", Confirm: true,
	})))
	if err != nil {
		l.h.t.Fatalf("clear of a listed program without a log failed: %v", err)
	}
	if res.IsError {
		l.h.t.Fatalf("clear of a listed program without a log refused: %s", res.Content)
	}
	out = clearLogsOutput{}
	decodeStructured(l.h.t, res, &out)
	if out.Cleared != 0 {
		l.h.t.Fatalf("a program with no log database must clear zero: %+v", out)
	}
}

// TestLogAccessSurvivesSharedCacheLoss pins the shared-DB independence
// fallback: once a log database exists on disk, the cached program list
// is no longer the only existence proof. A cold cache plus a broken
// platform still lets the existing program's log be read and appended
// to, while a handle with no log file refuses instead of logging to an
// unverified name.
func TestLogAccessSurvivesSharedCacheLoss(t *testing.T) {
	l := newLogHarness(t)
	l.append("alpha", store.PhaseRecon, store.ScopeInScope, "committed history")

	l.h.fake.programsErr = errFakeTransport
	l.stale()

	out := l.read(readLogsInput{Platform: "h1", Program: "alpha"})
	if out.Count != 1 {
		l.h.t.Fatalf("existing log must stay readable: %+v", out)
	}

	res, err := l.h.server.appendLog(context.Background(), testRequest(typedJSON(appendLogInput{
		Platform: "h1", Program: "alpha", Phase: store.PhaseRecon,
		Target: "https://example.com/", Action: "offline append",
		Observed: "accepted without the platform", Scope: store.ScopeInScope,
	})))
	if err != nil {
		l.h.t.Fatalf("offline append failed: %v", err)
	}
	if res.IsError {
		l.h.t.Fatalf("existing log must stay appendable: %s", res.Content)
	}
	var appended appendLogOutput
	decodeStructured(l.h.t, res, &appended)
	if appended.ID != 2 {
		l.h.t.Fatalf("append after read got id %d, want 2", appended.ID)
	}

	res, _ = l.h.server.appendLog(context.Background(), testRequest(typedJSON(appendLogInput{
		Platform: "h1", Program: "ghost", Phase: store.PhaseRecon,
		Target: "t", Action: "a", Observed: "o", Scope: store.ScopeInScope,
	})))
	outcome := decodeOutcome(l.h.t, res)
	if outcome.Status != StatusFailed || outcome.Reason != ReasonTransport {
		l.h.t.Fatalf("unknown handle under a broken platform must fail "+
			"as transport, not log: %+v", outcome)
	}
}

// TestLogAccessPrefersCacheThenFallsBackToFile pins the proof order on
// the happy path: a listed handle never consults the filesystem short
// circuit first is not observable, but a handle the cache does not
// list must still refuse when no log file exists - the file fallback
// never widens what can be logged to.
func TestUnlistedHandleWithoutLogFileStillRefuses(t *testing.T) {
	l := newLogHarness(t)
	l.stale()
	l.h.fake.programs = []platforms.Program{
		sampleProgram("h1", "alpha"),
	}
	l.h.fake.programsErr = nil

	res, _ := l.h.server.appendLog(context.Background(), testRequest(typedJSON(appendLogInput{
		Platform: "h1", Program: "ghost", Phase: store.PhaseRecon,
		Target: "t", Action: "a", Observed: "o", Scope: store.ScopeInScope,
	})))
	outcome := decodeOutcome(l.h.t, res)
	if outcome.Status != StatusRefused || outcome.Reason != ReasonUnknownProgram {
		l.h.t.Fatalf("unlisted handle without a log file must refuse: %+v", outcome)
	}
	if _, err := os.Stat(filepath.Join(l.h.st.Dir(), "logs", "h1", "ghost.db")); err == nil {
		l.h.t.Fatal("refused append must not create a log database")
	}
}

// TestMissingRequiredFieldsRefuseAsInvalidInput pins the required-field
// gate: a call with empty arguments refuses with invalid_input naming
// the missing fields, never a downstream unknown_platform refusal with
// an empty platform name. The gate mirrors the schemas' required lists,
// which the untyped handler path otherwise never enforces.
func TestMissingRequiredFieldsRefuseAsInvalidInput(t *testing.T) {
	h := newHarness(t)

	type caseSpec struct {
		name     string
		invoke   func() *mcp.CallToolResult
		missing  []string
		platform string
	}
	platformed := func(spec caseSpec) map[string]string {
		want := map[string]string{
			"status": StatusRefused, "reason": ReasonInvalidInput,
		}
		if spec.platform != "" {
			want["platform"] = spec.platform
		}
		return want
	}

	cases := []caseSpec{
		{
			name: "list_programs without platform",
			invoke: func() *mcp.CallToolResult {
				res, _ := h.server.listProgramsTool(context.Background(),
					testRequest(nil))
				return res
			},
			missing: []string{"platform"},
		},
		{
			name: "fetch_roe without handle",
			invoke: func() *mcp.CallToolResult {
				res, _ := h.server.fetchROETool(context.Background(),
					testRequest(typedJSON(fetchROEInput{Platform: "h1"})))
				return res
			},
			missing: []string{"handle"}, platform: "h1",
		},
		{
			name: "append_log without anything",
			invoke: func() *mcp.CallToolResult {
				res, _ := h.server.appendLog(context.Background(), testRequest(nil))
				return res
			},
			missing: []string{"action", "observed", "phase", "platform",
				"program", "scope", "target"},
		},
		{
			name: "read_logs without program",
			invoke: func() *mcp.CallToolResult {
				res, _ := h.server.readLogs(context.Background(),
					testRequest(typedJSON(readLogsInput{Platform: "h1"})))
				return res
			},
			missing: []string{"program"}, platform: "h1",
		},
		{
			name: "clear_logs without platform",
			invoke: func() *mcp.CallToolResult {
				res, _ := h.server.clearLogs(context.Background(), testRequest(nil))
				return res
			},
			missing: []string{"platform"},
		},
	}

	for _, spec := range cases {
		t.Run(spec.name, func(t *testing.T) {
			outcome := decodeOutcome(t, spec.invoke())
			for key, want := range platformed(spec) {
				if got := map[string]string{
					"status": outcome.Status, "reason": outcome.Reason,
					"platform": outcome.Platform,
				}[key]; got != want {
					t.Fatalf("outcome %s = %q, want %q: %+v", key, got, want, outcome)
				}
			}
			for _, field := range spec.missing {
				if !strings.Contains(outcome.Message, field) {
					t.Fatalf("refusal must name missing field %q: %+v", field, outcome)
				}
			}
		})
	}
}
