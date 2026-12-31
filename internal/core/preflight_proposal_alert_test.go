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

func TestProposalTextIsTheCalendarsOwn(t *testing.T) {
	tr := mustTranslator(t, "en")
	const show, reason = "their request is not an approval", "no commitment mandate"
	for _, c := range []struct {
		action, reason string
		show           bool
	}{
		{PreflightActionAgenda, "", true},
		{PreflightActionAgenda, reason, true},
		{PreflightActionReaction, "", false},
		{PreflightActionReaction, reason, false},
		{PreflightActionMessage, "", false},
		{PreflightActionMessage, reason, false},
	} {
		mode := SendMode{Send: SendProposal, OnOwnerAgreement: c.reason}
		list := &alertList{}
		modeAlerts(list, PreflightContext{Mode: mode, Action: c.action}, tr)
		if len(list.alerts) != 1 {
			t.Fatalf("%s: alerts %+v", c.action, list.alerts)
		}
		for _, text := range []string{list.alerts[0].Text, PreflightModeImplication(mode, c.action, tr)} {
			if strings.Contains(text, show) != c.show || !strings.Contains(text, c.reason) {
				t.Fatalf("%s, reason %q: %q", c.action, c.reason, text)
			}
		}
	}
}
