package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/forria/plata/internal/config"
	"github.com/forria/plata/internal/platforms"
	"github.com/forria/plata/internal/store"
)

// Server owns the tool handlers. It consumes the platform contract
// only; wiring constructs the concrete platforms and the enabled set.
type Server struct {
	Registry *platforms.Registry
	// Enabled gates tool registration and live probing per platform,
	// mirrored from config at wiring time.
	Enabled map[string]bool
	Store   *store.Store
	Cache   *Cache
	Config  *config.Config
	Logger  *slog.Logger
}

// Register attaches the platform-facing tools to the MCP server.
// The tools are platform-agnostic: the platform is a parameter, the
// same pattern as the log tools, so the client surface is fixed and a
// new platform never changes the tool list. Handlers are untyped and
// build their results by hand (see okResult), so the schemas are the
// hand-written ones in schemas.go.
func (s *Server) Register(mcpServer *mcp.Server) {
	add := func(tool *mcp.Tool, h mcp.ToolHandler) {
		tool.InputSchema = inputSchemas[tool.Name]
		tool.OutputSchema = outputSchemas[tool.Name]
		mcpServer.AddTool(tool, h)
	}

	add(&mcp.Tool{
		Name: "list_platforms",
		Description: Preamble + " Check every configured bug bounty " +
			"platform live: credentials verified, reachability probed. " +
			"Disabled platforms are listed unprobed. Never serves cached " +
			"status.",
	}, s.listPlatforms)

	add(&mcp.Tool{
		Name: "list_programs",
		Description: Preamble + " List one platform's public programs " +
			"from the 24h cache; stale caches refetch on the call. Filters: " +
			"query substring on handle/name, submission_state exact, " +
			"offers_bounties bool, started_after/started_before ISO bounds, " +
			"sort age|handle|name, limit.",
	}, s.listProgramsTool)

	add(&mcp.Tool{
		Name: "fetch_roe",
		Description: Preamble + " Fetch one program's Rules of " +
			"Engagement (ROE) from one platform: program meta, the " +
			"structured scope table, the disclosed-report digest, and the " +
			"policy text where the platform exposes one. Cached as one " +
			"document for 24h.",
	}, s.fetchROETool)

	add(&mcp.Tool{
		Name: "append_log",
		Description: "BUG BOUNTY LOGGING ONLY: Append one structured " +
			"engagement log entry for one program. phase and scope are " +
			"checked vocabularies; the server assigns the timestamp and " +
			"the sequential entry id.",
	}, s.appendLog)

	add(&mcp.Tool{
		Name: "read_logs",
		Description: "BUG BOUNTY LOGGING ONLY: Read one program's " +
			"engagement log. order recent (default) walks newest first, " +
			"chrono oldest first; cursor is the last seen entry id for " +
			"keyset pagination; phase and scope filter exactly, query " +
			"filters by substring.",
	}, s.readLogs)

	add(&mcp.Tool{
		Name: "clear_logs",
		Description: "BUG BOUNTY LOGGING ONLY: Delete one program's " +
			"engagement log entries, or every program's log on one " +
			"platform (omit program). A platform-wide clear reports 0 " +
			"when no log files exist. Local-only and destructive; " +
			"refuses with confirm_required unless confirm is true.",
	}, s.clearLogs)

	s.registerDoc(mcpServer)
}

// Preamble is the scope note the core tools carry.
const Preamble = "BUG BOUNTY LOGGING ONLY: read-only bug bounty " +
	"program data; never for website or domain recon (use the recon " +
	"server)."

// listPlatformsInput takes no arguments.
type listPlatformsInput struct{}

// platformStatus is one platform's live probe row. A disabled platform
// lists unprobed with null status fields.
type platformStatus struct {
	Name          string `json:"name"`
	Enabled       bool   `json:"enabled"`
	Reachable     *bool  `json:"reachable"`
	Authenticated *bool  `json:"authenticated"`
	Detail        string `json:"detail"`
}

// listPlatformsOutput is the list_platforms payload.
type listPlatformsOutput struct {
	CheckedAt string           `json:"checked_at"`
	Platforms []platformStatus `json:"platforms"`
}

func (s *Server) listPlatforms(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var input listPlatformsInput
	if res := s.decodeInput(req, &input); res != nil {
		return res, nil
	}
	checkedAt := time.Now().UTC().Format(time.RFC3339)
	out := listPlatformsOutput{
		CheckedAt: checkedAt,
		Platforms: make([]platformStatus, 0, len(s.Registry.Platforms())),
	}
	for _, platform := range s.Registry.Platforms() {
		status := platformStatus{
			Name:    platform.Name(),
			Enabled: s.Enabled[platform.Name()],
			Detail:  "disabled",
		}
		if status.Enabled {
			health, err := platform.Health(ctx)
			if err != nil {
				return s.failedResult(err, platform.Name(), ""), nil
			}
			reachable := health.Reachable
			authenticated := health.Authenticated
			status.Reachable = &reachable
			status.Authenticated = &authenticated
			status.Detail = health.Detail
		}
		out.Platforms = append(out.Platforms, status)
	}
	return okResult(out)
}

// listProgramsInput carries the platform name and the
// platform-agnostic filters.
type listProgramsInput struct {
	// Platform is the platform name; unknown names refuse.
	Platform string `json:"platform" jsonschema:"the platform name"`
	// Query is a case-insensitive substring over handle and name.
	Query string `json:"query,omitempty" jsonschema:"case-insensitive substring on handle/name"`
	// SubmissionState is an exact case-insensitive match.
	SubmissionState string `json:"submission_state,omitempty" jsonschema:"exact case-insensitive submission state"`
	// OffersBounties filters the bounty flag; omit to keep both.
	OffersBounties *bool `json:"offers_bounties,omitempty" jsonschema:"true keeps bounty programs, false keeps the rest"`
	// StartedAfter/StartedBefore bound started_accepting_at (ISO date
	// or timestamp); programs without a date are excluded when set.
	StartedAfter  string `json:"started_after,omitempty" jsonschema:"ISO date or timestamp, e.g. 2026-01-31"`
	StartedBefore string `json:"started_before,omitempty" jsonschema:"ISO date or timestamp"`
	// Sort: age (newest first, undated last), handle, or name.
	Sort string `json:"sort,omitempty" jsonschema:"age | handle | name"`
	// Limit caps the rows; the JSON count reports the untruncated total.
	Limit int `json:"limit,omitempty" jsonschema:"row cap, defaults to list.default_limit"`
}

// listProgramsOutput is the list_programs payload.
type listProgramsOutput struct {
	Platform  string        `json:"platform"`
	FetchedAt string        `json:"fetched_at"`
	Cached    bool          `json:"cached"`
	Count     int           `json:"count"`
	Programs  []programJSON `json:"programs"`
}

// listProgramsTool decodes the arguments and resolves the platform so
// the core handler keeps the contract-only seam.
func (s *Server) listProgramsTool(
	ctx context.Context, req *mcp.CallToolRequest,
) (*mcp.CallToolResult, error) {
	var input listProgramsInput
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
	return s.listPrograms(ctx, platform, input)
}

func (s *Server) listPrograms(
	ctx context.Context, platform platforms.Platform, input listProgramsInput,
) (*mcp.CallToolResult, error) {
	if input.Sort != "" && input.Sort != "age" &&
		input.Sort != "handle" && input.Sort != "name" {
		res := s.refusedResult(ReasonInvalidVocabulary, platform.Name(), "",
			fmt.Sprintf("unknown sort %q; valid values: age, handle, name", input.Sort))
		return res, nil
	}

	result, err := s.Cache.Programs(ctx, platform)
	if err != nil {
		return s.platformFailure(err, platform.Name(), ""), nil
	}

	shown, count, err := filterPrograms(result.Rows, programFilters{
		Query:           input.Query,
		SubmissionState: input.SubmissionState,
		OffersBounties:  input.OffersBounties,
		StartedAfter:    input.StartedAfter,
		StartedBefore:   input.StartedBefore,
		Sort:            input.Sort,
		Limit:           s.limitOrDefault(input.Limit),
	})
	if err != nil {
		res := s.refusedResult(ReasonInvalidInput, platform.Name(), "", err.Error())
		return res, nil
	}

	programs := make([]programJSON, 0, len(shown))
	for _, row := range shown {
		programs = append(programs, programToJSON(row))
	}
	return okResult(listProgramsOutput{
		Platform:  platform.Name(),
		FetchedAt: result.FetchedAt,
		Cached:    result.Cached,
		Count:     count,
		Programs:  programs,
	})
}

// fetchROEInput names one platform and program.
type fetchROEInput struct {
	// Platform is the platform name; unknown names refuse.
	Platform string `json:"platform" jsonschema:"the platform name"`
	Handle   string `json:"handle" jsonschema:"the program handle"`
}

// fetchROEOutput is the fetch_roe payload: one cached ROE document.
// Scope and Hacktivity are typed any for the same reason as Extra in
// programJSON: raw JSON must not be inferred as a byte array.
type fetchROEOutput struct {
	Platform   string      `json:"platform"`
	Handle     string      `json:"handle"`
	FetchedAt  string      `json:"fetched_at"`
	Cached     bool        `json:"cached"`
	Meta       programJSON `json:"meta"`
	Policy     *string     `json:"policy"`
	Scope      any         `json:"scope"`
	Hacktivity any         `json:"hacktivity"`
}

func (s *Server) fetchROETool(
	ctx context.Context, req *mcp.CallToolRequest,
) (*mcp.CallToolResult, error) {
	var input fetchROEInput
	if res := s.decodeInput(req, &input); res != nil {
		return res, nil
	}
	if res := s.requireFields(input.Platform, map[string]string{
		"platform": input.Platform, "handle": input.Handle,
	}); res != nil {
		return res, nil
	}
	platform, res := s.resolvePlatform(input.Platform)
	if res != nil {
		return res, nil
	}
	return s.fetchROE(ctx, platform, input)
}

func (s *Server) fetchROE(
	ctx context.Context, platform platforms.Platform, input fetchROEInput,
) (*mcp.CallToolResult, error) {
	if !platforms.ValidateHandle(input.Handle) {
		res := s.refusedResult(ReasonInvalidInput, platform.Name(), input.Handle,
			fmt.Sprintf("invalid program handle %q", input.Handle))
		return res, nil
	}

	result, err := s.Cache.ROE(ctx, platform, input.Handle)
	if err != nil {
		if errors.Is(err, platforms.ErrUnknownProgram) {
			res := s.refusedResult(ReasonUnknownProgram, platform.Name(), input.Handle,
				fmt.Sprintf("no program %q on %s", input.Handle, platform.Name()))
			return res, nil
		}
		return s.platformFailure(err, platform.Name(), input.Handle), nil
	}

	meta := programJSON{}
	if err := decodeCachedJSON(result.Row.MetaJSON, &meta); err != nil {
		return s.failedStorage(err, platform.Name(), input.Handle), nil
	}
	var scope, hacktivity any
	for _, part := range []struct {
		raw  string
		dest *any
	}{
		{result.Row.ScopeJSON, &scope},
		{result.Row.HacktivityJSON, &hacktivity},
	} {
		if part.raw == "" {
			continue
		}
		if err := json.Unmarshal([]byte(part.raw), part.dest); err != nil {
			*part.dest = part.raw
		}
	}
	return okResult(fetchROEOutput{
		Platform:   result.Row.Platform,
		Handle:     result.Row.Handle,
		FetchedAt:  result.Row.FetchedAt,
		Cached:     result.Cached,
		Meta:       meta,
		Policy:     result.Row.PolicyJSON,
		Scope:      scope,
		Hacktivity: hacktivity,
	})
}

// platformFailure maps a platform error into the outcome vocabulary:
// auth failures and transport failures carry distinct reasons.
func (s *Server) platformFailure(err error, platform, handle string) *mcp.CallToolResult {
	var authErr *platforms.AuthError
	if errors.As(err, &authErr) {
		return s.failedAuth(err, platform, handle)
	}
	return s.failedResult(err, platform, handle)
}

func (s *Server) limitOrDefault(limit int) int {
	if limit <= 0 {
		return s.Config.List.DefaultLimit
	}
	return limit
}

// decodeCachedJSON unmarshals one cached document's JSON payload into
// the wire shape. Unknown fields are ignored: the cached payload is
// platform data the projection already shaped, so only structural
// corruption surfaces here.
func decodeCachedJSON(payload string, out any) error {
	if err := json.Unmarshal([]byte(payload), out); err != nil {
		return fmt.Errorf("decoding cached document: %w", err)
	}
	return nil
}

// normalizeOrder validates the read_logs order vocabulary exactly as
// the input schema advertises it, defaulting to recent.
func normalizeOrder(order string) (string, bool) {
	switch order {
	case "":
		return store.OrderRecent, true
	case store.OrderRecent, store.OrderChronological:
		return order, true
	}
	return "", false
}
