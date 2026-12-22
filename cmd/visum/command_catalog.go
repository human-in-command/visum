// The command table of the CLI (#835): one descriptor per command leaf. The top-level command words, the verbs of
// every group, the MCP tools and the leaves a key with a reach may run all derive from it.

package main

import (
	"io"
	"maps"
	"slices"
	"strings"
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

// commandRole is the class a client key needs to call a leaf. No leaf has one yet (#795).
type commandRole int

const roleUnset commandRole = 0

// commandDescriptor declares one command leaf. A leaf answered over an open database gives verb; a leaf that reads
// its own command line gives run, its internal name and, for the catalogue, its arguments.
type commandDescriptor struct {
	path   string // the public path, e.g. "proposal decide": the key of the help catalogue
	verb   func() verbDecl
	name   string // internal name, of a leaf with run only
	run    commandFunc
	args   func() commandDecl // of a leaf with run only; nil when it takes none
	effect commandEffect
	mcp    string // MCP tool name, "" when the leaf is not exposed
	role   commandRole
	// reach: a client key with a reach runs this leaf (#721), because every read it makes is cut to the reach and
	// every write it makes stays inside it. Deny by default.
	reach bool
	// memory, with reach: the leaf is about the owner's memory (people, cases, register, checkpoints, notes, rules,
	// styles), so a reach cuts the people for it too (#799, internal/store/reach_memory.go). The other leaves meet a
	// person through an object already in reach and do not pay for that cut.
	memory bool
	// reachWrite: a key with a reach may run this write (#794), because its target and its sending account are decided
	// by the reach and every guard it runs reads the whole database. Deny by default.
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
		{path: "agenda block link", verb: agendaBlockLinkDecl, effect: effectLocal},
		{path: "agenda block propose-removal", verb: agendaBlockProposeRemovalDecl, effect: effectLocal},
		{path: "agenda block remove", verb: agendaBlockRemoveDecl, effect: effectExternal, mcp: "agenda_block_remove", reachWrite: true},
		{path: "agenda blocks", verb: agendaBlocksLeaf, effect: effectRead},
		{path: "agenda confirm", verb: agendaConfirmDecl, effect: effectLocal, reachWrite: true},
		{path: "agenda conflicts", verb: agendaConflictsLeaf, effect: effectRead},
		{path: "agenda create", verb: agendaCreateDecl, effect: effectExternal, mcp: "agenda_create", reachWrite: true},
		{path: "agenda decision", verb: agendaDecisionDecl, effect: effectLocal},
		{path: "agenda decisions", verb: agendaDecisionsLeaf, effect: effectRead},
		{path: "agenda delete", verb: agendaDeleteDecl, effect: effectExternal, mcp: "agenda_delete", reachWrite: true},
		{path: "agenda list", verb: agendaListLeaf, effect: effectRead, mcp: "agenda_list", reach: true},
		{path: "agenda meeting", verb: agendaMeetingDecl, effect: effectExternal, mcp: "agenda_meeting", reachWrite: true},
		{path: "agenda modify", verb: agendaModifyDecl, effect: effectExternal, mcp: "agenda_modify", reachWrite: true},
		{path: "agenda pending", verb: agendaPendingLeaf, effect: effectRead},
		{path: "agenda reply", verb: agendaReplyDecl, effect: effectExternal, mcp: "agenda_reply", reachWrite: true},

		{path: "approval list", verb: approvalListLeaf, effect: effectRead},
		{path: "approval verify", verb: approvalVerifyDecl, effect: effectLocal},

		{path: "attachment list", verb: attachmentListLeaf, effect: effectLocal, reach: true},
		{path: "attachment read", verb: attachmentReadLeaf, effect: effectLocal, reach: true},

		{path: "auto resume", verb: autoResumeDecl, effect: effectGovernance},
		{path: "auto state", verb: autoStateLeaf, effect: effectRead},
		{path: "auto suspend", verb: autoSuspendDecl, effect: effectGovernance, mcp: "auto_suspend"},
		{path: "backup", verb: backupDecl, effect: effectLocal},
		{path: "brief", name: "brief", run: runBrief, args: briefCommandDecl, effect: effectRead, mcp: "brief", reach: true},
		{path: "candidates", verb: candidatesLeaf, effect: effectRead},

		{path: "case link", verb: caseLinkLeaf, effect: effectLocal},
		{path: "case list", verb: caseListLeaf, effect: effectRead, reach: true, memory: true},
		{path: "case open", verb: caseOpenLeaf, effect: effectLocal},
		{path: "case show", verb: caseShowLeaf, effect: effectRead, reach: true, memory: true},
		{path: "case state", verb: caseStateLeaf, effect: effectLocal},
		{path: "case unlink", verb: caseUnlinkLeaf, effect: effectGovernance},

		{path: "channel attach-members", verb: channelAttachMembersLeaf, effect: effectLocal},
		{path: "channel list", verb: channelListLeaf, effect: effectRead},
		{path: "channel make-reactive", verb: channelMakeReactiveDecl, effect: effectLocal},
		{path: "channel reactive", verb: channelReactiveLeaf, effect: effectRead},
		{path: "channel set", verb: channelSetDecl, effect: effectLocal},

		{path: "checkpoint close", verb: checkpointCloseLeaf, effect: effectLocal},
		{path: "checkpoint list", verb: checkpointListLeaf, effect: effectRead, reach: true, memory: true},

		{path: "client-key create", verb: clientKeyCreateDecl, effect: effectGovernance},
		{path: "client-key list", verb: clientKeyListLeaf, effect: effectRead},
		{path: "client-key revoke", verb: clientKeyRevokeDecl, effect: effectGovernance},
		{path: "client-key scope", verb: clientKeyScopeDecl, effect: effectGovernance},
		{path: "collect", verb: collectDecl, effect: effectLocal},

		{path: "collection backfill-accounts", verb: collectionBackfillAccountsLeaf, effect: effectLocal},
		{path: "collection fill-gaps", verb: collectionFillGapsLeaf, effect: effectLocal},
		{path: "collection history", verb: collectionHistoryLeaf, effect: effectLocal},
		{path: "collection seed", verb: collectionSeedLeaf, effect: effectLocal},
		{path: "collection state", verb: collectionStateLeaf, effect: effectRead},
		{path: "connection", verb: connectionDecl, effect: effectLocal},

		{path: "context case", verb: contextCaseLeaf, effect: effectRead},
		{path: "context message", verb: contextMessageLeaf, effect: effectRead, reach: true},
		{path: "context person", verb: contextPersonLeaf, effect: effectRead},

		{path: "delivery resolve", verb: deliveryResolveDecl, effect: effectLocal},
		{path: "delivery uncertain", verb: deliveryUncertainLeaf, effect: effectRead},
		{path: "demo", name: "demo", run: runDemo, args: demoCommandDecl, effect: effectLocal},
		{path: "exchanges", verb: exchangesLeaf, effect: effectRead},

		{path: "follow list", verb: followListLeaf, effect: effectRead, mcp: "follow_list"},
		{path: "follow priority", verb: followPriorityDecl, effect: effectGovernance, mcp: "follow_priority"},
		{path: "follow remove", verb: followRemoveDecl, effect: effectGovernance},
		{path: "follow set", verb: followSetDecl, effect: effectGovernance, mcp: "follow_set"},
		{path: "follow test", verb: followTestDecl, effect: effectRead},

		{path: "group add", verb: groupAddLeaf, effect: effectLocal},
		{path: "group list", verb: groupListLeaf, effect: effectRead},
		{path: "group member", verb: groupMemberLeaf, effect: effectLocal},
		{path: "group show", verb: groupShowLeaf, effect: effectRead},
		{path: "health", name: "health", run: runHealth, args: healthCommandDecl, effect: effectExternal},
		{path: "help", name: "help", run: runHelp, args: helpCommandDecl, effect: effectRead},

		{path: "learning ignore", verb: learningIgnoreLeaf, effect: effectLocal},
		{path: "learning mark-done", verb: learningMarkDoneLeaf, effect: effectLocal},
		{path: "learning postpone", verb: learningPostponeLeaf, effect: effectLocal},
		{path: "learning reset", verb: learningResetLeaf, effect: effectLocal},
		{path: "learning signals", verb: learningSignalsLeaf, effect: effectRead},

		{path: "link search", verb: linkSearchLeaf, effect: effectRead},

		{path: "log add", verb: logAddLeaf, effect: effectLocal},
		{path: "log list", verb: logListLeaf, effect: effectRead},

		{path: "mail create", verb: mailCreateLeaf, effect: effectExternal, mcp: "mail_create", reachWrite: true},
		{path: "mail dedupe", verb: mailDedupeLeaf, effect: effectLocal},
		{path: "mail forward", verb: mailForwardLeaf, effect: effectExternal, mcp: "mail_forward", reachWrite: true},
		{path: "mail refetch-bodies", verb: mailRefetchBodiesLeaf, effect: effectLocal},
		{path: "mail reply", verb: mailReplyLeaf, effect: effectExternal, mcp: "mail_reply", reachWrite: true},
		{path: "mail search", verb: mailSearchLeaf, effect: effectRead, mcp: "mail_search", reach: true},
		{path: "mail thread", verb: mailThreadLeaf, effect: effectRead, reach: true},

		{path: "mandate confirm", verb: mandateConfirmLeaf, effect: effectGovernance},
		{path: "mandate list", verb: mandateListLeaf, effect: effectRead},
		{path: "mandate refuse", verb: mandateRefuseLeaf, effect: effectGovernance},
		{path: "mandate review", verb: mandateReviewLeaf, effect: effectGovernance},
		{path: "mandate revoke", verb: mandateRevokeLeaf, effect: effectGovernance},
		{path: "mandate set", verb: mandateSetDecl, effect: effectGovernance},
		{path: "mandate suggestions", verb: mandateSuggestionsLeaf, effect: effectRead},
		{path: "mandate topics", verb: mandateTopicsDecl, effect: effectGovernance},
		{path: "mcp", name: "mcp", run: runMCP, effect: effectLocal},

		{path: "message backfill-bursts", verb: messageBackfillBurstsLeaf, effect: effectLocal},
		{path: "message claim", verb: messageClaimLeaf, effect: effectLocal, reach: true},
		{path: "message confirm", verb: messageConfirmLeaf, effect: effectLocal},
		{path: "message mark", verb: messageMarkLeaf, effect: effectExternal, reach: true},
		{path: "message qualify", verb: messageQualifyLeaf, effect: effectLocal},
		{path: "message refetch-mail-fields", verb: messageRefetchMailFieldsLeaf, effect: effectLocal},
		{path: "message refetch-source-class", verb: messageRefetchSourceClassLeaf, effect: effectLocal},
		{path: "message search", verb: messageSearchLeaf, effect: effectRead, reach: true},
		{path: "message sender", verb: messageSenderLeaf, effect: effectLocal},
		{path: "message sender-backfill", verb: messageSenderBackfillLeaf, effect: effectLocal},
		{path: "message show", verb: messageShowLeaf, effect: effectRead, mcp: "message_show", reach: true},

		{path: "mode matrix", verb: modeMatrixLeaf, effect: effectRead},
		{path: "mode show", verb: modeShowLeaf, effect: effectRead},

		{path: "note add", verb: noteAddLeaf, effect: effectLocal},
		{path: "note list", verb: noteListLeaf, effect: effectRead, reach: true, memory: true},
		{path: "note remove", verb: noteRemoveLeaf, effect: effectLocal},

		{path: "person add", verb: personAddLeaf, effect: effectLocal},
		{path: "person alias", verb: personAliasLeaf, effect: effectLocal},
		{path: "person distinct", verb: personDistinctLeaf, effect: effectLocal},
		{path: "person duplicates", verb: personDuplicatesLeaf, effect: effectRead, reach: true, memory: true},
		{path: "person fact", verb: personFactLeaf, effect: effectLocal},
		{path: "person identities", verb: personIdentitiesLeaf, effect: effectRead, reach: true, memory: true},
		{path: "person identity-add", verb: personIdentityAddLeaf, effect: effectLocal},
		{path: "person identity-confirm", verb: personIdentityConfirmLeaf, effect: effectLocal},
		{path: "person identity-unlink", verb: personIdentityUnlinkLeaf, effect: effectLocal},
		{path: "person inventory", verb: personInventoryLeaf, effect: effectRead, reach: true, memory: true},
		{path: "person merge", verb: personMergeLeaf, effect: effectLocal},
		{path: "person merge-preview", verb: personMergePreviewLeaf, effect: effectRead},
		{path: "person nature", verb: personNatureLeaf, effect: effectGovernance},
		{path: "person seal", verb: personSealLeaf, effect: effectGovernance},
		{path: "person search", verb: personSearchLeaf, effect: effectRead, reach: true, memory: true},
		{path: "person show", verb: personShowLeaf, effect: effectRead, reach: true, memory: true},
		{path: "person topic", verb: personTopicLeaf, effect: effectLocal},
		{path: "person trust", verb: personTrustLeaf, effect: effectGovernance},
		{path: "person unseal", verb: personUnsealLeaf, effect: effectGovernance},

		{path: "phase set", verb: phaseSetDecl, effect: effectGovernance},
		{path: "phase show", verb: phaseShowLeaf, effect: effectRead},

		{path: "preflight cancel", verb: preflightCancelDecl, effect: effectLocal, reachWrite: true},
		{path: "preflight confirm", verb: preflightConfirmDecl, effect: effectLocal, mcp: "preflight_confirm", reachWrite: true},
		{path: "preflight list", verb: preflightListLeaf, effect: effectRead, reach: true},
		{path: "preflight open", verb: preflightOpenDecl, effect: effectLocal, mcp: "preflight_open", reachWrite: true},
		{path: "preflight show", verb: preflightShowLeaf, effect: effectRead, reach: true},

		{path: "proposal decide", verb: proposalDecideDecl, effect: effectGovernance},
		{path: "proposal drop", verb: proposalDropDecl, effect: effectLocal, reachWrite: true},
		{path: "proposal list", verb: proposalListLeaf, effect: effectRead, reach: true},
		{path: "proposal show", verb: proposalShowLeaf, effect: effectRead, reach: true},
		{path: "propose", verb: proposeDecl, effect: effectExternal, mcp: "propose", reachWrite: true},
		{path: "react", verb: reactDecl, effect: effectExternal, mcp: "react", reachWrite: true},

		{path: "reading seen", verb: readingSeenLeaf, effect: effectLocal},

		{path: "register note", verb: registerNoteDecl, effect: effectLocal},
		{path: "register show", verb: registerShowLeaf, effect: effectRead, reach: true, memory: true},
		{path: "register summary", verb: registerSummaryLeaf, effect: effectRead, reach: true, memory: true},

		{path: "repo complete", verb: repoCompleteDecl, effect: effectLocal},
		{path: "repo list", verb: repoListLeaf, effect: effectRead},
		{path: "repo qualify", verb: repoQualifyDecl, effect: effectLocal},
		{path: "repo show", verb: repoShowLeaf, effect: effectRead},

		{path: "report deliveries", verb: reportDeliveriesLeaf, effect: effectLocal},
		{path: "route", verb: routeLeaf, effect: effectRead},

		{path: "routing coverage", verb: routingCoverageLeaf, effect: effectRead},

		{path: "rule add", verb: ruleAddDecl, effect: effectLocal},
		{path: "rule attach", verb: ruleAttachDecl, effect: effectLocal},
		{path: "rule confirm", verb: ruleConfirmDecl, effect: effectGovernance},
		{path: "rule list", verb: ruleListLeaf, effect: effectRead, reach: true, memory: true},
		{path: "rule remove", verb: ruleRemoveDecl, effect: effectLocal},
		{path: "rule show", verb: ruleShowLeaf, effect: effectRead, reach: true, memory: true},
		{path: "search", name: "recherche", run: runSearch, args: searchCommandDecl, effect: effectRead, mcp: "search", reach: true},
		{path: "send", verb: sendDecl, effect: effectExternal, mcp: "send", reachWrite: true},
		{path: "serve", name: "serve", run: runServe, args: serveCommandDecl, effect: effectLocal},

		{path: "setting list", name: "reglage lister", run: runSetting, effect: effectRead},
		{path: "setting reset", name: "reglage reinitialiser", run: runSetting, args: settingResetDecl, effect: effectGovernance},
		{path: "setting set", name: "reglage poser", run: runSetting, args: settingSetDecl, effect: effectGovernance},

		{path: "space list", verb: spaceListLeaf, effect: effectRead, mcp: "space_list", reach: true},
		{path: "state", name: "etat", run: runState, effect: effectRead, mcp: "state", reach: true},

		{path: "style import", verb: styleImportLeaf, effect: effectLocal},
		{path: "style list", verb: styleListLeaf, effect: effectRead, reach: true, memory: true},
		{path: "style refuse", verb: styleRefuseLeaf, effect: effectGovernance},
		{path: "style resolve", verb: styleResolveLeaf, effect: effectRead, reach: true, memory: true},
		{path: "style seed", verb: styleSeedLeaf, effect: effectLocal},
		{path: "style show", verb: styleShowLeaf, effect: effectRead, reach: true, memory: true},
		{path: "style to-validate", verb: styleToValidateLeaf, effect: effectRead, reach: true, memory: true},
		{path: "style validate", verb: styleValidateLeaf, effect: effectGovernance},
		{path: "to-handle", name: "a-traiter", run: runToHandle, args: toHandleCommandDecl, effect: effectRead, mcp: "to_handle", reach: true},

		{path: "topic list", verb: topicListLeaf, effect: effectRead},
		{path: "topic repo", verb: topicRepoLeaf, effect: effectLocal},
		{path: "topic set", verb: topicSetLeaf, effect: effectLocal},

		{path: "wakeup close", verb: wakeupCloseDecl, effect: effectLocal},
		{path: "wakeup incoming", verb: wakeupIncomingDecl, effect: effectGovernance},
		{path: "wakeup list", name: "reveil lister", run: runWakeup, args: wakeupListDecl, effect: effectRead, reach: true},
		{path: "wakeup pace list", verb: paceListDecl, effect: effectRead},
		{path: "wakeup pace set", verb: paceSetDecl, effect: effectLocal},
		{path: "wakeup pace stop", verb: paceStopDecl, effect: effectLocal},
		{path: "wakeup show", verb: wakeupShowDecl, effect: effectRead, mcp: "wakeup_show", reach: true},
		{path: "wakeup test", verb: wakeupTestDecl, effect: effectExternal},
		{path: "watch", verb: watchDecl, effect: effectLocal},
		{path: "welcome", name: "accueil", run: runWelcome, args: welcomeCommandDecl, effect: effectRead, mcp: "welcome", reach: true},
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
