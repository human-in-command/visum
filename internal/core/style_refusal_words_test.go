package core

import (
	"strings"
	"testing"
)

func TestStyleRefusalsQuotePublishedWords(t *testing.T) {
	prop := validProposal()
	bad := "shouty"
	prop.Length = &bad
	_, refusals := ValidateStyleProposal(prop, mustTranslator(t, "fr"))
	all := strings.Join(refusals, "\n")
	if !strings.Contains(all, "length") || !strings.Contains(all, "short|medium|detailed|variable|unknown") {
		t.Errorf("refusals = %q", refusals)
	}
}
