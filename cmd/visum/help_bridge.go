// A pure test runs the constants below through the bridge client itself, so the page cannot say what the code
// does not do.
package main

import (
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

const bridgeConfigExample = `[notification]
mode = bridge

[bridge]
cmd = /path/to/my-bridge
channel = 11
owner_channel = 10
owner_author = owner@example.com
timeout_s = 60

[approval]
verify = bridge`

type bridgeAction struct {
	name    string
	request string
	reply   string
}

var bridgeActions = []bridgeAction{
	{"wake", `{"action": "wake", "channel": "11", "text": "2 new messages need you"}`, `{"ok": true}`},
	{"post", `{"action": "post", "channel": "10", "text": "Report: 3 messages sent", "summary": "3 sent"}`,
		`{"ok": true, "message_id": 4821}`},
	{"ask", `{"action": "ask", "channel": "10", "text": "Send this reply?", "options": ["yes", "no"], "recommended": 1, "summary": "Send reply?", "to": "owner@example.com"}`,
		`{"ok": true, "message_id": 4822}`},
	{"read", `{"action": "read", "channel": "10", "message_id": 4821}`,
		`{"ok": true, "message": {"channel": "10", "author": "owner@example.com", "text": "approved", "created_at": "2026-12-22T09:30:00+01:00"}}`},
}

const bridgeFailureReply = `{"ok": false, "error": "why it failed"}`

var bridgeConfigKeys = []string{"mode", "cmd", "channel", "owner_channel", "owner_author", "timeout_s", "verify"}

func renderBridgeHelp(tr *core.Translator) string {
	var b strings.Builder
	b.WriteString(helpFill(tr, helpRaw(tr, "help.bridge.title")) + "\n\n")
	helpParagraph(&b, tr, "", helpRaw(tr, "help.bridge.intro"))
	b.WriteString("\n" + helpRaw(tr, "help.bridge.config_title") + "\n\n")
	helpCode(&b, "  ", strings.Split(bridgeConfigExample, "\n")...)
	b.WriteString("\n")
	for _, key := range bridgeConfigKeys {
		helpParagraph(&b, tr, "  ", "- "+helpRaw(tr, "help.bridge.key."+key))
	}
	b.WriteString("\n")
	helpParagraph(&b, tr, "", helpRaw(tr, "help.bridge.missing"))
	helpParagraph(&b, tr, "", helpRaw(tr, "help.bridge.typos"))
	b.WriteString("\n" + helpRaw(tr, "help.bridge.actions_title") + "\n\n")
	helpParagraph(&b, tr, "", helpRaw(tr, "help.bridge.actions_intro"))
	for _, action := range bridgeActions {
		b.WriteString("\n")
		helpParagraph(&b, tr, "", action.name+": "+helpRaw(tr, "help.bridge.action."+action.name))
		helpCode(&b, "  ", "stdin:  "+action.request, "stdout: "+action.reply)
	}
	b.WriteString("\n")
	helpParagraph(&b, tr, "", helpRaw(tr, "help.bridge.failures"))
	helpCode(&b, "  ", "stdout: "+bridgeFailureReply)
	b.WriteString("\n")
	helpParagraph(&b, tr, "", helpRaw(tr, "help.bridge.command_mode"))
	helpParagraph(&b, tr, "", helpRaw(tr, "help.bridge.trial"))
	helpParagraph(&b, tr, "", helpRaw(tr, "help.bridge.more"))
	return b.String()
}
