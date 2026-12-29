package server

import "encoding/json"

// The input and output schemas below pin the wire contract for every
// tool. They are hand-written rather than inferred from Go types
// because the handlers build their CallToolResult by hand: an
// advertised output schema on the SDK's typed path routes the output
// through a map round-trip that alphabetizes every key, which is
// exactly what the hand-built structured content avoids. The schemas
// must stay in sync with the output structs; the ordering tripwire
// test in order_test.go catches drift in the field orders.

func mustRaw(text string) json.RawMessage {
	return json.RawMessage(text)
}

// inputSchemas are the per-tool input schemas, keyed by tool name.
// Properties mirror the input structs' json and jsonschema tags.
var inputSchemas = map[string]json.RawMessage{
	"list_platforms": mustRaw(`{"type":"object","additionalProperties":false}`),

	"list_programs": mustRaw(`{
		"type": "object",
		"additionalProperties": false,
		"properties": {
			"platform": {"type": "string", "description": "the platform name"},
			"query": {"type": "string", "description": "case-insensitive substring on handle/name"},
			"submission_state": {"type": "string", "description": "exact case-insensitive submission state"},
			"offers_bounties": {"type": "boolean", "description": "true keeps bounty programs, false keeps the rest"},
			"started_after": {"type": "string", "description": "ISO date or timestamp, e.g. 2026-01-31"},
			"started_before": {"type": "string", "description": "ISO date or timestamp; a date includes that whole day"},
			"sort": {"type": "string", "enum": ["age", "handle", "name"]},
			"limit": {"type": "integer", "minimum": 0}
		},
		"required": ["platform"]
	}`),

	"fetch_roe": mustRaw(`{
		"type": "object",
		"additionalProperties": false,
		"properties": {
			"platform": {"type": "string", "description": "the platform name"},
			"handle": {"type": "string", "description": "the program handle"}
		},
		"required": ["platform", "handle"]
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
				"display_name": {"type": "string"},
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
			"scope": {"type": ["array", "null"]}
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
}
