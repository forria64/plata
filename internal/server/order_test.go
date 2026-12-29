package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestProgramRowOrderPinsHandleFirstExtraLast pins the wire key order
// of a program row: handle first, extra last. The hand-built results
// bypass the SDK's output-schema path, which would otherwise alphabetize
// every key, so the order is whatever the structs declare; this test
// fails if a struct reorder or an SDK behavior change silently changes
// the bytes clients read.
func TestProgramRowOrderPinsHandleFirstExtraLast(t *testing.T) {
	h := newHarness(t)
	res, err := h.server.listPrograms(context.Background(), "h1",
		listProgramsInput{Limit: 1, Sort: "handle"})
	if err != nil {
		t.Fatalf("listPrograms: %v", err)
	}
	if res.IsError {
		t.Fatalf("listPrograms refused: %s", res.Content)
	}
	row := extractFirstProgramRow(t, res)

	wantOrder := []string{
		"handle", "name", "platform", "submission_state",
		"offers_bounties", "currency", "started_accepting_at", "extra",
	}
	assertWireKeyOrder(t, row, wantOrder)
}

// TestToolOutputOrderPinsCuratedShapes pins the top-level key order of
// every tool's successful output: the orders are curated wire contract,
// not alphabetical accident.
func TestToolOutputOrderPinsCuratedShapes(t *testing.T) {
	h := newHarness(t)

	res, err := h.server.listPlatforms(context.Background(), testRequest(nil))
	if err != nil {
		t.Fatalf("listPlatforms: %v", err)
	}
	structured := structuredBytes(t, res)
	assertWireKeyOrder(t, structured, []string{"checked_at", "platforms"})
	var shape struct {
		Platforms []json.RawMessage `json:"platforms"`
	}
	if err := json.Unmarshal(structured, &shape); err != nil || len(shape.Platforms) != 1 {
		t.Fatalf("decode platforms: %v (%s)", err, structured)
	}
	assertWireKeyOrder(t, shape.Platforms[0], []string{
		"name", "display_name", "enabled", "reachable", "authenticated", "detail",
	})

	res, err = h.server.listPrograms(context.Background(), "h1",
		listProgramsInput{})
	if err != nil {
		t.Fatalf("listPrograms: %v", err)
	}
	assertWireKeyOrder(t, structuredBytes(t, res),
		[]string{"platform", "fetched_at", "cached", "count", "programs"})

	res, err = h.server.fetchROE(context.Background(), "h1",
		fetchROEInput{Platform: "h1", Handle: "alpha"})
	if err != nil {
		t.Fatalf("fetchROE: %v", err)
	}
	assertWireKeyOrder(t, structuredBytes(t, res),
		[]string{"platform", "handle", "fetched_at", "cached", "meta",
			"policy", "scope"})

	refusal, _ := h.server.fetchROE(context.Background(), "nope",
		fetchROEInput{Platform: "nope", Handle: "alpha"})
	assertWireKeyOrder(t, structuredBytes(t, refusal),
		[]string{"status", "reason", "message", "platform", "handle"})
}

func structuredBytes(t *testing.T, res *mcp.CallToolResult) []byte {
	t.Helper()
	return []byte(res.StructuredContent.(json.RawMessage))
}

// extractFirstProgramRow digs the first program row's raw JSON out of a
// list_programs response so its key order is assertable.
func extractFirstProgramRow(t *testing.T, res *mcp.CallToolResult) []byte {
	t.Helper()
	var shape struct {
		Programs []json.RawMessage `json:"programs"`
	}
	if err := json.Unmarshal(structuredBytes(t, res), &shape); err != nil {
		t.Fatalf("decode programs: %v", err)
	}
	if len(shape.Programs) == 0 {
		t.Fatalf("no program rows: %s", structuredBytes(t, res))
	}
	return shape.Programs[0]
}

// assertWireKeyOrder checks that the raw JSON's keys match the wanted
// order exactly: no extra, missing, or reordered keys.
func assertWireKeyOrder(t *testing.T, raw []byte, want []string) {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	token, err := decoder.Token()
	if err != nil {
		t.Fatalf("decode wire JSON: %v", err)
	}
	if delim, ok := token.(json.Delim); !ok || delim != '{' {
		t.Fatalf("wire JSON is not an object: %s", raw)
	}
	var keys []string
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			t.Fatalf("decode key: %v", err)
		}
		key, ok := keyToken.(string)
		if !ok {
			t.Fatalf("wire key is not a string: %s", raw)
		}
		keys = append(keys, key)
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			t.Fatalf("decode value: %v", err)
		}
	}
	if len(keys) != len(want) {
		t.Fatalf("wire keys = %v, want %v; wire: %s", keys, want, raw)
	}
	for i := range want {
		if keys[i] != want[i] {
			t.Fatalf("wire key order = %v, want %v; wire: %s", keys, want, raw)
		}
	}
}
