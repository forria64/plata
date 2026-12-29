package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/forria64/plata/internal/platforms"
	"github.com/forria64/plata/internal/query"
)

// Server owns the tool handlers. It consumes the shared read service
// and the platform contract only; wiring constructs the concrete
// platforms and the enabled set.
type Server struct {
	// Service is the shared read service supplied by wiring.
	Service *query.Service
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
		Description: "Check every configured bug bounty platform live: " +
			"credentials verified, reachability probed. Disabled platforms " +
			"are listed unprobed. Never serves cached status.",
	}, s.listPlatforms)

	add(&mcp.Tool{
		Name: "list_programs",
		Description: "List one platform's public programs from the " +
			"configured cache (default 24h); stale caches refetch on the call. " +
			"Filters: query substring on handle/name, submission_state exact " +
			"case-insensitive, offers_bounties bool, started_after/started_before " +
			"ISO bounds, sort age|handle|name, limit (0 uses list.default_limit).",
	}, s.listProgramsTool)

	add(&mcp.Tool{
		Name: "fetch_roe",
		Description: "Fetch one program's Rules of Engagement (ROE) " +
			"from one platform: program meta, the structured scope table, " +
			"and the policy text where the platform exposes one. Cached as " +
			"one document under cache.ttl_hours (default 24h).",
	}, s.fetchROETool)

	s.registerDoc(mcpServer)
}

// listPlatformsInput takes no arguments.
type listPlatformsInput struct{}

// listPlatformsOutput aliases the shared read model.
type listPlatformsOutput = query.PlatformList

func (s *Server) listPlatforms(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var input listPlatformsInput
	if res := s.decodeInput(req, &input); res != nil {
		return res, nil
	}
	out, err := s.Service.Platforms(ctx)
	if err != nil {
		return s.queryFailure(err, "", ""), nil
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
	Limit int `json:"limit,omitempty" jsonschema:"row cap, 0 uses list.default_limit"`
}

// listProgramsOutput aliases the shared read model.
type listProgramsOutput = query.ProgramList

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
	return s.listPrograms(ctx, input.Platform, input)
}

func (s *Server) listPrograms(
	ctx context.Context, platformName string, input listProgramsInput,
) (*mcp.CallToolResult, error) {
	result, err := s.Service.Programs(ctx, platformName, query.ProgramFilters{
		Query:           input.Query,
		SubmissionState: input.SubmissionState,
		OffersBounties:  input.OffersBounties,
		StartedAfter:    input.StartedAfter,
		StartedBefore:   input.StartedBefore,
		Sort:            input.Sort,
		Limit:           input.Limit,
	})
	if err != nil {
		return s.queryFailure(err, platformName, ""), nil
	}
	return okResult(result)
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
	return s.fetchROE(ctx, input.Platform, input)
}

func (s *Server) fetchROE(
	ctx context.Context, platformName string, input fetchROEInput,
) (*mcp.CallToolResult, error) {
	view, err := s.Service.ROE(ctx, platformName, input.Handle)
	if err != nil {
		return s.queryFailure(err, platformName, input.Handle), nil
	}
	return okResult(view)
}

// queryFailure maps the shared service errors into the outcome
// vocabulary, preserving the platform failure distinctions.
func (s *Server) queryFailure(err error, platform, handle string) *mcp.CallToolResult {
	switch {
	case errors.Is(err, query.ErrUnknownPlatform):
		return s.refusedResult(ReasonUnknownPlatform, platform, handle,
			fmt.Sprintf("unknown platform %q; configured platforms are listed by list_platforms", platform))
	case errors.Is(err, query.ErrUnknownProgram):
		return s.refusedResult(ReasonUnknownProgram, platform, handle,
			fmt.Sprintf("no program %q on %s", handle, platform))
	case errors.Is(err, query.ErrPlatformDisabled):
		return s.refusedResult(ReasonInvalidInput, platform, handle,
			fmt.Sprintf("platform %q is disabled in config", platform))
	case errors.Is(err, query.ErrInvalidVocabulary):
		return s.refusedResult(ReasonInvalidVocabulary, platform, handle, err.Error())
	case errors.Is(err, query.ErrInvalidHandle):
		return s.refusedResult(ReasonInvalidInput, platform, handle,
			fmt.Sprintf("invalid program handle %q", handle))
	case errors.Is(err, query.ErrInvalidInput):
		return s.refusedResult(ReasonInvalidInput, platform, handle, err.Error())
	case errors.Is(err, query.ErrStorage):
		return s.failedStorage(err, platform, handle)
	}
	return s.platformFailure(err, platform, handle)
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
