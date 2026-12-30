package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/bluesky"
	"github.com/human-in-command/visum/internal/connectors/caldav"
	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/connectors/gmail"
	"github.com/human-in-command/visum/internal/connectors/gmessages"
	"github.com/human-in-command/visum/internal/connectors/imap"
	"github.com/human-in-command/visum/internal/connectors/jmap"
	"github.com/human-in-command/visum/internal/connectors/lark"
	"github.com/human-in-command/visum/internal/connectors/m365"
	"github.com/human-in-command/visum/internal/connectors/mattermost"
	"github.com/human-in-command/visum/internal/connectors/slack"
	"github.com/human-in-command/visum/internal/connectors/smsgateway"
	"github.com/human-in-command/visum/internal/connectors/whatsapp"
	"github.com/human-in-command/visum/internal/core"
)

func TestRoutedSendConnectorsMatchPythonSendByChannel(t *testing.T) {
	want := []string{bluesky.Name, gmessages.Name, lark.Name, mattermost.Name, slack.Name, smsgateway.Name, whatsapp.Name}
	if !slices.Equal(routedSendConnectors, want) {
		t.Fatalf("routedSendConnectors = %v, want %v", routedSendConnectors, want)
	}
	for _, unrouted := range []string{caldav.Name, demo.Name, m365.Name, gmail.Name, imap.Name, jmap.Name} {
		if slices.Contains(routedSendConnectors, unrouted) {
			t.Fatalf("%q must use active connector routing, not routedSendConnectors", unrouted)
		}
	}
}

func TestFilterUnsupportedChannelRefusals(t *testing.T) {
	in := []core.Refusal{
		{Code: core.CodeModeNever, Reason: "never"},
		{Code: core.CodeUnsupportedChannel, Reason: "empty target"},
		{Code: core.CodeForbiddenTerm, Reason: "budget"},
	}
	got := filterUnsupportedChannelRefusals(in)
	if len(got) != 2 || got[0].Code != core.CodeModeNever || got[1].Code != core.CodeForbiddenTerm {
		t.Fatalf("filterUnsupportedChannelRefusals = %+v", got)
	}
	if got := filterUnsupportedChannelRefusals(nil); len(got) != 0 {
		t.Fatalf("expected empty slice for nil input, got %+v", got)
	}
}

func TestAgendaBlockUsageErrorsAreNative(t *testing.T) {
	cases := []struct {
		name       string
		argv       []string
		wantReason string
	}{
		{
			name:       "missing verb",
			argv:       []string{"--json", "agenda", "block"},
			wantReason: "the following arguments are required: <verb>",
		},
		{
			name:       "invalid verb",
			argv:       []string{"--json", "agenda", "block", "unknown"},
			wantReason: "argument <verb>: invalid choice: 'unknown' (choose from link, propose-removal, remove)",
		},
		{
			name:       "missing option value",
			argv:       []string{"--json", "agenda", "block", "--db"},
			wantReason: "argument --db: expected one argument",
		},
		{
			name:       "invalid actor",
			argv:       []string{"--json", "agenda", "block", "--as", "nobody"},
			wantReason: "invalid value 'nobody'",
		},
		{
			name:       "unknown flag",
			argv:       []string{"--json", "agenda", "block", "--bogus"},
			wantReason: "unrecognized arguments: --bogus",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stdout, stderr, code := call(t, tc.argv...)
			if code != exitUsage || stderr != "" {
				t.Fatalf("exit %d stderr %q stdout %s", code, stderr, stdout)
			}
			doc := decodeEnvelope(t, stdout)
			errCode, reason := errorReason(t, doc)
			if errCode != "usage" || !strings.Contains(reason, tc.wantReason) {
				t.Fatalf("code=%q reason=%q, want usage containing %q", errCode, reason, tc.wantReason)
			}
		})
	}
}
