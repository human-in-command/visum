// The native `react` (ported from `cmd_reagir` of `assistant/services_reaction.py`): every check that comes before
// the call to the source — the reaction itself, the matrix mode, the owner's word or the mandate, the kill switch,
// the members read again at the source, the pre-flight of the reaction, the discussion that moved, the earlier
// reaction of uncertain outcome — and `--dry-run`, which writes nothing. A reaction that passes every guard is
// delivered natively by write_react_deliver.go: authorized, reserved, written once, then completed or released. A
// source no shipped connector answers for is refused as the registry refuses it, and a shipped connector that does
// not validate a reaction name is refused as the capability check refuses it, before anything is read.

//nolint:misspell // the internal command and dest names are French, byte for byte
package main

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/connectors/m365"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// reactDecl is the native `react --message N --reaction R [--remove] [--approval ...] [--preflight PF-N] [--dry-run]`.
func reactDecl() verbDecl {
	return verbDecl{
		internal: "reagir", //nolint:misspell // internal command name, shared with Python
		decl: commandDecl{
			options: []optDecl{
				{flag: "--message", dest: "message", kind: optInt, required: true}, //nolint:misspell // internal dest name
				{flag: "--reaction", dest: "reaction", kind: optText, required: true},
				{flag: "--remove", dest: "retirer", kind: optFlag},      //nolint:misspell // internal dest name
				{flag: "--approval", dest: "parole", kind: optText},     //nolint:misspell // internal dest name
				{flag: "--preflight", dest: "preflight", kind: optText}, //nolint:misspell // internal dest name
				{flag: "--dry-run", dest: "simuler", kind: optFlag},     //nolint:misspell // internal dest name
			},
		},
		native: reactVerb,
	}
}

// reactRun is one native `react`.
type reactRun struct {
	native   nativeRead
	v        *leafValues
	internal string
	wantJSON bool
	stdout   io.Writer
	stderr   io.Writer
	warnings []string

	activeSystem string         // the system of the connector of the message, subject of the write authorization
	approvalID   *int64         // the owner's given approval, recorded for a real reaction (nil in a dry run)
	channel      map[string]any // the conversation of the message, kept for the summary
	seenMembers  []string       // who was read again at the source, for the member seal of the pre-flight check
}

func (r *reactRun) fail(err error) int {
	return writeAppFailure(r.native, r.internal, err, r.wantJSON, r.stdout, r.stderr)
}

func (r *reactRun) failStore(err error) int {
	return failUsage(r.native, r.internal, err.Error(), r.wantJSON, r.stdout, r.stderr)
}

// reactVerb answers `react` natively, on the connector and the account of the conversation of the message: a source no
// shipped connector answers for is refused as the registry refuses it, a shipped connector that validates no reaction
// name as the capability check refuses it, and a connector Go cannot open fails as its own failure. Nothing is handed
// over any more.
func reactVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ctx := context.Background()
	messageID, _ := v.intValue("message")
	// an unknown message keeps the active connector: load answers that it is not found
	var system string
	var accountID *int64
	_, channel, err := native.db.ProposeMessage(ctx, messageID)
	switch {
	case err == nil:
		system, accountID = rowStringOf(channel, "systeme"), intField(channel, "compte_id")
	case !errors.Is(err, store.ErrMessageNotFound):
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	route, err := resolveReactionRoute(ctx, native, system, accountID)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	if !core.IsBuiltInConnector(route.Provider) {
		return unknownReactSource(native, internal, route.Provider, wantJSON, stdout, stderr)
	}
	if !reactionNamesSystem(route.Provider) {
		return reactCapabilityFailure(native, internal, route.Provider, wantJSON, stdout, stderr)
	}
	if route.ChooseErr != nil {
		return writeAppFailure(native, internal, route.ChooseErr, wantJSON, stdout, stderr)
	}
	conn, err := openNamedConnector(native, route.Provider, route.Account)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	run := &reactRun{native: native, v: v, internal: internal, wantJSON: wantJSON, stdout: stdout, stderr: stderr,
		activeSystem: route.Provider}
	return run.execute(ctx, conn, route.Provider)
}

// unknownReactSource refuses a source no shipped connector answers for (`registre.charger`): a configuration
// failure naming the source and the known connectors.
func unknownReactSource(native nativeRead, internal, system string, wantJSON bool, stdout, stderr io.Writer) int {
	reason := native.rt.tr.T("msg.registre.unknown_connector", //nolint:misspell // message key shared with Python
		core.StringParam("connector", system),
		core.StringParam("known", strings.Join(core.BuiltInConnectors, ", ")))
	return writeAppFailure(native, internal, &core.AppError{Code: "config_invalide", Reason: reason}, //nolint:misspell // internal error code
		wantJSON, stdout, stderr)
}

// reactCapabilityFailure is the refusal of a shipped connector that validates no reaction name
// (`registre.capacite("valider_reaction")`): an external failure naming the connector and the ability in words. It
// comes before any read, as in Python, whose other connectors all refuse a reaction there first.
func reactCapabilityFailure(native nativeRead, internal, system string, wantJSON bool, stdout, stderr io.Writer) int {
	reason := native.rt.tr.T("msg.registre.capability_missing", //nolint:misspell // message key shared with Python
		core.StringParam("connector", system),
		core.StringParam("capability", native.rt.tr.T("label.capacite.valider_reaction"))) //nolint:misspell // catalogue key
	return failCode(native, internal, "externe", reason, wantJSON, stdout, stderr) //nolint:misspell // internal error code
}

// reactionNamesSystem says whether a shipped connector validates a reaction name: the trial connector and
// Microsoft 365 today. Every other shipped connector refuses the name check first, as Python's capability does,
// whether or not Go could open it.
func reactionNamesSystem(system string) bool {
	return system == demo.Name || system == m365.Name
}

// reactFacts is what the guards of one reaction weigh, once read.
type reactFacts struct {
	reaction         string
	remove           bool
	message, channel map[string]any
	mode             core.SendMode
	mandate          *core.MandateEvidence
	target           string
	groupNoGuard     bool
	preflight        *store.ReactPreflight
	seen             []string
	expected         []string
}

// load reads what the guards weigh, in Python's order, until the owner's word. done says the answer is written.
func (r *reactRun) load(ctx context.Context, conn core.ConnectorRead) (reactFacts, int, bool) {
	tr := r.native.rt.tr
	rn, err := connectors.Ability[core.ConnectorReactionNames](conn, "valider_reaction", tr)
	if err != nil {
		return reactFacts{}, r.fail(err), true
	}
	reaction, err := rn.NormalizeReaction(core.SealedText(r.v.text("reaction")))
	if err != nil {
		return reactFacts{}, r.fail(core.ReactionTextError(err, tr)), true
	}
	messageID, _ := r.v.intValue("message")
	message, channel, err := r.native.db.ProposeMessage(ctx, messageID)
	if err != nil {
		if errors.Is(err, store.ErrMessageNotFound) {
			reason := tr.T("msg.services_envoi.message_not_found", core.IntParam("id", messageID))
			return reactFacts{}, failCode(r.native, r.internal, "message_introuvable", reason, //nolint:misspell // internal error code
				r.wantJSON, r.stdout, r.stderr), true
		}
		return reactFacts{}, r.failStore(err), true
	}
	mode, err := r.native.db.ReactModeFor(ctx, message, channel, defaultMarkOf(r.native), nowISO(r.native), tr)
	if err != nil {
		return reactFacts{}, r.failStore(err), true
	}
	mandate, err := r.native.db.ReactMandateEvidence(ctx, mode.MandateID)
	if err != nil {
		return reactFacts{}, r.failStore(err), true
	}
	r.channel = channel
	expected, err := r.native.db.ReactMemberGuard(ctx, mustIntRow(channel, "id"))
	if err != nil {
		return reactFacts{}, r.failStore(err), true
	}
	channelType := rowStringOf(channel, "type")
	target := core.ReactionTargetKind(channelType, len(expected) > 0)
	groupWithoutGuard := channelType == core.ChannelTypeGroupChat && len(expected) == 0
	preflight, err := r.loadPreflight(ctx, groupWithoutGuard)
	if err != nil {
		return reactFacts{}, r.failStore(err), true
	}
	confirmed := []string{}
	if groupWithoutGuard && preflight != nil {
		confirmed = preflight.Sealed.Members
	}
	seen, expectedMembers, err := r.reactMembers(ctx, conn, channel, target, expected, confirmed)
	if err != nil {
		return reactFacts{}, r.failStore(err), true
	}
	r.seenMembers = seen
	return reactFacts{reaction: reaction, remove: r.v.flag("retirer"), message: message, channel: channel,
		mode: mode, mandate: mandate, target: target, groupNoGuard: groupWithoutGuard, preflight: preflight,
		seen: seen, expected: expectedMembers}, 0, false
}

// execute walks the guards in Python's order, then answers the dry-run, the refusals, or delivers the reaction.
func (r *reactRun) execute(ctx context.Context, conn core.ConnectorRead, activeSystem string) int {
	tr := r.native.rt.tr
	facts, code, done := r.load(ctx, conn)
	if done {
		return code
	}
	message, channel, mode, mandate := facts.message, facts.channel, facts.mode, facts.mandate
	reaction, remove, target := facts.reaction, facts.remove, facts.target
	seen, expectedMembers := facts.seen, facts.expected
	channelType := rowStringOf(channel, "type")
	approval, gateRefusals, code, done := r.reactApprovalGate(ctx)
	if done {
		return code
	}
	var approvalEvidence core.ApprovalEvidence
	if approval != nil {
		approvalEvidence = *approval
	}
	// a refused approval does not stop the command: its refusals accumulate, and the first stands in the
	// answer of the send guardrail in place of a missing approval, so it is never doubled
	var approvalRefusal *core.Refusal
	if len(gateRefusals) > 0 {
		approvalRefusal = &gateRefusals[0]
	}
	suspended, err := r.autoSuspended(ctx)
	if err != nil {
		return r.failStore(err)
	}
	now := nowISO(r.native)
	evaluated := core.EvaluateReaction(core.ActionRequest{
		Mode: mode, AutoSuspended: suspended, Approval: approvalEvidence, Mandate: mandate,
		VerifyMode: verifyModeOf(r.native), Now: now, TargetKind: target, ApprovalRefusal: approvalRefusal,
		Members: core.MemberEvidence{OneToOne: channelType == core.ChannelTypeChat1a1 || channelType == core.ChannelNotes,
			Reread: seen != nil, Seen: seen, ConfirmedAtPreflight: facts.groupNoGuard,
			ExpectedKnown: expectedMembers != nil, Expected: expectedMembers},
	}, tr)
	// the guardrail answers the gate's first refusal first, so the gate's refusals keep their place ahead of it
	decisionRefusals := evaluated
	if len(gateRefusals) > 1 {
		decisionRefusals = append(slices.Clone(gateRefusals), evaluated[1:]...)
	}
	decisionRefusals = append(decisionRefusals, core.LocalReactionRefusals(core.ReactionChannel{
		ChannelSystem: rowStringOf(channel, "systeme"), ActiveSystem: activeSystem, ChannelType: channelType,
		MessageRef: rowStringOf(message, "ref_message")}, tr)...)
	voieAuto := mode.Send == core.SendAuto && !suspended && approval == nil
	refusals, moved, err := r.writeGuards(ctx, conn, facts, voieAuto,
		core.SealText(core.SealedReactionText(reaction, remove)))
	if err != nil {
		return r.failStore(err)
	}
	allRefusals := append(decisionRefusals, refusals...)
	if r.v.flag("simuler") {
		return r.answer(reaction, remove, mode, allRefusals, moved, voieAuto)
	}
	if len(allRefusals) > 0 {
		return r.fail(core.NewRefusals(allRefusals...))
	}
	return r.deliver(ctx, conn, facts, voieAuto, moved)
}

// writeGuards walks the guards that come after the decision: the pre-flight of the reaction, the discussion that
// moved, the earlier reaction of uncertain outcome. The decision refusals arrive assembled, to keep Python's order.
func (r *reactRun) writeGuards(ctx context.Context, conn core.ConnectorRead, facts reactFacts, voieAuto bool,
	seal string) ([]core.Refusal, []core.ShownMessage, error) {
	tr := r.native.rt.tr
	refusals, moved := []core.Refusal{}, []core.ShownMessage{}
	if r.v.text("preflight") != "" || !r.v.flag("simuler") {
		covers := false
		if facts.mode.Send != core.SendNever { // a mode that forbids the reaction covers no commitment
			mandateForCommitment := facts.mode.CommitmentMandateID
			if mandateForCommitment == nil {
				mandateForCommitment = facts.mode.MandateID
			}
			var err error
			if covers, err = r.native.db.ActiveCommitmentMandate(ctx, mandateForCommitment); err != nil {
				return nil, nil, err
			}
		}
		preflightRefusals, err := r.verifyPreflight(ctx, facts.preflight, facts.message, facts.channel, seal, covers,
			nowISO(r.native))
		if err != nil {
			return nil, nil, err
		}
		refusals = append(refusals, preflightRefusals...)
	}
	now := nowISO(r.native)
	if facts.preflight != nil && core.PreflightStateAt(facts.preflight.Facts.State, facts.preflight.Facts.ExpiresAt, now) ==
		core.PreflightStateConfirmed {
		var movedRefusals []core.Refusal
		var err error
		moved, movedRefusals, err = r.checkMoved(ctx, conn, facts.preflight.Facts, facts.channel, facts.message,
			r.v.flag("simuler"), voieAuto)
		if err != nil {
			return nil, nil, err
		}
		refusals = append(refusals, movedRefusals...)
	}
	if sendID, err := r.native.db.ReactUncertainSend(ctx, mustIntRow(facts.message, "id")); err != nil {
		return nil, nil, err
	} else if sendID != nil {
		refusals = append(refusals, core.UncertainReactionRefusal(*sendID, tr))
	}
	return refusals, moved, nil
}

// answer shows the summary of a dry run, which writes nothing.
func (r *reactRun) answer(reaction string, remove bool, mode core.SendMode, refusals []core.Refusal,
	moved []core.ShownMessage, voieAuto bool) int {
	fields := r.summaryFields(mode, reaction, remove, refusals, moved, voieAuto)
	return succeed(r.native, r.internal, objectOf(fields...), r.warnings, r.wantJSON, r.stdout, r.stderr)
}

// summaryFields is the summary every reaction answers (`resume` of `cmd_reagir`), in Python's key order, before a
// reaction that went out adds its proof: authorized or not, simulated or real, the mode, the way, the reaction and
// its sense, every refusal, the explanation, the conversation, the pre-flight, and what moved since it opened.
func (r *reactRun) summaryFields(mode core.SendMode, reaction string, remove bool, refusals []core.Refusal,
	moved []core.ShownMessage, voieAuto bool) []core.Field {
	tr := r.native.rt.tr
	explanation := make([]core.Value, len(mode.Explanation))
	for i, line := range mode.Explanation {
		explanation[i] = core.StringValue(line)
	}
	refus := make([]core.Value, len(refusals))
	for i, refusal := range refusals {
		refus[i] = reactRefusalValue(refusal)
	}
	fields := []core.Field{
		fld("autorise", core.BoolValue(len(refusals) == 0)), //nolint:misspell // internal key, translated at the boundary
		fld("simule", core.BoolValue(r.v.flag("simuler"))),  //nolint:misspell // internal key, translated at the boundary
		fld("mode", core.StringValue(mode.Send)),
		fld("voie", core.StringValue(map[bool]string{true: "auto", false: "valide"}[voieAuto])), //nolint:misspell // internal key, translated at the boundary
		fld("reaction", core.StringValue(reaction)),
		fld("retirer", core.BoolValue(remove)),                   //nolint:misspell // internal key, translated at the boundary
		fld("refus", core.ListValue(refus)),                      //nolint:misspell // internal key, translated at the boundary
		fld("explication_mode", core.ListValue(explanation)),     //nolint:misspell // internal key, translated at the boundary
		fld("canal", core.StringValue(r.channelLabel())),         //nolint:misspell // internal key, translated at the boundary
		fld("preflight", core.StringValue(r.preflightLabel(tr))), //nolint:misspell // internal key, translated at the boundary
	}
	if len(moved) > 0 {
		fields = append(fields, fld("discussion_a_bouge", reactMovedValue(moved))) //nolint:misspell // internal key, translated at the boundary
	}
	return fields
}

// reactMembers reads who is in the conversation and who is meant to be (`membres_du_chat`): the members read again at
// the source, the expected ones the guard or a confirmed pre-flight names, and the owner's own mail among the expected.
// A guard written by name is replaced by the account it designates, as the send does. A connector failure is a
// warning and nobody is seen; any other failure stops the command.
func (r *reactRun) reactMembers(ctx context.Context, conn core.ConnectorRead, channel map[string]any, target string,
	guardExpected, confirmed []string) (seen, expected []string, err error) {
	tr := r.native.rt.tr
	oneToOne := rowStringOf(channel, "type") == core.ChannelTypeChat1a1 || rowStringOf(channel, "type") == core.ChannelNotes
	if rowStringOf(channel, "type") == core.ChannelTypeGroupChat && len(guardExpected) == 0 {
		expected = membersOrNil(confirmed) // a group without a guard expects the members its pre-flight confirmed
	} else {
		expected = guardExpected
	}
	if target != core.TargetGroup && (target != core.TargetChat || !oneToOne) {
		return nil, expected, nil
	}
	owner, ownerErr := conn.Owner(ctx)
	mail := ""
	if ownerErr == nil {
		mail = owner.Mail
	}
	if rowStringOf(channel, "type") == core.ChannelNotes && notesRef(rowStringOf(channel, "ref_externe")) && mail != "" {
		// the notes chat is alone by construction: the exact identifier stands for its members
		return []string{mail}, expected, nil
	}
	read, readErr := conn.ChatMembers(ctx, refOf(channel))
	if readErr != nil {
		var external *core.ConnectorError
		if !errors.As(readErr, &external) {
			return nil, nil, readErr // not a connector failure: the command stops on it, as Python's propagates
		}
		r.warnings = append(r.warnings, tr.T("msg.services_envoi.chat_members_not_reread",
			core.StringParam("erreur", external.Error())))
	} else {
		seen = core.MemberLabels(read)
		if core.AnyGuardByName(expected) {
			known, knownErr := r.native.db.ReactKnownNoAddressMembers(ctx, mustIntRow(channel, "id"))
			if knownErr != nil {
				return nil, nil, knownErr
			}
			expected = core.GuardsByAccount(expected, read, known)
		}
	}
	// the owner is part of the expected composition even when the members could not be read again
	if expected != nil && mail != "" && !slices.Contains(expected, mail) {
		expected = append(slices.Clone(expected), mail)
	}
	return seen, expected, nil
}

// loadPreflight reads the pre-flight the reaction names, once (`charger`): a group without a guard reads its confirmed
// members from it, and its use is checked against the same row.
func (r *reactRun) loadPreflight(ctx context.Context, needed bool) (*store.ReactPreflight, error) {
	if !needed && r.v.text("preflight") == "" && r.v.flag("simuler") {
		return nil, nil
	}
	preflight, found, err := r.native.db.ReactPreflightOf(ctx, r.v.text("preflight"))
	if err != nil || !found {
		return nil, err
	}
	return &preflight, nil
}

// verifyPreflight checks the pre-flight of the reaction against what leaves (`verifier`).
func (r *reactRun) verifyPreflight(ctx context.Context, preflight *store.ReactPreflight, message, channel map[string]any,
	seal string, commitmentMandate bool, now string) ([]core.Refusal, error) {
	tr := r.native.rt.tr
	if preflight == nil {
		return []core.Refusal{{Code: core.CodePreflightMissing, Reason: tr.M("preflight.absent"), Rule: "pre-flight"}}, nil
	}
	recipientIDs, err := r.native.db.ReactInterlocutorIDs(ctx, message, channel)
	if err != nil {
		return nil, err
	}
	ownerIDs, err := r.native.db.ReactOwnerIDs(ctx)
	if err != nil {
		return nil, err
	}
	memberSeal := ""
	if r.seenMembers != nil {
		memberSeal = core.SealMembers(r.seenMembers)
	}
	messageID := mustIntRow(message, "id")
	return core.EvaluatePreflightUse(&preflight.Sealed, core.PreflightUse{
		Action: core.PreflightActionReaction, ChannelID: mustIntRow(channel, "id"),
		MessageID: &messageID, TextSeal: seal, RecipientIDs: recipientIDs, OwnerIDs: ownerIDs,
		MemberSeal: memberSeal, CommitmentMandate: commitmentMandate, Now: now}, tr), nil
}

// rereadChat reads the conversation again at the source (`relire_discussion`, the chat half): the messages of others
// and of the owner since the pre-flight was opened, and — for a reaction that answers a message — the owner's replies
// after that message, the base counting even when the source did not answer.
func (r *reactRun) rereadChat(ctx context.Context, conn core.ConnectorRead, facts store.PreflightFacts,
	channel, message map[string]any, voieAuto bool) (core.RereadSplit, []core.RereadMessage, string, error) {
	split, state := core.RereadSplit{}, core.RereadNotNeeded
	var ownerReplies []core.RereadMessage
	ctype := rowStringOf(channel, "type")
	if ctype != core.ChannelTypeChat1a1 && ctype != core.ChannelTypeGroupChat {
		return split, nil, state, nil
	}
	since, err := core.RereadSince(facts.CreatedAt)
	if err != nil {
		return split, nil, state, err
	}
	replyAfter := ""
	if voieAuto {
		replyAfter = rowStringOf(message, "recu_le")
		if replyAfter != "" && (since == "" || replyAfter < since) { // read from the earlier bound
			since = replyAfter
		}
	}
	request := store.RereadRequest{Ref: refOf(channel), Since: since, OpenedAt: facts.CreatedAt,
		Seen: store.ParseShownRefs(facts.SeenMessages)}
	read, readErr := store.ReadChatSource(ctx, conn, request)
	if readErr != nil {
		r.warnings = append(r.warnings, r.native.rt.tr.T("msg.services_preflight.reread_failed",
			core.StringParam("erreur", rereadFailureText(readErr))))
		if !voieAuto {
			return split, nil, core.RereadFailed, nil //nolint:nilerr // a failed reread is a warning, the checks decide
		}
		// the base still answers for the owner's replies when the source did not answer
		var err error
		ownerReplies, err = r.ownerReplies(ctx, channel, message, nil)
		return split, ownerReplies, core.RereadFailed, err
	}
	if split, err = r.native.db.SplitRereadMessages(ctx, read, request); err != nil {
		return split, nil, state, err
	}
	if !voieAuto {
		return split, nil, core.RereadDone, nil
	}
	// the owner's replies are weighed even when the source did not answer: the base counts alone then
	ownerReplies, err = r.ownerReplies(ctx, channel, message, read)
	return split, ownerReplies, core.RereadDone, err
}

// checkMoved rereads the discussion since the pre-flight was opened (`controle_bouge`): the messages that arrived are
// shown, and a real reaction is refused until the pre-flight is confirmed again; a dry-run reports and asks nothing.
func (r *reactRun) checkMoved(ctx context.Context, conn core.ConnectorRead, facts store.PreflightFacts,
	channel, message map[string]any, simulated, voieAuto bool) ([]core.ShownMessage, []core.Refusal, error) {
	split, ownerReplies, state, err := r.rereadChat(ctx, conn, facts, channel, message, voieAuto)
	if err != nil {
		return nil, nil, err
	}
	local, localActive, err := r.localActivity(ctx, facts, channel, refsOf(append(slices.Clone(split.New), split.Owner...)))
	if err != nil {
		return nil, nil, err
	}
	newMessages := append(slices.Clone(split.New), local...)
	storedMode, _ := core.ParsePreflightMode(facts.Mode)
	outcome := core.EvaluateMoved(core.MovedCheck{Reread: state, Automatic: voieAuto,
		AutoMode:      storedMode.Send == core.SendAuto,
		Simulated:     simulated,
		ToReconfirm:   facts.ToReconfirm,
		Unchecked:     state == core.RereadNotNeeded && !localActive,
		NewMessages:   newMessages,
		OwnerMessages: split.Owner,
		OwnerReplies:  ownerReplies,
	}, r.native.rt.loc, r.native.rt.tr)
	if outcome.Decision == core.MovedShow && !simulated {
		noted := make([]string, 0, len(newMessages))
		for _, m := range newMessages {
			if m.Ref != "" {
				noted = append(noted, m.Ref)
			}
		}
		if err := r.native.db.NoteShown(ctx, facts.ID, store.ParseShownRefs(facts.SeenMessages), noted,
			nowISO(r.native)); err != nil {
			return nil, nil, err
		}
	}
	return outcome.Shown, outcome.Refusals, nil
}

// localActivity reads the local database again (the local reading of `controle_bouge`), with the freshness of the
// collection. localActive says whether anything local could be checked.
func (r *reactRun) localActivity(ctx context.Context, facts store.PreflightFacts, channel map[string]any,
	shown []string) ([]core.RereadMessage, bool, error) {
	if slices.Contains(core.ActivityExcludedChannelTypes, rowStringOf(channel, "type")) {
		return nil, false, nil
	}
	tr := r.native.rt.tr
	warning, err := collectionFreshnessWarning(ctx, r.native)
	if err != nil {
		return nil, false, err
	}
	if warning != "" {
		r.warnings = append(r.warnings, warning)
	}
	targets, err := r.native.db.PreflightActivityTargets(ctx, facts)
	if err != nil {
		return nil, false, err
	}
	var maxOpenID *int64
	if stored, _, ok := core.ParseConfirmContext(facts.Context); ok {
		if value, found := stored.Get("activite_max_message_id"); found && value.Kind == core.ValueInt { //nolint:misspell // key stored by Python
			maxOpenID = &value.Int
		}
	}
	found, err := r.native.db.LocalActivity(ctx, store.LocalActivityRequest{
		Channel: store.PreflightChannel{ID: mustIntRow(channel, "id"), Type: rowStringOf(channel, "type"),
			Ref: refOf(channel)}, Targets: targets, OpenedAt: facts.CreatedAt, MaxOpenID: maxOpenID,
		Seen: append(store.ParseShownRefs(facts.SeenMessages), shown...), Translator: tr})
	if err != nil {
		return nil, false, err
	}
	return core.RereadFromActivity(found, tr.Prog), true, nil
}

// autoSuspended reads the kill switch (`auto_suspendu`).
func (r *reactRun) autoSuspended(ctx context.Context) (bool, error) {
	value, _, err := r.native.db.Setting(ctx, "auto_suspendu") //nolint:misspell // setting name shared with Python
	return value == "1", err
}

// channelLabel is the conversation as the summary names it: its title, else its external reference.
func (r *reactRun) channelLabel() string {
	if title := rowStringOf(r.channel, "titre"); title != "" {
		return title
	}
	return refOf(r.channel)
}

// preflightLabel is the pre-flight the summary names, or the sentence that says a real reaction needs one.
func (r *reactRun) preflightLabel(tr *core.Translator) string {
	if reference := r.v.text("preflight"); reference != "" {
		return reference
	}
	return tr.M("msg.services_reaction.preflight_absent")
}

// ownerReplies is the owner messages after the one an automatic reaction answers (`reponses_du_titulaire`): those
// read again at the source and those already in the base, each once, the ones the application wrote left out.
func (r *reactRun) ownerReplies(ctx context.Context, channel, message map[string]any,
	read []core.RereadMessage) ([]core.RereadMessage, error) {
	replyAfter := rowStringOf(message, "recu_le")
	stored, err := r.native.db.ReactOwnerMessagesSince(ctx, mustIntRow(channel, "id"), replyAfter)
	if err != nil {
		return nil, err
	}
	seenRefs := map[string]bool{}
	for _, m := range read {
		if m.Ref != "" {
			seenRefs[m.Ref] = true
		}
	}
	tous := slices.Clone(read)
	for _, m := range stored {
		if !seenRefs[m.Ref] {
			tous = append(tous, m)
		}
	}
	refs := make([]string, 0, len(tous))
	for _, m := range tous {
		if m.Ref != "" {
			refs = append(refs, m.Ref)
		}
	}
	agent, err := r.native.db.AgentMessageRefs(ctx, refs)
	if err != nil {
		return nil, err
	}
	return core.OwnerMessagesSince(tous, replyAfter, agent), nil
}
