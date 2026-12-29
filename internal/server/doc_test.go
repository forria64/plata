package server

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestDocResourceCarriesDoctrine reads the doc resource through the
// same handler the SDK binds and pins the doctrine content: the right
// MIME type, every tool named, the scope boundary stated. The
// assertions discriminate: an empty doc.md fails the content checks,
// and a refusal value dropped from the vocabulary fails the reason
// check.
func TestDocResourceCarriesDoctrine(t *testing.T) {
	h := newHarness(t)
	out, err := h.server.readDoc(context.Background(), &mcp.ReadResourceRequest{})
	if err != nil {
		t.Fatalf("readDoc: %v", err)
	}
	if len(out.Contents) != 1 {
		t.Fatalf("contents %d, want 1", len(out.Contents))
	}
	content := out.Contents[0]
	if content.URI != docResourceURI {
		t.Fatalf("uri %q, want %q", content.URI, docResourceURI)
	}
	if content.MIMEType != "text/markdown" {
		t.Fatalf("mime type %q, want text/markdown", content.MIMEType)
	}
	text := content.Text
	if text == "" {
		t.Fatal("embedded doc is empty")
	}
	for _, tool := range []string{
		"list_platforms", "list_programs", "fetch_roe",
	} {
		if !strings.Contains(text, tool) {
			t.Fatalf("doc missing tool %q", tool)
		}
	}
	for _, heading := range []string{
		"## The three tools", "## The cache model", "## Refusals and failures", "## Boundaries",
	} {
		if !strings.Contains(text, heading) {
			t.Fatalf("doc missing section %q", heading)
		}
	}
	for _, want := range []string{
		"read-only public program data", "cache.ttl_hours", "cached",
		"unknown_program", "There is no sync tool and no force flag",
		"leaves the cached data untouched",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("doc missing %q", want)
		}
	}
	// The refusal vocabulary is contract content: a reason value
	// dropped breaks clients that branch on it.
	for _, reason := range []string{
		ReasonInvalidInput, ReasonUnknownPlatform, ReasonUnknownProgram,
		ReasonInvalidVocabulary, ReasonAuthFailed, ReasonTransport,
		ReasonStorage,
	} {
		if !strings.Contains(text, "`"+reason+"`") {
			t.Fatalf("doc missing reason %q", reason)
		}
	}
}

// TestRegisterAttachesDocResource pins the registration path through a
// real client session: the registered server serves the resource by URI.
func TestRegisterAttachesDocResource(t *testing.T) {
	h := newHarness(t)
	session := connectSession(t, h)
	result, err := session.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: docResourceURI,
	})
	if err != nil {
		t.Fatalf("ReadResource: %v", err)
	}
	if len(result.Contents) != 1 {
		t.Fatalf("contents = %d, want 1", len(result.Contents))
	}
	if result.Contents[0].URI != docResourceURI {
		t.Fatalf("uri = %q, want %q", result.Contents[0].URI, docResourceURI)
	}
	if !strings.Contains(result.Contents[0].Text, "list_platforms") {
		t.Fatal("registered doc resource does not carry the doctrine")
	}
}
