// Error mapping for the MCP tool layer: Visum core.ErrorBlock and []core.Refusal are mapped verbatim into
// MCP tool error details (isError: true), preserving code, exit, family, message, reason, fix, subcode,
// retry_after and refusals without losing any guardrail information.

package mcp

import (
	"errors"

	"github.com/human-in-command/visum/internal/core"
)

// ToolError is the structured error details of an MCP tool result when IsError is true. It mirrors the
// ErrorBlock of the Visum envelope plus the refusals.
type ToolError struct {
	Code       string         `json:"code"`
	Exit       int            `json:"exit"`
	Family     string         `json:"family"`
	Message    string         `json:"message"`
	Reason     string         `json:"reason"`
	Fix        *string        `json:"fix,omitempty"`
	Subcode    string         `json:"subcode,omitempty"`
	RetryAfter *float64       `json:"retry_after,omitempty"`
	Refusals   []core.Refusal `json:"refusals,omitempty"`
}

// MapBlock maps a Visum core.ErrorBlock and its refusals into a ToolError, preserving every field of the block
// and of each refusal.
func MapBlock(block core.ErrorBlock, refusals []core.Refusal) ToolError {
	t := ToolError{
		Code:       block.Code,
		Exit:       block.Exit,
		Family:     block.Family,
		Message:    block.Message,
		Reason:     block.Reason,
		Fix:        block.Fix,
		Subcode:    block.Subcode,
		RetryAfter: block.RetryAfter,
	}
	if len(refusals) > 0 {
		t.Refusals = refusals
	}
	return t
}

// ExtractToolError inspects an error returned by a tool handler and, when it carries a Visum failure, maps
// its block and refusals into a ToolError.
func ExtractToolError(err error) (ToolError, bool) {
	var failure core.Failure
	if !errors.As(err, &failure) {
		return ToolError{}, false
	}
	var refusals []core.Refusal
	var refusalErr *core.RefusalsError
	if errors.As(err, &refusalErr) {
		refusals = refusalErr.Refusals
	}
	block := failure.Block()
	return MapBlock(block, refusals), true
}
