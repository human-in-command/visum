// Registry of Visum tools exposed over MCP: a registry holds the name-to-tool mapping and lists tools in
// deterministic sorted order for tools/list. It has no global state: every server owns its registry.

package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
)

// Tool is one MCP tool Visum exposes: a name, a description, an input schema, and a handler invoked on
// tools/call. Handler receives the context and the raw arguments object from params.arguments and returns a
// ToolResult (content for success, structured error details for failure).
type Tool struct {
	Name        string                                                     `json:"name"`
	Description string                                                     `json:"description"`
	InputSchema json.RawMessage                                            `json:"inputSchema"`
	Handler     func(context.Context, json.RawMessage) (ToolResult, error) `json:"-"`
	// Hidden keeps the tool out of tools/list; tools/call still runs its handler.
	Hidden bool `json:"-"`
}

// ToolResult is the MCP CallToolResult of one tool call: content for success, the structured error details
// of the Visum error block when isError is true.
type ToolResult struct {
	Content []Content  `json:"content"`
	IsError bool       `json:"isError"`
	Error   *ToolError `json:"error,omitempty"`
}

// Content is one part of a tool result's content: a text entry carries the human-readable output.
type Content struct {
	Type string `json:"type"` // "text"
	Text string `json:"text"`
}

// Registry holds the registered tools of one server, safe for concurrent use.
type Registry struct {
	mu    sync.RWMutex
	tools map[string]*Tool
}

// NewRegistry is an empty registry.
func NewRegistry() *Registry {
	return &Registry{tools: map[string]*Tool{}}
}

// Register adds a tool under tool.Name: the registry key and the name tools/list reports are one and the
// same, so they can never disagree. A name is taken once: a second registration under the same name is
// refused.
func (r *Registry) Register(tool *Tool) error {
	if tool == nil || tool.Name == "" || tool.Handler == nil {
		return fmt.Errorf("tool registration requires a non-empty name and a handler")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, taken := r.tools[tool.Name]; taken {
		return fmt.Errorf("tool %s is registered twice", tool.Name)
	}
	r.tools[tool.Name] = tool
	return nil
}

// Get returns the registered tool for name, or nil when none is registered under that name.
func (r *Registry) Get(name string) *Tool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.tools[name]
}

// List returns the registered tools that are not hidden, sorted by name, for deterministic tools/list output.
func (r *Registry) List() []*Tool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*Tool, 0, len(r.tools))
	for _, tool := range r.tools {
		if !tool.Hidden {
			out = append(out, tool)
		}
	}
	slices.SortFunc(out, func(a, b *Tool) int {
		return strings.Compare(a.Name, b.Name)
	})
	return out
}
