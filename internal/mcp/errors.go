package mcp

import (
	"errors"

	"github.com/human-in-command/visum/internal/core"
)

type ToolError struct {
	Code       string         `json:"code"`
	Exit       int            `json:"exit"`
	Family     string         `json:"family"`
	Message    string         `json:"message"`
	Reason     string         `json:"reason"`
	Fix        *string        `json:"fix"`
	Subcode    string         `json:"subcode,omitempty"`
	RetryAfter *float64       `json:"retry_after,omitempty"`
	Refusals   []core.Refusal `json:"refusals,omitempty"`
}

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
