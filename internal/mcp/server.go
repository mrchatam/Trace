package mcp

import (
	"context"
	"fmt"
	"io"
	"os"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mrchatam/Trace/internal/buildmeta"
)

const serverName = "trace"

// Options configure the Trace MCP server.
type Options struct {
	// ProjectRoot is the default project directory (-C / --project). Empty = cwd.
	ProjectRoot string
}

// Server is a thin MCP adapter over Trace libraries (G19: no domain fork).
type Server struct {
	defaultRoot string
	mcp         *sdkmcp.Server
}

// NewServer builds an MCP server with Trace tools registered.
func NewServer(opts Options) *Server {
	s := &Server{defaultRoot: opts.ProjectRoot}
	s.mcp = sdkmcp.NewServer(&sdkmcp.Implementation{
		Name:    serverName,
		Version: buildmeta.String(),
	}, &sdkmcp.ServerOptions{
		Instructions: ServerInstructions(),
	})
	s.registerTools()
	return s
}

// MCP returns the underlying SDK server (tests / advanced wiring).
func (s *Server) MCP() *sdkmcp.Server { return s.mcp }

// RunStdio serves MCP over stdin/stdout until the client disconnects.
// Piped input that EOFs immediately still gets every queued
// request answered (see stdio_drain.go).
func (s *Server) RunStdio(ctx context.Context) error {
	return s.runStdio(ctx, os.Stdin, os.Stdout)
}

func (s *Server) runStdio(ctx context.Context, in io.Reader, out io.Writer) error {
	if s == nil || s.mcp == nil {
		return fmt.Errorf("mcp: nil server")
	}
	// IOTransport over explicit streams (StdioTransport is the same
	// wiring hard-coded to os.Stdin/os.Stdout), wrapped so EOF
	// drains in-flight requests instead of dropping them. Nop
	// closers keep the process's stdio open at session end.
	return s.mcp.Run(ctx, &drainTransport{inner: &sdkmcp.IOTransport{
		Reader: io.NopCloser(in),
		Writer: nopWriteCloser{out},
	}})
}

func boolPtr(v bool) *bool { return &v }

func (s *Server) registerTools() {
	openWorldFalse := boolPtr(false)
	destructiveFalse := boolPtr(false)

	sdkmcp.AddTool(s.mcp, &sdkmcp.Tool{
		Name:        "trace_rules",
		Description: descRules,
		InputSchema: schemaFor[RulesInput](map[string]propConstraint{"budget": rangeOf(1, 10000000), "budget_tokens": rangeOf(1, 2500000)}),
		Annotations: &sdkmcp.ToolAnnotations{Title: "Rules", ReadOnlyHint: true, OpenWorldHint: openWorldFalse},
	}, s.toolRules)

	sdkmcp.AddTool(s.mcp, &sdkmcp.Tool{
		Name:        "trace_decide",
		Description: descDecide,
		InputSchema: schemaFor[DecideInput](map[string]propConstraint{
			"action": enumOf(decideActions...), "authority": enumOf(authorities...), "confidence": rangeOf(0, 1),
		}),
		Annotations: &sdkmcp.ToolAnnotations{Title: "Decide", DestructiveHint: destructiveFalse, OpenWorldHint: openWorldFalse},
	}, s.toolDecide)

	sdkmcp.AddTool(s.mcp, &sdkmcp.Tool{
		Name:        "trace_propose",
		Description: descPropose,
		InputSchema: schemaFor[ProposeInput](map[string]propConstraint{
			"action": enumOf(proposeActions...), "authority": enumOf(authorities...), "confidence": rangeOf(0, 1),
		}),
		Annotations: &sdkmcp.ToolAnnotations{Title: "Propose", DestructiveHint: destructiveFalse, OpenWorldHint: openWorldFalse},
	}, s.toolPropose)

	sdkmcp.AddTool(s.mcp, &sdkmcp.Tool{
		Name:        "trace_gate",
		Description: descGate,
		InputSchema: schemaFor[GateInput](map[string]propConstraint{"for": enumOf(gateFors...)}),
		Annotations: &sdkmcp.ToolAnnotations{Title: "Gate", ReadOnlyHint: true, OpenWorldHint: openWorldFalse},
	}, s.toolGate)

	sdkmcp.AddTool(s.mcp, &sdkmcp.Tool{
		Name:        "trace_why",
		Description: descWhy,
		InputSchema: schemaFor[WhyInput](map[string]propConstraint{
			"action": enumOf(whyActions...), "limit": rangeOf(1, 64),
			"matcher": enumOf(matchers...), "kind": enumOf(searchKinds...),
		}),
		Annotations: &sdkmcp.ToolAnnotations{Title: "Why", ReadOnlyHint: true, OpenWorldHint: openWorldFalse},
	}, s.toolWhy)

	sdkmcp.AddTool(s.mcp, &sdkmcp.Tool{
		Name:        "trace_timeline",
		Description: descTimeline,
		InputSchema: schemaFor[TimelineInput](map[string]propConstraint{
			"action": enumOf(timelineActions...), "limit": rangeOf(1, 500),
		}),
		Annotations: &sdkmcp.ToolAnnotations{Title: "Timeline", ReadOnlyHint: true, OpenWorldHint: openWorldFalse},
	}, s.toolTimeline)
}

// RegisteredToolNames returns the locked six MCP tool names
// (registration order, Phase 4 slim surface).
func RegisteredToolNames() []string {
	return []string{
		"trace_rules", "trace_decide", "trace_propose",
		"trace_gate", "trace_why", "trace_timeline",
	}
}

func textResult(text string) *sdkmcp.CallToolResult {
	return &sdkmcp.CallToolResult{
		Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: text}},
	}
}
