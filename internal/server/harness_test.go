package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/forria64/plata/internal/config"
	"github.com/forria64/plata/internal/platforms"
	"github.com/forria64/plata/internal/query"
	"github.com/forria64/plata/internal/store"
)

// harness wires a full server against a temp store and one fake
// platform named h1 (the fake lives in fake_platform_test.go); the op
// table asserts against each handler's JSON output shape.
type harness struct {
	t       *testing.T
	shared  *store.SharedDB
	cache   *query.Cache
	server  *Server
	fake    *fakePlatform
	enabled map[string]bool
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	cfg, err := config.LoadDefault()
	if err != nil {
		t.Fatalf("default config: %v", err)
	}
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	shared, err := st.OpenShared(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = shared.Close() })

	fake := newFakePlatform("h1")
	fake.programs = []platforms.Program{
		sampleProgram("h1", "alpha"),
		sampleProgram("h1", "beta"),
		sampleProgram("h1", "gamma-off"),
	}
	fake.programs[2].OffersBounties = false
	fake.programs[2].StartedAcceptingAt = strPtr("2025-01-01T00:00:00Z")
	fake.roeByHandle["alpha"] = sampleROE("h1", "alpha")

	if err := shared.UpsertPlatform(context.Background(), "h1", true); err != nil {
		t.Fatal(err)
	}
	registry, err := platforms.NewRegistry([]platforms.Platform{fake})
	if err != nil {
		t.Fatal(err)
	}
	cache := query.NewCache(shared, cfg.Cache.TTLHours)
	cache.Now = func() time.Time {
		return time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	}
	enabled := map[string]bool{"h1": true}
	service := query.NewService(registry, enabled, cache, query.OptionsFromConfig(cfg))
	server := &Server{
		Service: service,
		Logger:  slog.New(slog.NewTextHandler(os.Stderr, nil)),
	}
	return &harness{
		t:       t,
		shared:  shared,
		cache:   cache,
		server:  server,
		fake:    fake,
		enabled: enabled,
	}
}

func strPtr(value string) *string { return &value }

// typedJSON marshals an input struct to the raw argument payload a
// client would send.
func typedJSON(input any) json.RawMessage {
	data, err := json.Marshal(input)
	if err != nil {
		panic(fmt.Sprintf("marshal test input: %v", err))
	}
	return data
}

// testRequest fabricates a CallToolRequest carrying raw arguments, the
// seam untyped handlers decode from.
func testRequest(args json.RawMessage) *mcp.CallToolRequest {
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{}}
	req.Params.Arguments = args
	return req
}

// op describes one tool operation over the direct handler seam: the
// full MCP wire path is covered separately by the in-memory transport
// test.
type op struct {
	Name     string         `json:"name"`
	Tool     string         `json:"tool"`
	Platform string         `json:"platform,omitempty"`
	Handle   string         `json:"handle,omitempty"`
	Query    string         `json:"query,omitempty"`
	Limit    int            `json:"limit,omitempty"`
	Sort     string         `json:"sort,omitempty"`
	Warmup   bool           `json:"warmup,omitempty"`
	Want     map[string]any `json:"want"`
}

// runOperation executes one op through the same handler the SDK binds,
// so a refusal surfaces as an error result with the structured outcome,
// not as a transport error.
func (h *harness) runOperation(t *testing.T, operation op) {
	t.Helper()
	if operation.Warmup {
		warmOutcome, _ := h.invoke(operation)
		if warmOutcome != nil {
			t.Fatalf("warmup failed: %+v", warmOutcome)
		}
	}
	outcome, out := h.invoke(operation)
	expectsOutcome := false
	if _, ok := operation.Want["outcome_reason"]; ok {
		expectsOutcome = true
	}
	if _, ok := operation.Want["outcome_status"]; ok {
		expectsOutcome = true
	}
	if outcome != nil {
		if !expectsOutcome {
			t.Fatalf("unexpected error outcome: %+v", outcome)
		}
		gotReason := outcome.Reason
		if want, ok := operation.Want["outcome_reason"].(string); ok {
			if gotReason != want {
				t.Fatalf("outcome reason %q, want %q", gotReason, want)
			}
		}
		if wantStatus, ok := operation.Want["outcome_status"].(string); ok {
			if outcome.Status != wantStatus {
				t.Fatalf("outcome status %q, want %q", outcome.Status, wantStatus)
			}
		}
		return
	}
	if expectsOutcome {
		t.Fatalf("expected error outcome, got success: %v", out)
	}
	assertWantKeys(t, operation.Want, out)
}

// invoke dispatches one op to its handler, returning the error outcome
// or the JSON output shape decoded from the structured content. The
// handlers are untyped, so the harness reads the same bytes a client
// reads; decoding them here keeps the assertions order-insensitive
// while the dedicated tripwire test pins the actual key order.
func (h *harness) invoke(operation op) (*ToolOutcome, map[string]any) {
	h.t.Helper()
	var result *mcp.CallToolResult

	switch operation.Tool {
	case "list_platforms":
		result, _ = h.server.listPlatforms(context.Background(),
			testRequest(nil))
	case "list_programs":
		result, _ = h.server.listProgramsTool(context.Background(),
			testRequest(typedJSON(listProgramsInput{
				Platform: operation.Platform,
				Query:    operation.Query,
				Sort:     operation.Sort,
				Limit:    operation.Limit,
			})))
	case "fetch_roe":
		result, _ = h.server.fetchROETool(context.Background(),
			testRequest(typedJSON(fetchROEInput{
				Platform: operation.Platform,
				Handle:   operation.Handle,
			})))
	default:
		h.t.Fatalf("unknown op tool %q", operation.Tool)
	}

	if result == nil {
		h.t.Fatalf("handler returned nil result")
	}
	if result.IsError {
		return decodeOutcome(h.t, result), nil
	}
	var shape map[string]any
	if err := json.Unmarshal(result.StructuredContent.(json.RawMessage), &shape); err != nil {
		h.t.Fatalf("structured content is not a JSON object: %v", err)
	}
	// list_platforms reports its platforms as an array; expose the
	// count as a key the op table can assert on.
	if operation.Tool == "list_platforms" {
		if platformsArray, ok := shape["platforms"].([]any); ok {
			shape["count_platforms"] = float64(len(platformsArray))
			if len(platformsArray) > 0 {
				if first, ok := platformsArray[0].(map[string]any); ok {
					shape["reachable"] = first["reachable"]
					shape["authenticated"] = first["authenticated"]
					shape["detail"] = first["detail"]
				}
			}
		}
	}
	return nil, shape
}

func decodeOutcome(t *testing.T, result *mcp.CallToolResult) *ToolOutcome {
	t.Helper()
	wire, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatalf("structured content marshal: %v", err)
	}
	var outcome ToolOutcome
	if err := json.Unmarshal(wire, &outcome); err != nil {
		t.Fatalf("structured content is not a JSON object: %v (%s)", err, wire)
	}
	return &outcome
}

// decodeStructured decodes one successful result's structured content
// into an output struct: the same bytes a client reads.
func decodeStructured(t *testing.T, result *mcp.CallToolResult, out any) {
	t.Helper()
	if err := json.Unmarshal(result.StructuredContent.(json.RawMessage), out); err != nil {
		t.Fatalf("decode structured content: %v", err)
	}
}

// assertWantKeys checks the want-key subset: a key mapping to a number
// asserts equality, a string asserts equality, and the key "present"
// asserts existence only.
func assertWantKeys(t *testing.T, want map[string]any, shape map[string]any) {
	t.Helper()
	for key, wantValue := range want {
		got, present := shape[key]
		if wantValue == "present" {
			if !present {
				t.Fatalf("key %q missing: %v", key, shape)
			}
			continue
		}
		if !present {
			t.Fatalf("key %q missing: %v", key, shape)
		}
		if numbers, ok := wantValue.(float64); ok {
			gotNumber, isNumber := got.(float64)
			if !isNumber || gotNumber != numbers {
				t.Fatalf("key %q = %v, want %v", key, got, wantValue)
			}
			continue
		}
		if got != wantValue {
			t.Fatalf("key %q = %v, want %v", key, got, wantValue)
		}
	}
}

// connectSession starts the registered server over an in-memory MCP
// transport and returns a connected client session cleaned up by t.
func connectSession(t *testing.T, h *harness) *mcp.ClientSession {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "plata-test", Version: "0"}, nil)
	h.server.Register(srv)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverDone := make(chan error, 1)
	go func() { serverDone <- srv.Run(context.Background(), serverTransport) }()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0"}, nil)
	session, err := client.Connect(context.Background(), clientTransport, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() {
		_ = session.Close()
		select {
		case err := <-serverDone:
			_ = err
		case <-time.After(time.Second):
		}
	})
	return session
}
