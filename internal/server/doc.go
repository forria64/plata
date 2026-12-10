package server

import (
	"context"
	_ "embed"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// docResourceURI is the one resource this server exposes. The scheme
// is custom; the MCP spec requires an absolute URI and permits custom
// schemes, and the SDK validates the URI at registration.
const docResourceURI = "doc://plata/usage"

//go:embed doc.md
var usageDoc string

// readDoc serves the embedded usage doctrine. It is pure: no fetches,
// no store access, no locks.
func (s *Server) readDoc(_ context.Context, _ *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	return &mcp.ReadResourceResult{
		Contents: []*mcp.ResourceContents{{
			URI:      docResourceURI,
			MIMEType: "text/markdown",
			Text:     usageDoc,
		}},
	}, nil
}

// registerDoc attaches the usage resource to the MCP server.
func (s *Server) registerDoc(mcpServer *mcp.Server) {
	mcpServer.AddResource(&mcp.Resource{
		URI:  docResourceURI,
		Name: "plata usage",
		Description: Preamble + " The server's usage doctrine: the six " +
			"tools, the 24h cache model, the log schema, and the " +
			"refusal vocabulary.",
		MIMEType: "text/markdown",
	}, s.readDoc)
}
