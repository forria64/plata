package server

import (
	"context"
	"fmt"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/forria/plata/internal/platforms"
	"github.com/forria/plata/internal/store"
)

// appendLogInput is one structured engagement log entry. Refs carries
// the standard's default when omitted; every other field is mandatory.
type appendLogInput struct {
	Platform string `json:"platform" jsonschema:"the platform name"`
	Program  string `json:"program" jsonschema:"the program handle"`
	// Phase is a checked vocabulary: due-diligence, recon, capture,
	// test, verification, submission.
	Phase string `json:"phase" jsonschema:"due-diligence | recon | capture | test | verification | submission"`
	// Target is the exact asset touched: full URL for HTTP actions,
	// host for infrastructure actions.
	Target string `json:"target" jsonschema:"the exact asset touched"`
	// Action is what was done, one sentence.
	Action string `json:"action" jsonschema:"what was done, one sentence"`
	// Observed carries evidence, not conclusions: status codes,
	// headers, payload fragments that matter.
	Observed string `json:"observed" jsonschema:"what happened, facts only"`
	// Refs are semicolon-separated references, or none. The only
	// optional field: it defaults to none.
	Refs string `json:"refs,omitempty" jsonschema:"semicolon-separated references, default none"`
	// Scope is a checked vocabulary: in-scope, out-of-scope, passive.
	Scope string `json:"scope" jsonschema:"in-scope | out-of-scope | passive"`
}

// appendLogOutput reports the stored entry.
type appendLogOutput struct {
	Platform string `json:"platform"`
	Program  string `json:"program"`
	ID       int64  `json:"id"`
	TS       string `json:"ts"`
}

// resolveProgram verifies the handle exists before any log access: a
// typo'd handle must refuse, never materialize an orphaned log
// database. Two proofs count. The primary one is the program cache,
// refreshed on the same lazy path as list_programs when stale, so a
// cold cache pays one platform fetch and a network failure surfaces
// without touching any log file. The fallback is the log database
// file itself: it is only ever created for a previously verified
// handle, so an existing file proves the handle even when the shared
// cache is cold, stale past repair, or the platform is unreachable -
// committed history stays readable and appendable under shared-DB
// loss.
func (s *Server) resolveProgram(
	ctx context.Context, platform platforms.Platform, handle string,
) *mcp.CallToolResult {
	result, err := s.Cache.Programs(ctx, platform)
	if err == nil {
		for _, row := range result.Rows {
			if row.Handle == handle {
				return nil
			}
		}
	}
	if s.Store.HasLog(platform.Name(), handle) {
		return nil
	}
	if err != nil {
		return s.platformFailure(err, platform.Name(), handle)
	}
	return s.refusedResult(ReasonUnknownProgram, platform.Name(), handle,
		fmt.Sprintf("unknown program %q on %s; handles are listed by "+
			"list_programs", handle, platform.Name()))
}

func (s *Server) appendLog(
	ctx context.Context, req *mcp.CallToolRequest,
) (*mcp.CallToolResult, error) {
	var input appendLogInput
	if res := s.decodeInput(req, &input); res != nil {
		return res, nil
	}
	if res := s.requireFields(input.Platform, map[string]string{
		"platform": input.Platform, "program": input.Program,
		"phase": input.Phase, "target": input.Target,
		"action": input.Action, "observed": input.Observed,
		"scope": input.Scope,
	}); res != nil {
		return res, nil
	}
	platform, res := s.resolvePlatform(input.Platform)
	if res != nil {
		return res, nil
	}
	if !platforms.ValidateHandle(input.Program) {
		res := s.refusedResult(ReasonInvalidInput, input.Platform, input.Program,
			fmt.Sprintf("invalid program handle %q", input.Program))
		return res, nil
	}
	if res := s.resolveProgram(ctx, platform, input.Program); res != nil {
		return res, nil
	}
	if !store.ValidPhase(input.Phase) {
		res := s.refusedResult(ReasonInvalidVocabulary, input.Platform, input.Program,
			fmt.Sprintf("invalid phase %q; valid values: due-diligence, recon, "+
				"capture, test, verification, submission", input.Phase))
		return res, nil
	}
	if !store.ValidScope(input.Scope) {
		res := s.refusedResult(ReasonInvalidVocabulary, input.Platform, input.Program,
			fmt.Sprintf("invalid scope %q; valid values: in-scope, out-of-scope, "+
				"passive", input.Scope))
		return res, nil
	}
	if input.Target == "" || input.Action == "" || input.Observed == "" {
		res := s.refusedResult(ReasonInvalidInput, input.Platform, input.Program,
			"target, action, and observed are required")
		return res, nil
	}

	logDB, err := s.Store.OpenLog(ctx, input.Platform, input.Program)
	if err != nil {
		return s.failedStorage(err, input.Platform, input.Program), nil
	}
	defer func() { _ = logDB.Close() }()

	id, ts, err := logDB.Append(ctx, store.LogAppend{
		Phase: input.Phase, Target: input.Target, Refs: input.Refs,
		Action: input.Action, Observed: input.Observed, Scope: input.Scope,
	}, time.Now())
	if err != nil {
		return s.failedStorage(err, input.Platform, input.Program), nil
	}
	return okResult(appendLogOutput{
		Platform: input.Platform,
		Program:  input.Program,
		ID:       id,
		TS:       ts,
	})
}

// readLogsInput selects one keyset page of a program's log.
type readLogsInput struct {
	Platform string `json:"platform" jsonschema:"the platform name"`
	Program  string `json:"program" jsonschema:"the program handle"`
	// Phase filters exactly; empty keeps all.
	Phase string `json:"phase,omitempty" jsonschema:"optional exact phase filter"`
	// Scope filters exactly; empty keeps all.
	Scope string `json:"scope,omitempty" jsonschema:"optional exact scope filter"`
	// Query is a case-insensitive substring over target, action,
	// and observed.
	Query string `json:"query,omitempty" jsonschema:"optional substring filter"`
	// Order: recent (default, newest first) or chrono (oldest first).
	Order string `json:"order,omitempty" jsonschema:"recent | chrono"`
	// Cursor is the last seen entry id; absent starts at the end
	// (recent) or the beginning (chrono).
	Cursor int64 `json:"cursor,omitempty" jsonschema:"last seen entry id for pagination"`
	// Limit caps the page, bounded by log.max_page_size.
	Limit int `json:"limit,omitempty" jsonschema:"page size, defaults to log.default_page_size"`
}

// readLogsOutput is one page of entries with the cursor for the next.
type readLogsOutput struct {
	Platform   string           `json:"platform"`
	Program    string           `json:"program"`
	Count      int              `json:"count"`
	Entries    []store.LogEntry `json:"entries"`
	NextCursor *int64           `json:"next_cursor"`
}

func (s *Server) readLogs(
	ctx context.Context, req *mcp.CallToolRequest,
) (*mcp.CallToolResult, error) {
	var input readLogsInput
	if res := s.decodeInput(req, &input); res != nil {
		return res, nil
	}
	if res := s.requireFields(input.Platform, map[string]string{
		"platform": input.Platform, "program": input.Program,
	}); res != nil {
		return res, nil
	}
	platform, res := s.resolvePlatform(input.Platform)
	if res != nil {
		return res, nil
	}
	if !platforms.ValidateHandle(input.Program) {
		res := s.refusedResult(ReasonInvalidInput, input.Platform, input.Program,
			fmt.Sprintf("invalid program handle %q", input.Program))
		return res, nil
	}
	if res := s.resolveProgram(ctx, platform, input.Program); res != nil {
		return res, nil
	}
	if input.Phase != "" && !store.ValidPhase(input.Phase) {
		res := s.refusedResult(ReasonInvalidVocabulary, input.Platform, input.Program,
			fmt.Sprintf("invalid phase %q", input.Phase))
		return res, nil
	}
	if input.Scope != "" && !store.ValidScope(input.Scope) {
		res := s.refusedResult(ReasonInvalidVocabulary, input.Platform, input.Program,
			fmt.Sprintf("invalid scope %q", input.Scope))
		return res, nil
	}
	order, ok := normalizeOrder(input.Order)
	if !ok {
		res := s.refusedResult(ReasonInvalidVocabulary, input.Platform, input.Program,
			fmt.Sprintf("invalid order %q; valid values: recent, chrono", input.Order))
		return res, nil
	}

	limit := input.Limit
	if limit <= 0 {
		limit = s.Config.Log.DefaultPageSize
	}
	if limit > s.Config.Log.MaxPageSize {
		limit = s.Config.Log.MaxPageSize
	}

	logDB, err := s.Store.OpenLog(ctx, input.Platform, input.Program)
	if err != nil {
		return s.failedStorage(err, input.Platform, input.Program), nil
	}
	defer func() { _ = logDB.Close() }()

	entries, nextCursor, hasMore, err := logDB.List(ctx, store.LogFilter{
		Phase:  input.Phase,
		Scope:  input.Scope,
		Query:  input.Query,
		Order:  order,
		Cursor: input.Cursor,
		Limit:  limit,
	})
	if err != nil {
		return s.failedStorage(err, input.Platform, input.Program), nil
	}
	out := readLogsOutput{
		Platform: input.Platform,
		Program:  input.Program,
		Count:    len(entries),
		Entries:  entries,
	}
	if hasMore {
		out.NextCursor = &nextCursor
	}
	return okResult(out)
}

// resolvePlatform looks the platform up in the registry. An unknown
// name is a refusal; the zero output keeps the error result as the
// only signal.
func (s *Server) resolvePlatform(name string) (platforms.Platform, *mcp.CallToolResult) {
	platform, ok := s.Registry.Get(name)
	if !ok {
		return nil, s.refusedResult(ReasonUnknownPlatform, name, "",
			fmt.Sprintf("unknown platform %q; configured platforms "+
				"are listed by list_platforms", name))
	}
	return platform, nil
}

// clearLogsInput selects what to clear. Confirm gates the destruction:
// clear_logs removes committed engagement history, so it refuses until
// the caller passes confirm explicitly.
type clearLogsInput struct {
	Platform string `json:"platform" jsonschema:"the platform name"`
	// Program scopes the clear to one program's log; omit it to clear
	// every program's log on the platform.
	Program string `json:"program,omitempty" jsonschema:"optional program handle; omit to clear the whole platform's logs"`
	// Confirm must be true; the refusal names confirm_required. It is
	// schema-optional so an omitted field reaches the refusal path
	// instead of dying in SDK argument validation.
	Confirm bool `json:"confirm,omitempty" jsonschema:"must be true; clear_logs is destructive"`
}

// clearLogsOutput reports what was removed. Program is omitted for a
// platform-wide clear.
type clearLogsOutput struct {
	Platform string `json:"platform"`
	Program  string `json:"program,omitempty"`
	Cleared  int64  `json:"cleared"`
}

func (s *Server) clearLogs(
	ctx context.Context, req *mcp.CallToolRequest,
) (*mcp.CallToolResult, error) {
	var input clearLogsInput
	if res := s.decodeInput(req, &input); res != nil {
		return res, nil
	}
	if res := s.requireFields(input.Platform, map[string]string{
		"platform": input.Platform,
	}); res != nil {
		return res, nil
	}
	platform, res := s.resolvePlatform(input.Platform)
	if res != nil {
		return res, nil
	}
	if !input.Confirm {
		res := s.refusedResult(ReasonConfirmRequired, input.Platform, input.Program,
			"clear_logs is destructive; set confirm to true to delete the "+
				"selected engagement log entries")
		return res, nil
	}

	if input.Program == "" {
		cleared, err := s.Store.ClearPlatformLogs(ctx, input.Platform)
		if err != nil {
			return s.failedStorage(err, input.Platform, ""), nil
		}
		return okResult(clearLogsOutput{Platform: input.Platform, Cleared: cleared})
	}

	if !platforms.ValidateHandle(input.Program) {
		res := s.refusedResult(ReasonInvalidInput, input.Platform, input.Program,
			fmt.Sprintf("invalid program handle %q", input.Program))
		return res, nil
	}
	if res := s.resolveProgram(ctx, platform, input.Program); res != nil {
		return res, nil
	}
	cleared, err := s.Store.ClearLog(ctx, input.Platform, input.Program)
	if err != nil {
		return s.failedStorage(err, input.Platform, input.Program), nil
	}
	return okResult(clearLogsOutput{
		Platform: input.Platform,
		Program:  input.Program,
		Cleared:  cleared,
	})
}
