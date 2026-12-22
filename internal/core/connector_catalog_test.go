package core

import (
	"slices"
	"testing"
)

// Pure: no database, no server, no network. The canonical tools come from the descriptors of ConnectorCatalog, so a
// connector without a declared tool is refused here, by name, before any list derives from it.

var catalogChannelTypes = []string{ChannelMail, ChannelAgenda, ChannelTypeChat1a1}

func TestCatalogAnswersAToolForEveryConnector(t *testing.T) {
	for _, d := range ConnectorCatalog {
		for _, channelType := range catalogChannelTypes {
			got := ToolFor(d.Name, channelType)
			if got == "" || got == "autre" {
				t.Errorf("connector %q: ToolFor(%q, %q) = %q; core.ConnectorCatalog declares no tool for it", d.Name, d.Name, channelType, got)
			}
			if want := d.Tools.For(channelType); got != want {
				t.Errorf("connector %q: ToolFor(%q, %q) = %q, the descriptor declares %q", d.Name, d.Name, channelType, got, want)
			}
		}
		if !slices.Contains(ToolsByProvider[d.Name], ToolFor(d.Name, ChannelMail)) {
			t.Errorf("connector %q: its mailbox tool is missing from ToolsByProvider", d.Name)
		}
	}
}

func TestCatalogEntryWithoutToolIsRefused(t *testing.T) {
	var empty ConnectorDescriptor
	for _, channelType := range catalogChannelTypes {
		if got := empty.Tools.For(channelType); got != "" {
			t.Errorf("a descriptor that declares no tool answered %q for %q", got, channelType)
		}
	}
}

func TestToolsByProviderKeepsTheStoredNames(t *testing.T) {
	want := map[string][]string{
		"m365":  {"outlook", "teams", "outlook_cal"},
		"gmail": {"gmail", "gcal"},
	}
	for name, tools := range want {
		if !slices.Equal(ToolsByProvider[name], tools) {
			t.Errorf("ToolsByProvider[%q] = %v, want %v", name, ToolsByProvider[name], tools)
		}
	}
}
