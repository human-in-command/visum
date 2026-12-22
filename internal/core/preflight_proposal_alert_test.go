package core

import (
	"strings"
	"testing"
)

func TestProposalAlertNamesWhatSendEnforces(t *testing.T) {
	tr := mustTranslator(t, "en")
	for _, c := range []struct {
		channel string
		want    string
	}{
		{"conversation_chat", "proposal decide"},
		{ChannelMail, "--approval"},
	} {
		list := &alertList{}
		modeAlerts(list, PreflightContext{Mode: SendMode{Send: SendProposal}, ChannelType: c.channel}, tr)
		if len(list.alerts) != 1 || !strings.Contains(list.alerts[0].Text, c.want) {
			t.Fatalf("channel %q: alerts %+v, want text containing %q", c.channel, list.alerts, c.want)
		}
	}
}
