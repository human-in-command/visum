package connectors_test

import (
	"context"
	"slices"
	"testing"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

// declaring answers capabilities only; marking adds the port.
type declaring struct {
	core.ConnectorRead
	caps core.ConnectorCapabilities
}

func (d declaring) Capabilities() core.ConnectorCapabilities { return d.caps }

type marking struct{ declaring }

func (marking) SetMark(context.Context, core.WriteAuthorization, core.MarkWrite) (core.MarkReceipt, error) {
	return core.MarkReceipt{}, nil
}

// The marks of Capabilities(), of the descriptor and of the port agree, or the registry refuses the connector.
func TestDeclarationGapsOnMarks(t *testing.T) {
	caps := func(name string, marks ...core.MarkKind) declaring {
		return declaring{caps: core.ConnectorCapabilities{Source: name, Label: name, CanRead: true, Marks: marks}}
	}
	cases := []struct {
		what      string
		name      string
		connector core.ConnectorRead
		gap       string
	}{
		{"agrees", "demo", marking{caps("demo", core.MarkFlag)}, ""},
		{"no mark at all", "whatsapp", caps("whatsapp"), ""},
		{"port without declaration", "whatsapp", marking{caps("whatsapp")}, "ConnectorMarks=capabilities.marks"},
		{"declaration without port", "demo", caps("demo", core.MarkFlag), "ConnectorMarks=capabilities.marks"},
		{"another kind than the descriptor", "demo", marking{caps("demo", core.MarkStar)}, "capabilities.marks=descriptor.marks"},
		{"descriptor marks, capabilities do not", "demo", caps("demo"), "capabilities.marks=descriptor.marks"},
	}
	for _, c := range cases {
		gaps := connectors.DeclarationGaps(c.name, c.connector)
		if c.gap == "" && len(gaps) != 0 || c.gap != "" && !slices.Contains(gaps, c.gap) {
			t.Errorf("%s: gaps %v", c.what, gaps)
		}
	}
}
