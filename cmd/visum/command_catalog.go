// The command table of the CLI (#835): one descriptor per command leaf. The top-level command words, the verbs of
// every group, the MCP tools and the leaves a key with a reach may run all derive from it.

package main

import (
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// commandEffect is the strongest thing a leaf can do.
type commandEffect int

const (
	// effectRead: the leaf reads. The documented exceptions of the pure-read guarantee (REFERENCE.md) stay here.
	effectRead commandEffect = iota + 1
	// effectLocal: the leaf writes the database or a file of this machine.
	effectLocal
	// effectExternal: the leaf can write outside: send, react, change a mailbox or a calendar, notify.
	effectExternal
	// effectGovernance: the leaf needs the owner's approval, or changes what the agent may do.
	effectGovernance
)

// mcpExposure says in which list of `visum mcp` the leaf is a tool. Every leaf is one of the full list
// (--all-tools) unless it says mcpNever; the short list, the default one, is chosen leaf by leaf. In both lists, a
// server whose calls need a client key shows only what the role of its key allows (listedAsTool).
type mcpExposure int

const (
	// mcpFull: a tool of the full list only.
	mcpFull mcpExposure = iota
	// mcpShort: a tool of both lists.
	mcpShort
	// mcpNever: not a tool: it serves a protocol or a socket, manages the keys, prints the manual, builds a demo,
	// reads standard input or never returns.
	mcpNever
)

// toolName is the MCP name of a leaf, from its public path: "agenda block propose-removal" is
// agenda_block_propose_removal.
func (d commandDescriptor) toolName() string {
	return strings.NewReplacer(" ", "_", "-", "_").Replace(d.path)
}

// mcpListing is what a tool list is asked for: all is the full list; gated says the calls of the server need a
// client key (protected mode), and role is the role of that key, "" when it has none that verifies.
type mcpListing struct {
	all, gated bool
	role       string
}

// listedAsTool says `visum mcp` lists the leaf in this listing. The list is a convenience: the gate of each call
// stays the guard.
func (d commandDescriptor) listedAsTool(listing mcpListing) bool {
	if d.mcp == mcpNever || (d.mcp == mcpFull && !listing.all) {
		return false
	}
	return !listing.gated || core.RoleAllows(listing.role, d.gateClass())
}

// commandDescriptor declares one command leaf. A leaf answered over an open database gives verb; a leaf that reads
// its own command line gives run, its internal name and, for the catalogue, its arguments.
type commandDescriptor struct {
	path   string // the public path, e.g. "proposal decide": the key of the help catalogue
	verb   func() verbDecl
	name   string // internal name, of a leaf with run only
	run    commandFunc
	args   func() commandDecl // of a leaf with run only; nil when it takes none
	effect commandEffect
	mcp    mcpExposure
	// class: what a client key needs to call the leaf (#795), the worst of what its options can do. Deny by default.
	class core.CommandClass
	// forms: the sub-commands and options of the leaf that need a higher class than it, by the word typed. They are
	// read after the command line, so the leaf checks them itself (requireFormRole).
	forms map[string]core.CommandClass
	// ownPath: a key with a reach (visum#433), or a reader (#911), runs the leaf on its own wake-ups only, so it needs a
	// subscription.
	ownPath bool
	// ownCheckpoint: with ownPath, the subscription needed is the one to checkpoint wake-ups (visum#912).
	ownCheckpoint bool
	// reach: a client key with a reach runs this leaf (#721), because every read it makes is cut to the reach and
	// every write it makes stays inside it. Deny by default.
	reach bool
	// memory, with reach or reachWrite: the leaf is about the owner's memory (people, cases, register, checkpoints,
	// notes, rules, styles), so a reach cuts the cases and styles for it too (#799, internal/store/reach_memory.go).
	// The people are cut for every leaf.
	memory bool
	// reachWrite: a key with a reach may run this write (#794), because its target and its sending account are decided
	// by the reach and every guard it runs reads the whole database. With memory (#799), nothing is sent and the verb
	// itself finds its target through the cut (internal/store/reach_writes.go). Deny by default.
	reachWrite bool
}

// internalName is the internal name of the leaf, the one the envelope and the gates carry.
func (d commandDescriptor) internalName() string {
	if d.verb != nil {
		return d.verb().internal
	}
	return d.name
}

// declaration is the options and positionals the leaf accepts.
func (d commandDescriptor) declaration() commandDecl {
	switch {
	case d.verb != nil:
		return d.verb().decl
	case d.args != nil:
		return d.args()
	}
	return commandDecl{}
}

// commandRouters are the objects whose verbs are chosen by their own reader rather than by runGroup.
func commandRouters() map[string]commandFunc {
	return map[string]commandFunc{"agenda": runAgenda, "wakeup": runWakeup}
}

// commandTable is every command leaf of the CLI. It is a function, not a variable: the handlers reach the usage
// failure, which lists the commands derived from it.
func commandTable() []commandDescriptor { //nolint:funlen // a table: one line per command
	return []commandDescriptor{
		{path: "agenda block link", verb: agendaBlockLinkDecl, class: core.ClassDraft, effect: effectLocal},
		{path: "agenda block propose-removal", verb: agendaBlockProposeRemovalDecl, class: core.ClassDraft, effect: effectLocal},
		{path: "agenda block remove", verb: agendaBlockRemoveDecl, class: core.ClassSend, effect: effectExternal, mcp: mcpShort, reachWrite: true},
		{path: "agenda blocks", verb: agendaBlocksLeaf, class: core.ClassRead, effect: effectRead},
		{path: "agenda confirm", verb: agendaConfirmDecl, class: core.ClassSend, effect: effectLocal, reachWrite: true},
		{path: "agenda conflicts", verb: agendaConflictsLeaf, class: core.ClassRead, effect: effectRead},
		{path: "agenda create", verb: agendaCreateDecl, class: core.ClassSend, effect: effectExternal, mcp: mcpShort, reachWrite: true},
		{path: "agenda decision", verb: agendaDecisionDecl, class: core.ClassGovernance, effect: effectLocal},
		{path: "agenda decisions", verb: agendaDecisionsLeaf, class: core.ClassRead, forms: map[string]core.CommandClass{"--event": core.ClassDraft}, effect: effectRead},
		{path: "agenda delete", verb: agendaDeleteDecl, class: core.ClassSend, effect: effectExternal, mcp: mcpShort, reachWrite: true},
		{path: "agenda list", verb: agendaListLeaf, class: core.ClassRead, forms: map[string]core.CommandClass{"--read-source": core.ClassDraft}, effect: effectRead, mcp: mcpShort, reach: true},
		{path: "agenda meeting", verb: agendaMeetingDecl, class: core.ClassSend, effect: effectExternal, mcp: mcpShort, reachWrite: true},
		{path: "agenda modify", verb: agendaModifyDecl, class: core.ClassSend, effect: effectExternal, mcp: mcpShort, reachWrite: true},
		{path: "agenda pending", verb: agendaPendingLeaf, class: core.ClassRead, effect: effectRead},
		{path: "agenda reply", verb: agendaReplyDecl, class: core.ClassSend, effect: effectExternal, mcp: mcpShort, reachWrite: true},

		{path: "approval list", verb: approvalListLeaf, class: core.ClassRead, effect: effectRead},
		{path: "approval verify", verb: approvalVerifyDecl, class: core.ClassSend, effect: effectLocal},

		{path: "attachment list", verb: attachmentListLeaf, class: core.ClassRead, effect: effectLocal, reach: true},
		{path: "attachment read", verb: attachmentReadLeaf, class: core.ClassRead, effect: effectLocal, reach: true},

		{path: "auto resume", verb: autoResumeDecl, class: core.ClassGovernance, effect: effectGovernance},
		{path: "auto state", verb: autoStateLeaf, class: core.ClassRead, effect: effectRead, reach: true},
		{path: "auto suspend", verb: autoSuspendDecl, class: core.ClassDraft, effect: effectGovernance, mcp: mcpShort, reachWrite: true},
		{path: "backup", verb: backupDecl, class: core.ClassGovernance, effect: effectLocal},
		{path: "brief", name: "brief", run: runBrief, args: briefCommandDecl, class: core.ClassRead, effect: effectRead, mcp: mcpShort, reach: true, memory: true},
		{path: "candidates", verb: candidatesLeaf, class: core.ClassRead, effect: effectRead},

		{path: "case link", verb: caseLinkLeaf, class: core.ClassDraft, effect: effectLocal, reachWrite: true, memory: true},
		{path: "case list", verb: caseListLeaf, class: core.ClassRead, effect: effectRead, reach: true, memory: true},
		{path: "case open", verb: caseOpenLeaf, class: core.ClassDraft, effect: effectLocal, reachWrite: true, memory: true},
		{path: "case show", verb: caseShowLeaf, class: core.ClassRead, effect: effectRead, reach: true, memory: true},
		{path: "case state", verb: caseStateLeaf, class: core.ClassDraft, effect: effectLocal, reachWrite: true, memory: true},
		{path: "case unlink", verb: caseUnlinkLeaf, class: core.ClassGovernance, effect: effectGovernance, reachWrite: true, memory: true},

		{path: "channel attach-members", verb: channelAttachMembersLeaf, class: core.ClassGovernance, effect: effectLocal},
		{path: "channel list", verb: channelListLeaf, class: core.ClassRead, effect: effectRead},
		{path: "channel make-reactive", verb: channelMakeReactiveDecl, class: core.ClassDraft, effect: effectLocal},
		{path: "channel reactive", verb: channelReactiveLeaf, class: core.ClassRead, effect: effectRead},
		{path: "channel set", verb: channelSetDecl, class: core.ClassGovernance, effect: effectLocal},

		{path: "checkpoint close", verb: checkpointCloseLeaf, class: core.ClassDraft, effect: effectLocal, reachWrite: true, ownPath: true, ownCheckpoint: true},
		{path: "checkpoint list", verb: checkpointListLeaf, class: core.ClassRead, effect: effectRead, reach: true, memory: true},

		{path: "client-key can", verb: clientKeyCanDecl, class: core.ClassRead, effect: effectRead, reach: true},
		{path: "client-key caps", verb: clientKeyCapsDecl, class: core.ClassKeyAdmin, effect: effectGovernance, mcp: mcpNever},
		{path: "client-key create", verb: clientKeyCreateDecl, class: core.ClassKeyAdmin, effect: effectGovernance, mcp: mcpNever},
		{path: "client-key list", verb: clientKeyListLeaf, class: core.ClassKeyAdmin, effect: effectRead, mcp: mcpNever},
		{path: "client-key revoke", verb: clientKeyRevokeDecl, class: core.ClassKeyAdmin, effect: effectGovernance, mcp: mcpNever},
		{path: "client-key role", verb: clientKeyRoleDecl, class: core.ClassKeyAdmin, effect: effectGovernance, mcp: mcpNever},
		{path: "client-key scope", verb: clientKeyScopeDecl, class: core.ClassKeyAdmin, effect: effectGovernance, mcp: mcpNever},
		{path: "client-key subscribe", verb: clientKeySubscribeDecl, class: core.ClassKeyAdmin, effect: effectGovernance, mcp: mcpNever},
		{path: "client-key unsubscribe", verb: clientKeyUnsubscribeDecl, class: core.ClassKeyAdmin, effect: effectGovernance, mcp: mcpNever},
		{path: "client-key wake", verb: clientKeyWakeDecl, class: core.ClassConsole, effect: effectGovernance, mcp: mcpNever},
		{path: "collect", verb: collectDecl, class: core.ClassDraft, effect: effectLocal},

		{path: "collection backfill-accounts", verb: collectionBackfillAccountsLeaf, class: core.ClassDraft, effect: effectLocal},
		{path: "collection fill-gaps", verb: collectionFillGapsLeaf, class: core.ClassDraft, effect: effectLocal},
		{path: "collection history", verb: collectionHistoryLeaf, class: core.ClassDraft, effect: effectLocal},
		{path: "collection seed", verb: collectionSeedLeaf, class: core.ClassDraft, effect: effectLocal},
		{path: "collection state", verb: collectionStateLeaf, class: core.ClassRead, effect: effectRead},
		{path: "connection", verb: connectionDecl, class: core.ClassGovernance, effect: effectLocal, mcp: mcpNever},

		{path: "context case", verb: contextCaseLeaf, class: core.ClassRead, effect: effectRead},
		{path: "context message", verb: contextMessageLeaf, class: core.ClassRead, effect: effectRead, reach: true},
		{path: "context person", verb: contextPersonLeaf, class: core.ClassRead, effect: effectRead},

		{path: "delivery resolve", verb: deliveryResolveDecl, class: core.ClassSend, effect: effectLocal},
		{path: "delivery uncertain", verb: deliveryUncertainLeaf, class: core.ClassRead, effect: effectRead},
		{path: "demo", name: "demo", run: runDemo, args: demoCommandDecl, class: core.ClassConsole, effect: effectLocal, mcp: mcpNever},
		{path: "exchanges", verb: exchangesLeaf, class: core.ClassRead, effect: effectRead, reach: true},

		{path: "follow confirm", verb: followConfirmDecl, class: core.ClassGovernance, effect: effectGovernance},
		{path: "follow list", verb: followListLeaf, class: core.ClassRead, effect: effectRead, mcp: mcpShort},
		{path: "follow priority", verb: followPriorityDecl, class: core.ClassGovernance, effect: effectGovernance, mcp: mcpShort},
		{path: "follow remove", verb: followRemoveDecl, class: core.ClassGovernance, effect: effectGovernance},
		{path: "follow set", verb: followSetDecl, class: core.ClassGovernance, effect: effectGovernance, mcp: mcpShort},
		{path: "follow test", verb: followTestDecl, class: core.ClassRead, effect: effectRead},

		{path: "group add", verb: groupAddLeaf, class: core.ClassGovernance, effect: effectLocal},
		{path: "group list", verb: groupListLeaf, class: core.ClassRead, effect: effectRead},
		{path: "group member", verb: groupMemberLeaf, class: core.ClassGovernance, effect: effectLocal},
		{path: "group show", verb: groupShowLeaf, class: core.ClassRead, effect: effectRead},
		{path: "health", name: "health", run: runHealth, args: healthCommandDecl, class: core.ClassSend, effect: effectExternal},
		{path: "help", name: "help", run: runHelp, args: helpCommandDecl, class: core.ClassRead, effect: effectRead, mcp: mcpNever},

		{path: "learning ignore", verb: learningIgnoreLeaf, class: core.ClassDraft, effect: effectLocal},
		{path: "learning mark-done", verb: learningMarkDoneLeaf, class: core.ClassDraft, effect: effectLocal},
		{path: "learning postpone", verb: learningPostponeLeaf, class: core.ClassDraft, effect: effectLocal},
		{path: "learning reset", verb: learningResetLeaf, class: core.ClassDraft, effect: effectLocal},
		{path: "learning signals", verb: learningSignalsLeaf, class: core.ClassRead, effect: effectRead},

		{path: "link search", verb: linkSearchLeaf, class: core.ClassRead, effect: effectRead},

		{path: "log add", verb: logAddLeaf, class: core.ClassDraft, effect: effectLocal},
		{path: "log list", verb: logListLeaf, class: core.ClassRead, effect: effectRead},

		{path: "mail create", verb: mailCreateLeaf, class: core.ClassSend, effect: effectExternal, mcp: mcpShort, reachWrite: true},
		{path: "mail dedupe", verb: mailDedupeLeaf, class: core.ClassDraft, effect: effectLocal},
		{path: "mail forward", verb: mailForwardLeaf, class: core.ClassSend, effect: effectExternal, mcp: mcpShort, reachWrite: true},
		{path: "mail refetch-bodies", verb: mailRefetchBodiesLeaf, class: core.ClassDraft, effect: effectLocal},
		{path: "mail reply", verb: mailReplyLeaf, class: core.ClassSend, effect: effectExternal, mcp: mcpShort, reachWrite: true},
		{path: "mail search", verb: mailSearchLeaf, class: core.ClassRead, effect: effectRead, mcp: mcpShort, reach: true},
		{path: "mail thread", verb: mailThreadLeaf, class: core.ClassRead, effect: effectRead, reach: true},

		{path: "mandate confirm", verb: mandateConfirmLeaf, class: core.ClassGovernance, effect: effectGovernance},
		{path: "mandate list", verb: mandateListLeaf, class: core.ClassRead, effect: effectRead},
		{path: "mandate refuse", verb: mandateRefuseLeaf, class: core.ClassGovernance, effect: effectGovernance},
		{path: "mandate review", verb: mandateReviewLeaf, class: core.ClassGovernance, effect: effectGovernance},
		{path: "mandate revoke", verb: mandateRevokeLeaf, class: core.ClassGovernance, effect: effectGovernance},
		{path: "mandate set", verb: mandateSetDecl, class: core.ClassGovernance, effect: effectGovernance},
		{path: "mandate suggestions", verb: mandateSuggestionsLeaf, class: core.ClassRead, effect: effectRead},
		{path: "mandate topics", verb: mandateTopicsDecl, class: core.ClassGovernance, effect: effectGovernance},
		{path: "mcp", name: "mcp", run: runMCP, args: mcpCommandDecl, class: core.ClassConsole, effect: effectLocal, mcp: mcpNever},

		{path: "message backfill-bursts", verb: messageBackfillBurstsLeaf, class: core.ClassDraft, effect: effectLocal},
		{path: "message claim", verb: messageClaimLeaf, class: core.ClassDraft, effect: effectLocal, mcp: mcpShort, reach: true},
		{path: "message confirm", verb: messageConfirmLeaf, class: core.ClassDraft, effect: effectLocal, reachWrite: true},
		{path: "message mark", verb: messageMarkLeaf, class: core.ClassSend, effect: effectExternal, reach: true},
		{path: "message qualify", verb: messageQualifyLeaf, class: core.ClassDraft, effect: effectLocal, reachWrite: true, memory: true},
		{path: "message refetch-mail-fields", verb: messageRefetchMailFieldsLeaf, class: core.ClassDraft, effect: effectLocal},
		{path: "message refetch-source-class", verb: messageRefetchSourceClassLeaf, class: core.ClassDraft, effect: effectLocal},
		{path: "message search", verb: messageSearchLeaf, class: core.ClassRead, effect: effectRead, reach: true},
		{path: "message sender", verb: messageSenderLeaf, class: core.ClassGovernance, effect: effectLocal},
		{path: "message sender-backfill", verb: messageSenderBackfillLeaf, class: core.ClassGovernance, effect: effectLocal},
		{path: "message show", verb: messageShowLeaf, class: core.ClassRead, effect: effectRead, mcp: mcpShort, reach: true},

		{path: "mode matrix", verb: modeMatrixLeaf, class: core.ClassRead, effect: effectRead},
		{path: "mode show", verb: modeShowLeaf, class: core.ClassRead, effect: effectRead, reach: true},

		{path: "note add", verb: noteAddLeaf, class: core.ClassDraft, effect: effectLocal, reachWrite: true, memory: true},
		{path: "note list", verb: noteListLeaf, class: core.ClassRead, effect: effectRead, reach: true, memory: true},
		{path: "note remove", verb: noteRemoveLeaf, class: core.ClassDraft, effect: effectLocal, reachWrite: true, memory: true},

		{path: "person add", verb: personAddLeaf, class: core.ClassGovernance, effect: effectLocal},
		{path: "person alias", verb: personAliasLeaf, class: core.ClassGovernance, effect: effectLocal, reachWrite: true, memory: true},
		{path: "person distinct", verb: personDistinctLeaf, class: core.ClassGovernance, effect: effectLocal},
		{path: "person duplicates", verb: personDuplicatesLeaf, class: core.ClassRead, effect: effectRead, reach: true, memory: true},
		{path: "person fact", verb: personFactLeaf, class: core.ClassDraft, effect: effectLocal, reachWrite: true, memory: true},
		{path: "person identities", verb: personIdentitiesLeaf, class: core.ClassRead, effect: effectRead, reach: true, memory: true},
		{path: "person identity-add", verb: personIdentityAddLeaf, class: core.ClassGovernance, effect: effectLocal, reachWrite: true, memory: true},
		{path: "person identity-confirm", verb: personIdentityConfirmLeaf, class: core.ClassGovernance, effect: effectLocal, reachWrite: true, memory: true},
		{path: "person identity-unlink", verb: personIdentityUnlinkLeaf, class: core.ClassGovernance, effect: effectLocal, reachWrite: true, memory: true},
		{path: "person inventory", verb: personInventoryLeaf, class: core.ClassRead, effect: effectRead, reach: true, memory: true},
		{path: "person merge", verb: personMergeLeaf, class: core.ClassGovernance, effect: effectLocal},
		{path: "person merge-preview", verb: personMergePreviewLeaf, class: core.ClassRead, effect: effectRead},
		{path: "person nature", verb: personNatureLeaf, class: core.ClassGovernance, effect: effectGovernance, reachWrite: true, memory: true},
		{path: "person seal", verb: personSealLeaf, class: core.ClassGovernance, effect: effectGovernance},
		{path: "person place", verb: personPlaceLeaf, class: core.ClassGovernance, effect: effectGovernance},
		{path: "person search", verb: personSearchLeaf, class: core.ClassRead, effect: effectRead, reach: true, memory: true},
		{path: "person show", verb: personShowLeaf, class: core.ClassRead, effect: effectRead, reach: true, memory: true},
		{path: "person topic", verb: personTopicLeaf, class: core.ClassDraft, effect: effectLocal, reachWrite: true, memory: true},
		{path: "person trust", verb: personTrustLeaf, class: core.ClassGovernance, effect: effectGovernance, reachWrite: true, memory: true},
		{path: "person unseal", verb: personUnsealLeaf, class: core.ClassGovernance, effect: effectGovernance},

		{path: "phase set", verb: phaseSetDecl, class: core.ClassGovernance, effect: effectGovernance},
		{path: "phase show", verb: phaseShowLeaf, class: core.ClassRead, effect: effectRead},

		{path: "preflight cancel", verb: preflightCancelDecl, class: core.ClassSend, effect: effectLocal, reachWrite: true},
		{path: "preflight confirm", verb: preflightConfirmDecl, class: core.ClassSend, effect: effectLocal, mcp: mcpShort, reachWrite: true},
		{path: "preflight list", verb: preflightListLeaf, class: core.ClassRead, effect: effectRead, reach: true},
		{path: "preflight open", verb: preflightOpenDecl, class: core.ClassSend, effect: effectLocal, mcp: mcpShort, reachWrite: true},
		{path: "preflight show", verb: preflightShowLeaf, class: core.ClassRead, effect: effectRead, reach: true},

		{path: "proposal decide", verb: proposalDecideDecl, class: core.ClassSend, effect: effectGovernance, reachWrite: true},
		{path: "proposal drop", verb: proposalDropDecl, class: core.ClassDraft, effect: effectLocal, reachWrite: true},
		{path: "proposal list", verb: proposalListLeaf, class: core.ClassRead, effect: effectRead, reach: true},
		{path: "proposal show", verb: proposalShowLeaf, class: core.ClassRead, effect: effectRead, reach: true},
		{path: "propose", verb: proposeDecl, class: core.ClassDraft, effect: effectExternal, mcp: mcpShort, reachWrite: true},
		{path: "react", verb: reactDecl, class: core.ClassSend, effect: effectExternal, mcp: mcpShort, reachWrite: true},

		{path: "reading seen", verb: readingSeenLeaf, class: core.ClassDraft, effect: effectLocal},

		{path: "register note", verb: registerNoteDecl, class: core.ClassDraft, effect: effectLocal, reachWrite: true, memory: true},
		{path: "register show", verb: registerShowLeaf, class: core.ClassRead, effect: effectRead, reach: true, memory: true},
		{path: "register summary", verb: registerSummaryLeaf, class: core.ClassRead, effect: effectRead, reach: true, memory: true},

		{path: "repo complete", verb: repoCompleteDecl, class: core.ClassDraft, effect: effectLocal},
		{path: "repo list", verb: repoListLeaf, class: core.ClassRead, effect: effectRead},
		{path: "repo qualify", verb: repoQualifyDecl, class: core.ClassDraft, effect: effectLocal},
		{path: "repo show", verb: repoShowLeaf, class: core.ClassRead, effect: effectRead},

		{path: "report deliveries", verb: reportDeliveriesLeaf, class: core.ClassDraft, effect: effectLocal},
		{path: "route", verb: routeLeaf, class: core.ClassRead, effect: effectRead},

		{path: "routing coverage", verb: routingCoverageLeaf, class: core.ClassRead, effect: effectRead},

		{path: "rule add", verb: ruleAddDecl, class: core.ClassGovernance, effect: effectLocal},
		{path: "rule attach", verb: ruleAttachDecl, class: core.ClassGovernance, effect: effectLocal},
		{path: "rule confirm", verb: ruleConfirmDecl, class: core.ClassGovernance, effect: effectGovernance},
		{path: "rule list", verb: ruleListLeaf, class: core.ClassRead, effect: effectRead, reach: true, memory: true},
		{path: "rule remove", verb: ruleRemoveDecl, class: core.ClassGovernance, effect: effectLocal},
		{path: "rule show", verb: ruleShowLeaf, class: core.ClassRead, effect: effectRead, reach: true, memory: true},
		{path: "search", name: "recherche", run: runSearch, args: searchCommandDecl, class: core.ClassRead,
			forms: map[string]core.CommandClass{"index": core.ClassDraft, "install": core.ClassGovernance}, effect: effectRead, mcp: mcpShort, reach: true},
		{path: "send", verb: sendDecl, class: core.ClassSend, effect: effectExternal, mcp: mcpShort, reachWrite: true},
		{path: "serve", name: "serve", run: runServe, args: serveCommandDecl, class: core.ClassConsole, effect: effectLocal, mcp: mcpNever},

		{path: "setting list", name: "reglage lister", run: runSetting, class: core.ClassRead, effect: effectRead},
		{path: "setting reset", name: "reglage reinitialiser", run: runSetting, args: settingResetDecl, class: core.ClassGovernance, effect: effectGovernance},
		{path: "setting set", name: "reglage poser", run: runSetting, args: settingSetDecl, class: core.ClassGovernance, effect: effectGovernance},

		{path: "space list", verb: spaceListLeaf, class: core.ClassRead, effect: effectRead, mcp: mcpShort, reach: true},
		{path: "state", name: "etat", run: runState, class: core.ClassRead, effect: effectRead, mcp: mcpShort, reach: true},

		{path: "style import", verb: styleImportLeaf, class: core.ClassDraft, effect: effectLocal},
		{path: "style list", verb: styleListLeaf, class: core.ClassRead, effect: effectRead, reach: true, memory: true},
		{path: "style refuse", verb: styleRefuseLeaf, class: core.ClassGovernance, effect: effectGovernance},
		{path: "style resolve", verb: styleResolveLeaf, class: core.ClassRead, effect: effectRead, reach: true, memory: true},
		{path: "style seed", verb: styleSeedLeaf, class: core.ClassDraft, effect: effectLocal},
		{path: "style show", verb: styleShowLeaf, class: core.ClassRead, effect: effectRead, reach: true, memory: true},
		{path: "style to-validate", verb: styleToValidateLeaf, class: core.ClassRead, effect: effectRead, reach: true, memory: true},
		{path: "style validate", verb: styleValidateLeaf, class: core.ClassGovernance, effect: effectGovernance},
		{path: "to-handle", name: "a-traiter", run: runToHandle, args: toHandleCommandDecl, class: core.ClassRead, effect: effectRead, mcp: mcpShort, reach: true},

		{path: "topic list", verb: topicListLeaf, class: core.ClassRead, effect: effectRead, reach: true},
		{path: "topic repo", verb: topicRepoLeaf, class: core.ClassDraft, effect: effectLocal},
		{path: "topic scope", verb: topicScopeLeaf, class: core.ClassGovernance, effect: effectGovernance},
		{path: "topic set", verb: topicSetLeaf, class: core.ClassDraft, effect: effectLocal},

		{path: "wakeup close", verb: wakeupCloseDecl, class: core.ClassDraft, effect: effectLocal, reach: true, ownPath: true},
		{path: "wakeup incoming", verb: wakeupIncomingDecl, class: core.ClassGovernance, effect: effectGovernance},
		{path: "wakeup list", name: "reveil lister", run: runWakeup, args: wakeupListDecl, class: core.ClassRead, effect: effectRead, reach: true},
		{path: "wakeup pace list", verb: paceListDecl, class: core.ClassRead, effect: effectRead},
		{path: "wakeup pace set", verb: paceSetDecl, class: core.ClassDraft, effect: effectLocal},
		{path: "wakeup pace stop", verb: paceStopDecl, class: core.ClassDraft, effect: effectLocal},
		{path: "wakeup show", verb: wakeupShowDecl, class: core.ClassRead, effect: effectRead, mcp: mcpShort, reach: true},
		{path: "wakeup test", verb: wakeupTestDecl, class: core.ClassSend, effect: effectExternal},
		{path: "watch", verb: watchDecl, class: core.ClassDraft, effect: effectLocal, mcp: mcpNever},
		{path: "welcome", name: "accueil", run: runWelcome, args: welcomeCommandDecl, class: core.ClassRead, effect: effectRead, mcp: mcpShort, reach: true},
	}
}

// commandOf is the descriptor of one public path.
func commandOf(path string) (commandDescriptor, bool) {
	for _, d := range commandTable() {
		if d.path == path {
			return d, true
		}
	}
	return commandDescriptor{}, false
}

// verbOf is the database leaf of one public path of the table; a path without one answers an empty declaration.
func verbOf(path string) verbDecl {
	if d, ok := commandOf(path); ok && d.verb != nil {
		return d.verb()
	}
	return verbDecl{}
}

// verbsOf are the words that may follow prefix ("wakeup", "agenda block"), alphabetical: the invalid-choice listing.
func verbsOf(prefix string) []string {
	verbs := map[string]bool{}
	for _, d := range commandTable() {
		if rest, ok := strings.CutPrefix(d.path, prefix+" "); ok {
			verb, _, _ := strings.Cut(rest, " ")
			verbs[verb] = true
		}
	}
	return slices.Sorted(maps.Keys(verbs))
}

// groupDeclOf is the group of one object word. A sub-group ("block" of agenda) stands among the verbs without a
// leaf: its router reads it before runGroup would.
func groupDeclOf(object string) groupDecl {
	group := groupDecl{object: object, verbs: map[string]verbDecl{}, order: verbsOf(object)}
	for _, verb := range group.order {
		group.verbs[verb] = verbOf(object + " " + verb)
	}
	return group
}

// commandsFrom derives the handler of every command word of a table.
func commandsFrom(table []commandDescriptor) map[string]commandFunc {
	routers := commandRouters()
	handlers := map[string]commandFunc{}
	for _, d := range table {
		word, _, grouped := strings.Cut(d.path, " ")
		switch {
		case routers[word] != nil:
			handlers[word] = routers[word]
		case d.run != nil:
			handlers[word] = d.run
		case grouped:
			handlers[word] = func(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
				return runGroup(argv, req, prog0, stdout, stderr, groupDeclOf(word))
			}
		case d.verb != nil:
			handlers[word] = bare(d.verb)
		}
	}
	return handlers
}

// reachAwareLeaf says a key with a reach may run this leaf.
func reachAwareLeaf(path string) bool {
	d, ok := commandOf(path)
	return ok && d.reach
}

// reachAwareLeaves are the leaves a key with a reach may run, sorted.
func reachAwareLeaves() []string {
	out := []string{}
	for _, d := range commandTable() {
		if d.reach {
			out = append(out, d.path)
		}
	}
	slices.Sort(out)
	return out
}

// reachCutsMemory says a reach cuts the owner's memory too for this leaf.
func reachCutsMemory(path string) bool {
	d, ok := commandOf(path)
	return ok && d.memory
}

// reachWriteLeaf says a key with a reach may run this write.
func reachWriteLeaf(path string) bool {
	d, ok := commandOf(path)
	return ok && d.reachWrite
}

// reachWriteLeaves are the writes a key with a reach may run, sorted.
func reachWriteLeaves() []string {
	out := []string{}
	for _, d := range commandTable() {
		if d.reachWrite {
			out = append(out, d.path)
		}
	}
	slices.Sort(out)
	return out
}
