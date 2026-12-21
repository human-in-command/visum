// MCP JSON-RPC 2.0 stdio server entrypoint handling initialize, ping, tools/list and tools/call. It reads
// newline-delimited JSON messages from an injected io.Reader and writes responses to an io.Writer via the
// framing layer; no log or diagnostic output is sent to stdout. The tool registry plugs in without changing
// this dispatch loop, and server-push notifications share the framing's write mutex with the responses.

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/human-in-command/visum/internal/core"
)

const (
	jsonrpcVersion  = "2.0"
	protocolVersion = "2024-11-05"
	defaultName     = "visum"
	defaultVersion  = "1.0.0"
)

// ServerInfo is the identity the server reports in the initialize answer.
type ServerInfo struct {
	Name    string
	Version string
}

// ServerOptions carries the optional settings of a Server. A zero value is valid: the server then reports
// itself as the default Visum identity.
type ServerOptions struct {
	Info ServerInfo
}

// Server is the MCP JSON-RPC 2.0 stdio server. It handles the lifecycle methods initialize, ping,
// notifications/initialized (no response), and the tool methods tools/list and tools/call. The registry
// supplies the tools; SendNotification carries any future server-push wake-ups on the same locked writer as
// the responses, without coupling tool dispatch to notifications.
type Server struct {
	registry *Registry
	info     ServerInfo
	frame    *framing
	notifier Notifier
}

// NewServer creates an MCP server over the injected reader and writer. Responses and notifications go through
// one framing and one write mutex.
func NewServer(registry *Registry, reader io.Reader, writer io.Writer, options ServerOptions) *Server {
	info := options.Info
	if info.Name == "" {
		info.Name = defaultName
	}
	if info.Version == "" {
		info.Version = defaultVersion
	}
	s := &Server{
		registry: registry,
		info:     info,
	}
	s.frame = newFraming(reader, writer)
	s.notifier = newWriterNotifier(s.frame)
	return s
}

// Notifier returns the server-push notification seam. Every notification shares the framing's write mutex
// with the JSON-RPC responses, so the two never interleave on the wire.
func (s *Server) Notifier() Notifier { return s.notifier }

// SendNotification sends one server-push notification (method, params) to the client.
func (s *Server) SendNotification(method string, params any) error {
	return s.notifier.SendNotification(method, params)
}

// Serve reads newline-delimited JSON-RPC 2.0 messages until the reader is exhausted, dispatches each one, and
// writes responses to the writer. ctx is forwarded to every tool handler so a cancellation reaches the tools.
// A line longer than the framing limit is discarded, answered with -32600, and serving continues. It returns
// nil on a clean end of input.
func (s *Server) Serve(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("mcp serve: %w", err)
		}
		line, err := s.frame.readLine()
		if err != nil {
			switch {
			case errors.Is(err, io.EOF):
				return nil
			case errors.Is(err, errLineTooLarge):
				s.writeError(json.RawMessage("null"), NewInvalidRequestError(fmt.Sprintf("line exceeds %d bytes", lineLimit)))
			default:
				return fmt.Errorf("mcp read: %w", err)
			}
			continue
		}
		s.dispatch(ctx, line)
	}
}

// dispatch parses one JSON-RPC 2.0 line and answers it. A notification (no id) is never answered; a malformed
// line gets -32700; a request the JSON-RPC layer refuses gets -32600; an unknown method gets -32601; bad
// params get -32602.
func (s *Server) dispatch(ctx context.Context, line []byte) {
	var req RawRequest
	if err := json.Unmarshal(line, &req); err != nil {
		// Malformed line: always answer with -32700 under a null id.
		s.writeError(json.RawMessage("null"), NewParseError("invalid JSON"))
		return
	}
	if req.JSONRPC != jsonrpcVersion || req.Method == "" {
		if hasID(req.ID) {
			s.writeError(req.ID, NewInvalidRequestError("missing jsonrpc or method"))
		}
		return
	}
	if !hasID(req.ID) {
		// A notification carries no id: nothing is answered.
		return
	}
	switch req.Method {
	case "initialize":
		s.writeResult(req.ID, s.initializeResult())
	case "ping":
		s.writeResult(req.ID, map[string]any{})
	case "tools/list":
		s.writeResult(req.ID, toolsListResultOf(s.registry.List()))
	case "tools/call":
		s.toolCall(ctx, req)
	default:
		s.writeError(req.ID, NewMethodNotFoundError(req.Method))
	}
}

// initializeResult is the MCP initialize answer: the protocol version this server speaks, its tool capability,
// and its identity.
func (s *Server) initializeResult() map[string]any {
	return map[string]any{
		"protocolVersion": protocolVersion,
		"capabilities": map[string]any{
			"tools": map[string]any{},
		},
		"serverInfo": map[string]string{
			"name":    s.info.Name,
			"version": s.info.Version,
		},
	}
}

// defaultInputSchema is what tools/list reports when a tool carries no schema of its own: a JSON object with
// no declared properties, which every MCP client accepts.
var defaultInputSchema = json.RawMessage(`{"type":"object"}`)

// toolsListResult is the MCP tools/list answer: an object listing the tools under "tools", never a bare array.
type toolsListResult struct {
	Tools []toolDescriptor `json:"tools"`
}

// toolDescriptor is one entry of tools/list: the tool name, its description, and its input schema as a raw
// JSON object so it is embedded once, never double-encoded as an escaped string.
type toolDescriptor struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

// toolDescriptors maps registered tools to their tools/list descriptors, keeping the registry's sorted order
// and defaulting an empty schema to a bare object.
func toolDescriptors(tools []*Tool) []toolDescriptor {
	out := make([]toolDescriptor, 0, len(tools))
	for _, tool := range tools {
		schema := tool.InputSchema
		if len(schema) == 0 {
			schema = defaultInputSchema
		}
		out = append(out, toolDescriptor{
			Name:        tool.Name,
			Description: tool.Description,
			InputSchema: schema,
		})
	}
	return out
}

// toolsListResultOf builds the tools/list answer from the registry's sorted tools.
func toolsListResultOf(tools []*Tool) toolsListResult {
	return toolsListResult{Tools: toolDescriptors(tools)}
}

// callParams are the params of a tools/call request.
type callParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// toolCall looks up the tool by name, invokes its handler with ctx, and answers with a ToolResult. An unknown
// tool, a missing name, or unparsable params are answered with -32602; a handler failure is mapped through
// the Visum error block so every guardrail field survives, and MCP requires a non-empty content array beside
// the structured error.
func (s *Server) toolCall(ctx context.Context, req RawRequest) {
	var params callParams
	if err := json.Unmarshal(req.Params, &params); err != nil {
		s.writeError(req.ID, NewInvalidParamsError("tools/call params are not an object"))
		return
	}
	if params.Name == "" {
		s.writeError(req.ID, NewInvalidParamsError("tools/call requires a tool name"))
		return
	}
	tool := s.registry.Get(params.Name)
	if tool == nil {
		s.writeError(req.ID, NewInvalidParamsError("unknown tool "+params.Name))
		return
	}
	result, err := tool.Handler(ctx, params.Arguments)
	if err != nil {
		var rpcErr *JSONRPCError
		if errors.As(err, &rpcErr) {
			s.writeError(req.ID, rpcErr)
			return
		}
		toolErr, ok := ExtractToolError(err)
		if !ok {
			toolErr = fallbackToolError(err)
		}
		detail, merr := json.Marshal(toolErr)
		if merr != nil {
			detail = []byte(toolErr.Message)
		}
		s.writeResult(req.ID, ToolResult{
			Content: []Content{{Type: "text", Text: string(detail)}},
			IsError: true,
			Error:   &toolErr,
		})
		return
	}
	s.writeResult(req.ID, result)
}

// fallbackToolError maps a handler error that carries no Visum failure into a ToolError shaped as the
// usage family, keeping the error as the reason.
func fallbackToolError(err error) ToolError {
	block := core.NewErrorBlock("usage", err.Error(), nil, nil)
	return MapBlock(block, nil)
}

// writeResult writes one JSON-RPC 2.0 success response carrying v as the result.
func (s *Server) writeResult(id json.RawMessage, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		s.writeError(id, NewInternalError("result cannot be encoded"))
		return
	}
	resp := RawResponse{JSONRPC: jsonrpcVersion, ID: id, Result: json.RawMessage(data)}
	_ = s.frame.writeLine(resp)
}

// writeError writes one JSON-RPC 2.0 error response.
func (s *Server) writeError(id json.RawMessage, rpcErr *JSONRPCError) {
	resp := RawResponse{JSONRPC: jsonrpcVersion, ID: id, Error: rpcErr}
	_ = s.frame.writeLine(resp)
}
