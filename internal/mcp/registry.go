package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
)

type Tool struct {
	Name        string                                                     `json:"name"`
	Description string                                                     `json:"description"`
	InputSchema json.RawMessage                                            `json:"inputSchema"`
	Handler     func(context.Context, json.RawMessage) (ToolResult, error) `json:"-"`
	// Hidden keeps the tool out of tools/list only: tools/call still runs it.
	Hidden bool `json:"-"`
}

type ToolResult struct {
	Content []Content  `json:"content"`
	IsError bool       `json:"isError"`
	Error   *ToolError `json:"error,omitempty"`
}

type Content struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type Registry struct {
	mu    sync.RWMutex
	tools map[string]*Tool
}

func NewRegistry() *Registry {
	return &Registry{tools: map[string]*Tool{}}
}

// A name is taken once: a second registration under it is refused.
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

func (r *Registry) Get(name string) *Tool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.tools[name]
}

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
