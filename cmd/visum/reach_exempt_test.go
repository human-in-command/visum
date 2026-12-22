// Pure test of the reach of every command (#799): each leaf of the command table either honours the reach of a client
// key or is refused to one for a reason written here. A new command fails this test until one of the two is chosen.
package main

import "testing"

// reachExempt are the leaves refused to a key with a reach, by reason. A leaf leaves this list when it is marked
// `reach` or `reachWrite` in the command table.
var reachExempt = map[string][]string{
	"settles a decision or a delivery of the owner's, and is not cut to a reach": {
		"proposal decide", "message confirm", "delivery resolve", "delivery uncertain",
	},
	"agenda command whose reads are not cut to a reach": {
		"agenda block link", "agenda block propose-removal", "agenda blocks", "agenda conflicts", "agenda decision",
		"agenda decisions", "agenda pending",
	},
	"read or write of messages and conversations that is not cut to a reach": {
		"candidates", "channel attach-members", "channel list", "channel make-reactive", "channel reactive", "channel set",
		"context case", "context person", "exchanges", "link search", "message qualify", "message sender", "reading seen",
		"report deliveries", "route", "routing coverage", "wakeup close",
	},
	"local write of the memory that is not kept inside a reach yet": {
		"person alias", "person fact", "person identity-add", "person identity-confirm", "person identity-unlink",
		"person nature", "person topic", "person trust", "case link", "case open", "case state", "case unlink", "note add",
		"note remove", "register note",
	},
	"acts on a person across every space: the effect of the command has no reach": {
		"person add", "person distinct", "person merge", "person merge-preview", "person seal", "person unseal",
	},
	"a rule or a style applies in every space: only a key without a reach changes one": {
		"rule add", "rule attach", "rule confirm", "rule remove", "style import", "style refuse", "style seed",
		"style validate",
	},
	"moves the one checkpoint cursor of the installation": {"checkpoint close"},
	"memory shared by every space, whose lists are not cut to a reach": {
		"group add", "group list", "group member", "group show", "log add", "log list", "repo complete", "repo list",
		"repo qualify", "repo show", "topic list", "topic repo", "topic set",
	},
	"decides what the agent may do or how it learns, for the whole installation": {
		"approval list", "approval verify", "auto resume", "auto state", "auto suspend", "follow list", "follow priority",
		"follow remove", "follow set", "follow test", "learning ignore", "learning mark-done", "learning postpone",
		"learning reset", "learning signals", "mandate confirm", "mandate list", "mandate refuse", "mandate review",
		"mandate revoke", "mandate set", "mandate suggestions", "mandate topics", "mode matrix", "mode show", "phase set",
		"phase show", "wakeup incoming", "wakeup pace list", "wakeup pace set", "wakeup pace stop",
	},
	"collection and upkeep cover every account": {
		"collect", "collection backfill-accounts", "collection fill-gaps", "collection history", "collection seed",
		"collection state", "mail dedupe", "mail refetch-bodies", "message backfill-bursts", "message refetch-mail-fields",
		"message refetch-source-class", "message sender-backfill", "watch",
	},
	"administers the installation": {
		"backup", "client-key create", "client-key list", "client-key revoke", "client-key scope", "connection", "health",
		"setting list", "setting reset", "setting set", "wakeup test",
	},
	"opens no data of the owner itself: the calls it carries pass the gate": {"demo", "help", "mcp", "serve"},
}

func TestEveryLeafHonoursAReachOrIsExemptWithAReason(t *testing.T) {
	reasons := map[string]string{}
	for reason, leaves := range reachExempt {
		for _, leaf := range leaves {
			if other, twice := reasons[leaf]; twice {
				t.Errorf("%s: exempt twice, %q and %q", leaf, other, reason)
			}
			reasons[leaf] = reason
		}
	}
	for _, d := range commandTable() {
		reason, exempt := reasons[d.path]
		delete(reasons, d.path)
		honours := d.reach || d.reachWrite
		switch {
		case honours && exempt:
			t.Errorf("%s: honours a reach, and is exempt as well (%s)", d.path, reason)
		case !honours && !exempt:
			t.Errorf("%s: mark it `reach` or `reachWrite` once its reads and writes are cut, or say here why it is refused", d.path)
		}
		if d.memory && !d.reach {
			t.Errorf("%s: cuts the owner's memory for a reach it does not honour", d.path)
		}
	}
	for leaf := range reasons {
		t.Errorf("%s: exempt, but no command has this path", leaf)
	}
}
