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

type ServerInfo struct {
	Name    string
	Version string
}

// A zero value is valid: the server then reports itself as the default Visum identity.
type ServerOptions struct {
	Info         ServerInfo
	Instructions string
}

type Server struct {
	registry     *Registry
	info         ServerInfo
	instructions string
	frame        *framing
	notifier     Notifier
}

func NewServer(registry *Registry, reader io.Reader, writer io.Writer, options ServerOptions) *Server {
	info := options.Info
	if info.Name == "" {
		info.Name = defaultName
	}
	if info.Version == "" {
		info.Version = defaultVersion
	}
	s := &Server{
		registry:     registry,
		info:         info,
		instructions: options.Instructions,
	}
	s.frame = newFraming(reader, writer)
	s.notifier = newWriterNotifier(s.frame)
	return s
}

func (s *Server) Notifier() Notifier { return s.notifier }

func (s *Server) SendNotification(method string, params any) error {
	return s.notifier.SendNotification(method, params)
}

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

func (s *Server) dispatch(ctx context.Context, line []byte) {
	var req RawRequest
	if err := json.Unmarshal(line, &req); err != nil {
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

func (s *Server) initializeResult() map[string]any {
	result := map[string]any{
		"protocolVersion": protocolVersion,
		"capabilities": map[string]any{
			"tools": map[string]any{},
		},
		"serverInfo": map[string]string{
			"name":    s.info.Name,
			"version": s.info.Version,
		},
	}
	if s.instructions != "" {
		result["instructions"] = s.instructions
	}
	return result
}

// A tool without a schema gets this object: tools/list never emits null.
var defaultInputSchema = json.RawMessage(`{"type":"object"}`)

// tools/list answers an object under "tools", never a bare array.
type toolsListResult struct {
	Tools []toolDescriptor `json:"tools"`
}

// The schema is raw JSON: embedded once, never double-encoded as a string.
type toolDescriptor struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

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

func toolsListResultOf(tools []*Tool) toolsListResult {
	return toolsListResult{Tools: toolDescriptors(tools)}
}

type callParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// MCP requires a non-empty content array beside the structured error.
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

func fallbackToolError(err error) ToolError {
	block := core.NewErrorBlock("usage", err.Error(), nil, nil)
	return MapBlock(block, nil)
}

func (s *Server) writeResult(id json.RawMessage, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		s.writeError(id, NewInternalError("result cannot be encoded"))
		return
	}
	resp := RawResponse{JSONRPC: jsonrpcVersion, ID: id, Result: json.RawMessage(data)}
	_ = s.frame.writeLine(resp)
}

func (s *Server) writeError(id json.RawMessage, rpcErr *JSONRPCError) {
	resp := RawResponse{JSONRPC: jsonrpcVersion, ID: id, Error: rpcErr}
	_ = s.frame.writeLine(resp)
}
