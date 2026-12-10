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
	res, err := h.server.listPrograms(context.Background(), h.fake,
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

	res, err := h.server.listPrograms(context.Background(), h.fake,
		listProgramsInput{})
	if err != nil {
		t.Fatalf("listPrograms: %v", err)
	}
	assertWireKeyOrder(t, structuredBytes(t, res),
		[]string{"platform", "fetched_at", "cached", "count", "programs"})

	res, err = h.server.appendLog(context.Background(),
		testRequest(typedJSON(appendLogInput{
			Platform: "h1", Program: "alpha", Phase: "recon",
			Target: "t", Action: "a", Observed: "o", Scope: "in-scope",
		})))
	if err != nil {
		t.Fatalf("appendLog: %v", err)
	}
	assertWireKeyOrder(t, structuredBytes(t, res),
		[]string{"platform", "program", "id", "ts"})

	res, err = h.server.readLogs(context.Background(),
		testRequest(typedJSON(readLogsInput{Platform: "h1", Program: "alpha"})))
	if err != nil {
		t.Fatalf("readLogs: %v", err)
	}
	assertWireKeyOrder(t, structuredBytes(t, res),
		[]string{"platform", "program", "count", "entries", "next_cursor"})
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

// assertWireKeyOrder checks the raw JSON's keys appear in the wanted
// order: the wanted keys must each be present, in sequence, with no
// wanted key skipped. Keys outside the wanted list are ignored, so the
// assertion survives additive shape changes.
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
	position := 0
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			t.Fatalf("decode key: %v", err)
		}
		key := keyToken.(string)
		// Skip the value so the next token is a key.
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			t.Fatalf("decode value: %v", err)
		}
		if position < len(want) && key == want[position] {
			position++
		}
	}
	if position != len(want) {
		t.Fatalf("wire key order wrong: got %d of %d wanted keys in order; "+
			"wire: %s", position, len(want), raw)
	}
}
