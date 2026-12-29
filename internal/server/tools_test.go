package server

import (
	"context"
	_ "embed"
	"encoding/json"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/forria64/plata/internal/platforms"
)

//go:embed ops.json
var opsJSON []byte

// TestOpTable drives the JSON op table through the handlers: the table
// is the tool contract, so a key dropped from an output shape or a
// refusal reason renamed fails here.
func TestOpTable(t *testing.T) {
	var ops []op
	if err := json.Unmarshal(opsJSON, &ops); err != nil {
		t.Fatalf("decoding ops.json: %v", err)
	}
	for _, operation := range ops {
		t.Run(operation.Name, func(t *testing.T) {
			h := newHarness(t)
			h.runOperation(t, operation)
		})
	}
}

// TestListPlatformsShape checks the probe row fields the op table's
// key-subset assertions cannot: the enabled platform is probed live
// against the fake, and the reachable/authenticated flags are set.
func TestListPlatformsShape(t *testing.T) {
	h := newHarness(t)
	res, err := h.server.listPlatforms(context.Background(), testRequest(nil))
	if err != nil {
		t.Fatalf("listPlatforms: %v", err)
	}
	if res.IsError {
		t.Fatalf("listPlatforms refused: %s", res.Content)
	}
	var out listPlatformsOutput
	decodeStructured(t, res, &out)
	if len(out.Platforms) != 1 {
		t.Fatalf("platforms = %d, want 1", len(out.Platforms))
	}
	status := out.Platforms[0]
	if status.Name != "h1" || !status.Enabled {
		t.Fatalf("status wrong: %+v", status)
	}
	if status.Reachable == nil || !*status.Reachable {
		t.Fatalf("live probe missing reachable: %+v", status)
	}
	if status.Authenticated == nil || !*status.Authenticated {
		t.Fatalf("live probe missing authenticated: %+v", status)
	}

	// A disabled platform lists unprobed with null fields.
	h.enabled["h1"] = false
	res, err = h.server.listPlatforms(context.Background(), testRequest(nil))
	if err != nil {
		t.Fatalf("listPlatforms disabled: %v", err)
	}
	out = listPlatformsOutput{}
	decodeStructured(t, res, &out)
	status = out.Platforms[0]
	if status.Enabled || status.Reachable != nil || status.Authenticated != nil {
		t.Fatalf("disabled platform must list unprobed: %+v", status)
	}
	if status.Detail != "disabled" {
		t.Fatalf("disabled detail wrong: %q", status.Detail)
	}
}

// TestListProgramsLimitAndCount pins the count semantics: count is the
// untruncated match total, programs is capped by limit.
func TestListProgramsLimitAndCount(t *testing.T) {
	h := newHarness(t)
	res, ferr := h.server.listPrograms(context.Background(), "h1",
		listProgramsInput{Limit: 2, Sort: "handle"})
	if ferr != nil {
		t.Fatalf("listPrograms: %v", ferr)
	}
	var out listProgramsOutput
	decodeStructured(t, res, &out)
	if out.Count != 3 {
		t.Fatalf("count %d, want the untruncated 3", out.Count)
	}
	if len(out.Programs) != 2 {
		t.Fatalf("programs %d, want the limited 2", len(out.Programs))
	}
}

// TestListProgramsBountyFilter pins the boolean filter.
func TestListProgramsBountyFilter(t *testing.T) {
	h := newHarness(t)
	yes := true
	res, ferr := h.server.listPrograms(context.Background(), "h1",
		listProgramsInput{OffersBounties: &yes})
	if ferr != nil {
		t.Fatal(ferr)
	}
	var out listProgramsOutput
	decodeStructured(t, res, &out)
	if out.Count != 2 {
		t.Fatalf("bounty=true count %d, want 2", out.Count)
	}
	no := false
	res, ferr = h.server.listPrograms(context.Background(), "h1",
		listProgramsInput{OffersBounties: &no})
	if ferr != nil {
		t.Fatal(ferr)
	}
	decodeStructured(t, res, &out)
	if out.Count != 1 || out.Programs[0].Handle != "gamma-off" {
		t.Fatalf("bounty=false filter wrong: %+v", out)
	}
}

// TestListProgramsStartedBounds pins the ISO bound behavior: undated
// programs are excluded when a bound is set, and bad input refuses.
func TestListProgramsStartedBounds(t *testing.T) {
	h := newHarness(t)
	res, ferr := h.server.listPrograms(context.Background(), "h1",
		listProgramsInput{StartedAfter: "2026-01-01"})
	if ferr != nil {
		t.Fatal(ferr)
	}
	var out listProgramsOutput
	decodeStructured(t, res, &out)
	if out.Count != 2 {
		t.Fatalf("undated programs must be excluded when bounds are set: %d", out.Count)
	}

	fetchesBefore := h.fake.fetchCount()
	res, _ = h.server.listPrograms(context.Background(), "h1",
		listProgramsInput{StartedAfter: "not-a-date"})
	outcome := decodeOutcome(t, res)
	if outcome.Status != StatusRefused || outcome.Reason != ReasonInvalidInput {
		t.Fatalf("bad date must refuse: %+v", outcome)
	}
	if h.fake.fetchCount() != fetchesBefore {
		t.Fatalf("invalid date must not trigger a fetch: fetches=%d before=%d",
			h.fake.fetchCount(), fetchesBefore)
	}
}

func TestInvalidDateRefusesBeforeCacheFetch(t *testing.T) {
	h := newHarness(t)
	res, _ := h.server.listPrograms(context.Background(), "h1",
		listProgramsInput{StartedAfter: "not-a-date"})
	outcome := decodeOutcome(t, res)
	if outcome.Status != StatusRefused || outcome.Reason != ReasonInvalidInput {
		t.Fatalf("bad date must refuse: %+v", outcome)
	}
	if h.fake.fetchCount() != 0 {
		t.Fatalf("invalid date must refuse before cache fetch: fetches=%d", h.fake.fetchCount())
	}
}

// TestListProgramsSortVocabulary pins the sort refusal.
func TestListProgramsSortVocabulary(t *testing.T) {
	h := newHarness(t)
	res, _ := h.server.listPrograms(context.Background(), "h1",
		listProgramsInput{Sort: "vibes"})
	outcome := decodeOutcome(t, res)
	if outcome.Status != StatusRefused || outcome.Reason != ReasonInvalidVocabulary {
		t.Fatalf("unknown sort must refuse: %+v", outcome)
	}
}

// TestCacheFailureLeavesOldRows pins the no-purge rule: a failed
// refresh surfaces the error and the cached batch stays intact.
func TestCacheFailureLeavesOldRows(t *testing.T) {
	h := newHarness(t)
	if _, ferr := h.server.listPrograms(context.Background(), "h1",
		listProgramsInput{}); ferr != nil {
		t.Fatal(ferr)
	}
	fetchesAfterFirst := h.fake.fetchCount()

	// Age the cache past the TTL so the next call must fetch, then
	// break the platform.
	h.cache.Now = func() time.Time {
		return time.Date(2026, 12, 11, 13, 0, 0, 0, time.UTC)
	}
	h.fake.programsErr = errFakeTransport

	res, _ := h.server.listPrograms(context.Background(), "h1",
		listProgramsInput{})
	outcome := decodeOutcome(t, res)
	if outcome.Status != StatusFailed || outcome.Reason != ReasonTransport {
		t.Fatalf("failed refresh must surface as failed/transport: %+v", outcome)
	}
	if h.fake.fetchCount() != fetchesAfterFirst+1 {
		t.Fatalf("the failed refresh must still have attempted the fetch: %d",
			h.fake.fetchCount())
	}

	// The failed refresh must leave the old batch intact and serveable.
	h.cache.Now = func() time.Time {
		return time.Date(2026, 12, 10, 12, 30, 0, 0, time.UTC)
	}
	oldRes, _ := h.server.listPrograms(context.Background(), "h1", listProgramsInput{})
	var oldOut listProgramsOutput
	decodeStructured(t, oldRes, &oldOut)
	if !oldOut.Cached || oldOut.Count != 3 {
		t.Fatalf("old cached rows must survive a failed refresh: %+v", oldOut)
	}
	h.cache.Now = func() time.Time {
		return time.Date(2026, 12, 11, 13, 0, 0, 0, time.UTC)
	}

	// The cache still serves after recovery: the failure changed
	// nothing, and the recovered call refetches into the old rows.
	h.fake.programsErr = nil
	res, ferr := h.server.listPrograms(context.Background(), "h1",
		listProgramsInput{Limit: 1})
	if ferr != nil {
		t.Fatal(ferr)
	}
	var out listProgramsOutput
	decodeStructured(t, res, &out)
	if out.Cached {
		t.Fatal("recovered refresh must be a fresh fetch, not the cache")
	}
	if out.Count != 3 {
		t.Fatalf("recovered rows wrong: %d", out.Count)
	}
}

// TestPlatformFailureReason pins the reason mapping: a plain platform
// error reads failed/transport; a typed AuthError reads
// failed/auth_failed.
func TestPlatformFailureReason(t *testing.T) {
	h := newHarness(t)
	h.cache.Now = func() time.Time {
		return time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	}
	h.fake.programsErr = errFakeTransport
	res, _ := h.server.listPrograms(context.Background(), "h1",
		listProgramsInput{})
	outcome := decodeOutcome(t, res)
	if outcome.Status != StatusFailed || outcome.Reason != ReasonTransport {
		t.Fatalf("plain platform error must read transport: %+v", outcome)
	}

	h.fake.programsErr = &platforms.AuthError{StatusCode: 401,
		Detail: "rejected"}
	res, _ = h.server.listPrograms(context.Background(), "h1",
		listProgramsInput{})
	outcome = decodeOutcome(t, res)
	if outcome.Status != StatusFailed || outcome.Reason != ReasonAuthFailed {
		t.Fatalf("auth error must read auth_failed: %+v", outcome)
	}
}

// TestFetchROERefusedForInvalidHandle pins the handle boundary.
func TestFetchROERefusedForInvalidHandle(t *testing.T) {
	h := newHarness(t)
	res, _ := h.server.fetchROE(context.Background(), "h1",
		fetchROEInput{Handle: "bad/handle"})
	outcome := decodeOutcome(t, res)
	if outcome.Status != StatusRefused || outcome.Reason != ReasonInvalidInput {
		t.Fatalf("invalid handle must refuse: %+v", outcome)
	}
}

// TestOutputSchemaAllowsRawJSON pins the inferred output schema for the
// platform tools: fields carrying platform-specific raw JSON (extra,
// scope) must validate any JSON value, not the byte-array
// schema the SDK infers for json.RawMessage. The live h1 payloads are
// objects and arrays, which the byte-array schema rejects at call time.
func TestOutputSchemaAllowsRawJSON(t *testing.T) {
	h := newHarness(t)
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
	defer func() {
		_ = session.Close()
		select {
		case err := <-serverDone:
			_ = err
		case <-time.After(time.Second):
		}
	}()

	for _, call := range []struct {
		name      string
		arguments map[string]any
	}{
		{"list_programs", map[string]any{"platform": "h1"}},
		{"fetch_roe", map[string]any{"platform": "h1", "handle": "alpha"}},
	} {
		res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      call.name,
			Arguments: call.arguments,
		})
		if err != nil {
			t.Fatalf("%s: %v", call.name, err)
		}
		if res.IsError {
			t.Fatalf("%s: unexpected error result", call.name)
		}
	}
}

// TestRefusalShapeOnWire drives one refusal through a real MCP client
// session over the in-memory transport and asserts the client sees the
// structured outcome as a JSON object with populated fields, not the
// base64 string a plain []byte marshals into.
func TestRefusalShapeOnWire(t *testing.T) {
	h := newHarness(t)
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
	defer func() {
		_ = session.Close()
		select {
		case err := <-serverDone:
			_ = err
		case <-time.After(time.Second):
		}
	}()

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "fetch_roe",
		Arguments: map[string]any{
			"platform": "bugcrowd",
			"handle":   "alpha",
		},
	})
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if !res.IsError {
		t.Fatalf("want error result: %+v", res)
	}
	wire, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatalf("structured content marshal: %v", err)
	}
	var outcome ToolOutcome
	if err := json.Unmarshal(wire, &outcome); err != nil {
		t.Fatalf("structured content is not a JSON object: %v (%s)", err, wire)
	}
	if outcome.Status != StatusRefused || outcome.Reason != ReasonUnknownPlatform {
		t.Fatalf("outcome = %+v, want refused/unknown_platform", outcome)
	}
}

// TestJSONOutputOnWire pins the JSON-only contract through the SDK: the
// text content of a successful call is the JSON encoding of the output,
// not prose.
func TestJSONOutputOnWire(t *testing.T) {
	h := newHarness(t)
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
	defer func() {
		_ = session.Close()
		select {
		case err := <-serverDone:
			_ = err
		case <-time.After(time.Second):
		}
	}()

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "list_platforms",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if res.IsError {
		t.Fatalf("unexpected error result: %+v", res)
	}
	if len(res.Content) != 1 {
		t.Fatalf("content = %d, want the single JSON text block", len(res.Content))
	}
	text, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content type %T, want text", res.Content[0])
	}
	var shape map[string]any
	if err := json.Unmarshal([]byte(text.Text), &shape); err != nil {
		t.Fatalf("text content is not JSON: %v (%s)", err, text.Text)
	}
	if _, ok := shape["platforms"]; !ok {
		t.Fatalf("JSON payload missing platforms: %s", text.Text)
	}
}

func TestListProgramsRejectsNegativeLimit(t *testing.T) {
	h := newHarness(t)
	res, _ := h.server.listPrograms(context.Background(), "h1",
		listProgramsInput{Limit: -1})
	outcome := decodeOutcome(t, res)
	if outcome.Status != StatusRefused || outcome.Reason != ReasonInvalidInput {
		t.Fatalf("outcome = %+v, want refused/invalid_input", outcome)
	}
}

func TestDisabledPlatformRefusedAcrossReads(t *testing.T) {
	h := newHarness(t)
	h.enabled["h1"] = false

	res, _ := h.server.listPrograms(context.Background(), "h1", listProgramsInput{})
	outcome := decodeOutcome(t, res)
	if outcome.Status != StatusRefused || outcome.Reason != ReasonInvalidInput {
		t.Fatalf("list_programs outcome = %+v, want refused/invalid_input", outcome)
	}
	res, _ = h.server.fetchROE(context.Background(), "h1", fetchROEInput{Handle: "alpha"})
	outcome = decodeOutcome(t, res)
	if outcome.Status != StatusRefused || outcome.Reason != ReasonInvalidInput {
		t.Fatalf("fetch_roe outcome = %+v, want refused/invalid_input", outcome)
	}
	if h.fake.fetchCount() != 0 || h.fake.roeFetchCount("alpha") != 0 {
		t.Fatalf("disabled platform must not fetch: programs=%d roe=%d",
			h.fake.fetchCount(), h.fake.roeFetchCount("alpha"))
	}
}

func TestStorageFailureReportedAsStorage(t *testing.T) {
	h := newHarness(t)
	if err := h.shared.Close(); err != nil {
		t.Fatalf("close shared db: %v", err)
	}
	res, _ := h.server.listPrograms(context.Background(), "h1", listProgramsInput{})
	outcome := decodeOutcome(t, res)
	if outcome.Status != StatusFailed || outcome.Reason != ReasonStorage {
		t.Fatalf("outcome = %+v, want failed/storage", outcome)
	}
}

func TestListProgramsToolRejectsMalformedOrUnknownArguments(t *testing.T) {
	h := newHarness(t)
	for _, raw := range []string{`{`, `{"platform":"h1","limt":5}`} {
		res, _ := h.server.listProgramsTool(context.Background(),
			testRequest(json.RawMessage(raw)))
		outcome := decodeOutcome(t, res)
		if outcome.Status != StatusRefused || outcome.Reason != ReasonInvalidInput {
			t.Fatalf("arguments %s outcome = %+v, want refused/invalid_input", raw, outcome)
		}
	}
}

func TestToolHandlersRejectMissingRequiredFields(t *testing.T) {
	h := newHarness(t)
	res, _ := h.server.listProgramsTool(context.Background(),
		testRequest(json.RawMessage(`{}`)))
	outcome := decodeOutcome(t, res)
	if outcome.Status != StatusRefused || outcome.Reason != ReasonInvalidInput {
		t.Fatalf("missing platform outcome = %+v", outcome)
	}
	res, _ = h.server.fetchROETool(context.Background(),
		testRequest(json.RawMessage(`{"platform":"h1"}`)))
	outcome = decodeOutcome(t, res)
	if outcome.Status != StatusRefused || outcome.Reason != ReasonInvalidInput {
		t.Fatalf("missing handle outcome = %+v", outcome)
	}
}

func TestListProgramsZeroLimitUsesDefault(t *testing.T) {
	h := newHarness(t)
	res, _ := h.server.listPrograms(context.Background(), "h1",
		listProgramsInput{Limit: 0})
	if res.IsError {
		t.Fatalf("limit 0 must use the default: %s", res.Content)
	}
	var out listProgramsOutput
	decodeStructured(t, res, &out)
	if out.Count != 3 {
		t.Fatalf("count = %d, want 3", out.Count)
	}
}

func TestPlatformHealthErrorIsolatedPerPlatform(t *testing.T) {
	h := newHarness(t)
	h.fake.healthErr = errFakeTransport
	res, err := h.server.listPlatforms(context.Background(), testRequest(nil))
	if err != nil {
		t.Fatalf("listPlatforms: %v", err)
	}
	if res.IsError {
		t.Fatalf("health error must not hide the platform row: %s", res.Content)
	}
	var out listPlatformsOutput
	decodeStructured(t, res, &out)
	if len(out.Platforms) != 1 {
		t.Fatalf("platforms = %d, want 1", len(out.Platforms))
	}
	status := out.Platforms[0]
	if status.Reachable == nil || *status.Reachable {
		t.Fatalf("health error must record unreachable: %+v", status)
	}
	if status.Detail == "" {
		t.Fatalf("health error detail missing: %+v", status)
	}
}
