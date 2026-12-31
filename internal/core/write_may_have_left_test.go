package core

import (
	"errors"
	"testing"
)

func TestWriteMayHaveLeftKeepsWhatIsNotProvenToHaveStayed(t *testing.T) {
	for name, c := range map[string]struct {
		failure error
		left    bool
	}{
		"no failure":          {nil, false},
		"refused by a rule":   {NewRefusals(Refusal{Code: CodeApprovalUnverified}), false},
		"refused by provider": {&ConnectorError{Code: CodeExternal, Status: 400}, false},
		"provider error":      {&ConnectorError{Code: CodeExternal, Status: 503}, true},
		"uncertain write":     {&ConnectorError{Code: CodeWriteUncertain}, true},
		"unknown failure":     {errors.New("connection lost"), true},
	} {
		if got := WriteMayHaveLeft(c.failure); got != c.left {
			t.Errorf("%s: %v, want %v", name, got, c.left)
		}
	}
}
