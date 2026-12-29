package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Outcome statuses: refused means the server understood the call and
// declined it (bad input, unknown handle, bad vocabulary); failed means
// the server tried and something broke underneath.
const (
	StatusRefused = "refused"
	StatusFailed  = "failed"
)

// Refusal and failure reasons are the closed vocabulary a client
// branches on. New reasons join this list; a client never parses the
// free-text message for behavior.
const (
	ReasonInvalidInput      = "invalid_input"
	ReasonUnknownPlatform   = "unknown_platform"
	ReasonUnknownProgram    = "unknown_program"
	ReasonInvalidVocabulary = "invalid_vocabulary"
	ReasonAuthFailed        = "auth_failed"
	ReasonTransport         = "transport"
	ReasonStorage           = "storage"
)

// ToolOutcome is the uniform shape every refused or failed tool call
// returns: status separates refusal from failure, reason names the
// kind, message carries the human detail. It travels as the result's
// structured content with IsError set, so structured clients branch on
// the fields and text clients still see the message.
type ToolOutcome struct {
	Status   string `json:"status"`
	Reason   string `json:"reason"`
	Message  string `json:"message"`
	Platform string `json:"platform,omitempty"`
	Handle   string `json:"handle,omitempty"`
}

// refusedResult builds the refusal result for a declined call.
func (s *Server) refusedResult(reason, platform, handle, message string) *mcp.CallToolResult {
	return s.outcomeResult(StatusRefused, reason, platform, handle, message)
}

// failedResult builds the failure result; the underlying error text is
// the message.
func (s *Server) failedResult(err error, platform, handle string) *mcp.CallToolResult {
	return s.outcomeResult(StatusFailed, ReasonTransport, platform, handle, err.Error())
}

// failedAuth marks a credentials failure distinctly: the secrets file
// needs attention before the next call can succeed.
func (s *Server) failedAuth(err error, platform, handle string) *mcp.CallToolResult {
	return s.outcomeResult(StatusFailed, ReasonAuthFailed, platform, handle, err.Error())
}

// failedStorage marks a persistence failure distinctly: the tool tried,
// and the local store is the layer that broke.
func (s *Server) failedStorage(err error, platform, handle string) *mcp.CallToolResult {
	return s.outcomeResult(StatusFailed, ReasonStorage, platform, handle, err.Error())
}

// outcomeResult packs the shape into the wire result and logs the
// event on the server logger: refusals and failures are the operational
// signals an incident or a misconfiguration hunt runs on. The value
// must be json.RawMessage: a plain []byte marshals as a base64 string
// over the wire, which no client can branch on.
func (s *Server) outcomeResult(
	status, reason, platform, handle, message string,
) *mcp.CallToolResult {
	outcome := ToolOutcome{
		Status:   status,
		Reason:   reason,
		Message:  message,
		Platform: platform,
		Handle:   handle,
	}
	if s.Logger != nil {
		s.Logger.Info("tool outcome", "status", status, "reason", reason,
			"platform", platform, "handle", handle)
	}
	data, err := json.Marshal(outcome)
	if err != nil {
		return &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{&mcp.TextContent{
				Text: fmt.Sprintf("%s/%s: %s", status, reason, message),
			}},
		}
	}
	return &mcp.CallToolResult{
		IsError:           true,
		Content:           []mcp.Content{&mcp.TextContent{Text: message}},
		StructuredContent: json.RawMessage(data),
	}
}

// decodeInput unmarshals the raw tool arguments into the handler's
// input struct. Untyped handlers own this step: the SDK skips argument
// decoding when the registered handler does not carry typed input, so
// a decode failure here is a refusal, not a transport error.
func (s *Server) decodeInput(req *mcp.CallToolRequest, input any) *mcp.CallToolResult {
	if req.Params.Arguments == nil {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(req.Params.Arguments))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(input); err != nil {
		return s.refusedResult(ReasonInvalidInput, "", "",
			fmt.Sprintf("invalid arguments: %v", err))
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return s.refusedResult(ReasonInvalidInput, "", "",
			"invalid arguments: expected one JSON object")
	}
	return nil
}

// requireFields refuses when any required field is empty. The input
// schemas advertise the required lists, but the untyped handler path
// skips SDK schema validation, so the handlers enforce them here: a
// missing required field is invalid_input, not a downstream
// unknown_platform or unknown_program refusal naming an empty string.
func (s *Server) requireFields(
	platform string, values map[string]string,
) *mcp.CallToolResult {
	var missing []string
	for name, value := range values {
		if value == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	sort.Strings(missing)
	return s.refusedResult(ReasonInvalidInput, platform, "",
		fmt.Sprintf("missing required fields: %s", strings.Join(missing, ", ")))
}

// okResult packs a successful output into the wire result. Structured
// content is set here by hand, as json.RawMessage, for the same reason
// as the outcome shape: a typed Out routed through the SDK's
// output-schema path is round-tripped through a map, which alphabetizes
// every key and destroys the curated field order. Hand-built results
// pass through serialization untouched, and the JSON text block doubles
// as the unstructured fallback the spec suggests for structured
// content.
func okResult(out any) (*mcp.CallToolResult, error) {
	data, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("marshaling tool output: %w", err)
	}
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: string(data)}},
		StructuredContent: json.RawMessage(data),
	}, nil
}
