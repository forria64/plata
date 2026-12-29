package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/forria/plata/internal/config"
	"github.com/forria/plata/internal/platforms"
	"github.com/forria/plata/internal/query"
)

// Server owns the tool handlers. It consumes the platform contract
// only; wiring constructs the concrete platforms and the enabled set.
type Server struct {
	Registry *platforms.Registry
	// Enabled gates tool registration and live probing per platform,
	// mirrored from config at wiring time.
	Enabled map[string]bool
	Cache   *Cache
	Config  *config.Config
	Logger  *slog.Logger
}

// Register attaches the platform-facing tools to the MCP server.
// The tools are platform-agnostic: the platform is a parameter, so the
// client surface is fixed and a new platform never changes the tool
// list. Handlers are untyped and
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

	s.registerDoc(mcpServer)
}

// Preamble is the scope note the core tools carry.
const Preamble = "BUG BOUNTY PROGRAM DATA ONLY: read-only bug bounty " +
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
	Platform  string          `json:"platform"`
	FetchedAt string          `json:"fetched_at"`
	Cached    bool            `json:"cached"`
	Count     int             `json:"count"`
	Programs  []query.Program `json:"programs"`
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
	if input.Sort != "" && !query.ValidSort(input.Sort) {
		res := s.refusedResult(ReasonInvalidVocabulary, platform.Name(), "",
			fmt.Sprintf("unknown sort %q; valid values: age, handle, name", input.Sort))
		return res, nil
	}

	result, err := s.Cache.Programs(ctx, platform)
	if err != nil {
		return s.platformFailure(err, platform.Name(), ""), nil
	}

	options := query.OptionsFromConfig(s.Config)
	shown, count, err := query.FilterPrograms(result.Rows, query.ProgramFilters{
		Query:           input.Query,
		SubmissionState: input.SubmissionState,
		OffersBounties:  input.OffersBounties,
		StartedAfter:    input.StartedAfter,
		StartedBefore:   input.StartedBefore,
		Sort:            input.Sort,
		Limit:           options.LimitOrDefault(input.Limit),
	})
	if err != nil {
		res := s.refusedResult(ReasonInvalidInput, platform.Name(), "", err.Error())
		return res, nil
	}

	programs := make([]query.Program, 0, len(shown))
	for _, row := range shown {
		programs = append(programs, query.ProgramFromRow(row))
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

	view, err := query.ROEFromRow(result.Row, result.Cached)
	if err != nil {
		return s.failedStorage(err, platform.Name(), input.Handle), nil
	}
	return okResult(view)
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
