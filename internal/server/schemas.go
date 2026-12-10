package server

import "encoding/json"

// The input and output schemas below pin the wire contract for every
// tool. They are hand-written rather than inferred from Go types
// because the handlers build their CallToolResult by hand: an
// advertised output schema on the SDK's typed path routes the output
// through a map round-trip that alphabetizes every key, which is
// exactly what the hand-built structured content avoids. The schemas
// must stay in sync with the output structs; the ordering tripwire
// test in tools_test.go catches drift in the field orders.

func mustRaw(text string) json.RawMessage {
	return json.RawMessage(text)
}

// inputSchemas are the per-tool input schemas, keyed by tool name.
// Properties mirror the input structs' json and jsonschema tags;
// clear_logs deliberately leaves confirm optional so an omitted field
// reaches the handler's confirm_required refusal instead of dying in
// schema validation.
var inputSchemas = map[string]json.RawMessage{
	"list_platforms": mustRaw(`{"type":"object"}`),

	"list_programs": mustRaw(`{
		"type": "object",
		"properties": {
			"platform": {"type": "string", "description": "the platform name"},
			"query": {"type": "string", "description": "case-insensitive substring on handle/name"},
			"submission_state": {"type": "string", "description": "exact case-insensitive submission state"},
			"offers_bounties": {"type": "boolean", "description": "true keeps bounty programs, false keeps the rest"},
			"started_after": {"type": "string", "description": "ISO date or timestamp, e.g. 2026-01-31"},
			"started_before": {"type": "string", "description": "ISO date or timestamp"},
			"sort": {"type": "string", "enum": ["age", "handle", "name"]},
			"limit": {"type": "integer", "minimum": 1}
		},
		"required": ["platform"]
	}`),

	"fetch_roe": mustRaw(`{
		"type": "object",
		"properties": {
			"platform": {"type": "string", "description": "the platform name"},
			"handle": {"type": "string", "description": "the program handle"}
		},
		"required": ["platform", "handle"]
	}`),

	"append_log": mustRaw(`{
		"type": "object",
		"properties": {
			"platform": {"type": "string", "description": "the platform name"},
			"program": {"type": "string", "description": "the program handle"},
			"phase": {"type": "string", "enum": ["due-diligence", "recon", "capture", "test", "verification", "submission"]},
			"target": {"type": "string", "description": "the exact asset touched"},
			"refs": {"type": "string", "description": "semicolon-separated references, default none"},
			"action": {"type": "string", "description": "what was done, one sentence"},
			"observed": {"type": "string", "description": "what happened, facts only"},
			"scope": {"type": "string", "enum": ["in-scope", "out-of-scope", "passive"]}
		},
		"required": ["platform", "program", "phase", "target", "action", "observed", "scope"]
	}`),

	"read_logs": mustRaw(`{
		"type": "object",
		"properties": {
			"platform": {"type": "string", "description": "the platform name"},
			"program": {"type": "string", "description": "the program handle"},
			"phase": {"type": "string", "description": "optional exact phase filter"},
			"scope": {"type": "string", "description": "optional exact scope filter"},
			"query": {"type": "string", "description": "optional substring filter"},
			"order": {"type": "string", "enum": ["recent", "chrono"]},
			"cursor": {"type": "integer", "description": "last seen entry id for pagination"},
			"limit": {"type": "integer", "minimum": 1}
		},
		"required": ["platform", "program"]
	}`),

	"clear_logs": mustRaw(`{
		"type": "object",
		"properties": {
			"platform": {"type": "string", "description": "the platform name"},
			"program": {"type": "string", "description": "optional program handle; omit to clear the whole platform's logs"},
			"confirm": {"type": "boolean", "description": "must be true; clear_logs is destructive"}
		},
		"required": ["platform"]
	}`),
}

// outputSchemas are the per-tool output schemas, keyed by tool name.
// Property order here is documentation for schema-reading clients; the
// actual key order on the wire comes from the Go structs, preserved by
// the hand-built results.
var outputSchemas = map[string]json.RawMessage{
	"list_platforms": mustRaw(`{
		"type": "object",
		"properties": {
			"checked_at": {"type": "string"},
			"platforms": {"type": "array", "items": {"type": "object", "properties": {
				"name": {"type": "string"},
				"enabled": {"type": "boolean"},
				"reachable": {"type": ["boolean", "null"]},
				"authenticated": {"type": ["boolean", "null"]},
				"detail": {"type": "string"}
			}}}
		},
		"required": ["checked_at", "platforms"]
	}`),

	"list_programs": mustRaw(`{
		"type": "object",
		"properties": {
			"platform": {"type": "string"},
			"fetched_at": {"type": "string"},
			"cached": {"type": "boolean"},
			"count": {"type": "integer"},
			"programs": {"type": "array", "items": {"$ref": "#/$defs/program"}}
		},
		"required": ["platform", "fetched_at", "cached", "count", "programs"],
		"$defs": {
			"program": {
				"type": "object",
				"properties": {
					"handle": {"type": "string"},
					"name": {"type": ["string", "null"]},
					"platform": {"type": "string"},
					"submission_state": {"type": ["string", "null"]},
					"offers_bounties": {"type": "boolean"},
					"currency": {"type": ["string", "null"]},
					"started_accepting_at": {"type": ["string", "null"]},
					"extra": {}
				},
				"required": ["handle", "platform", "offers_bounties"]
			}
		}
	}`),

	"fetch_roe": mustRaw(`{
		"type": "object",
		"properties": {
			"platform": {"type": "string"},
			"handle": {"type": "string"},
			"fetched_at": {"type": "string"},
			"cached": {"type": "boolean"},
			"meta": {"$ref": "#/$defs/program"},
			"policy": {"type": ["string", "null"]},
			"scope": {"type": ["array", "string", "null"]},
			"hacktivity": {"type": ["array", "string", "null"]}
		},
		"required": ["platform", "handle", "fetched_at", "cached", "meta"],
		"$defs": {
			"program": {
				"type": "object",
				"properties": {
					"handle": {"type": "string"},
					"name": {"type": ["string", "null"]},
					"platform": {"type": "string"},
					"submission_state": {"type": ["string", "null"]},
					"offers_bounties": {"type": "boolean"},
					"currency": {"type": ["string", "null"]},
					"started_accepting_at": {"type": ["string", "null"]},
					"extra": {}
				},
				"required": ["handle", "platform", "offers_bounties"]
			}
		}
	}`),

	"append_log": mustRaw(`{
		"type": "object",
		"properties": {
			"platform": {"type": "string"},
			"program": {"type": "string"},
			"id": {"type": "integer"},
			"ts": {"type": "string"}
		},
		"required": ["platform", "program", "id", "ts"]
	}`),

	"read_logs": mustRaw(`{
		"type": "object",
		"properties": {
			"platform": {"type": "string"},
			"program": {"type": "string"},
			"count": {"type": "integer"},
			"entries": {"type": "array", "items": {"type": "object", "properties": {
				"id": {"type": "integer"},
				"ts": {"type": "string"},
				"phase": {"type": "string"},
				"target": {"type": "string"},
				"refs": {"type": "string"},
				"action": {"type": "string"},
				"observed": {"type": "string"},
				"scope": {"type": "string"}
			}}},
			"next_cursor": {"type": ["integer", "null"]}
		},
		"required": ["platform", "program", "count", "entries", "next_cursor"]
	}`),

	"clear_logs": mustRaw(`{
		"type": "object",
		"properties": {
			"platform": {"type": "string"},
			"program": {"type": "string"},
			"cleared": {"type": "integer"}
		},
		"required": ["platform", "cleared"]
	}`),
}
