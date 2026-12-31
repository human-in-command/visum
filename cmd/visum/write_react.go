// Every guard of `react` runs before the reaction is written, once; --dry-run writes nothing.
// A source no shipped connector can validate the reaction name of is refused before anything is read.

//nolint:misspell // the internal command and dest names are French, byte for byte
package main

import (
	"context"
	"errors"
	"io"
	"slices"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func reactDecl() verbDecl {
	return verbDecl{
		internal: "reagir", //nolint:misspell // internal command name, shared with Python
		decl: commandDecl{
			options: []optDecl{
				{flag: "--message", dest: "message", kind: optInt, required: true, help: "arg.reagir.message"}, //nolint:misspell // internal dest name
				{flag: "--reaction", dest: "reaction", kind: optText, required: true, help: "arg.reaction"},
				{flag: "--remove", dest: "retirer", kind: optFlag, help: "arg.retirer"},               //nolint:misspell // internal dest name
				{flag: "--approval", dest: "parole", kind: optText, help: "arg.reagir.parole"},        //nolint:misspell // internal dest name
				{flag: "--preflight", dest: "preflight", kind: optText, help: "arg.reagir.preflight"}, //nolint:misspell // internal dest name
				{flag: "--dry-run", dest: "simuler", kind: optFlag, help: "arg.simuler"},              //nolint:misspell // internal dest name
			},
		},
		native: reactVerb,
	}
}

type reactRun struct {
	native   nativeRead
	v        *leafValues
	internal string
	wantJSON bool
	stdout   io.Writer
	stderr   io.Writer
	warnings []string

	activeSystem string // the system of the connector of the message, subject of the write authorization
	approvalID   *int64 // the owner's given approval, recorded for a real reaction (nil in a dry run)
	channel      map[string]any
	seenMembers  []string // who was read again at the source, for the member seal of the pre-flight check
}

func (r *reactRun) fail(err error) int {
	return writeAppFailure(r.native, r.internal, err, r.wantJSON, r.stdout, r.stderr)
}

func (r *reactRun) failStore(err error) int {
	return failUsage(r.native, r.internal, err.Error(), r.wantJSON, r.stdout, r.stderr)
}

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

// done says the answer is already written.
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
	if err := r.sealedGate(ctx, mustIntRow(channel, "id")); err != nil {
		return reactFacts{}, r.fail(err), true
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
	var declared *int64
	if preflight != nil {
		declared = preflight.Facts.TopicID
	}
	mode, err := r.native.db.ReactModeFor(ctx, message, channel, declared, defaultMarkOf(r.native), nowISO(r.native), tr)
	if err != nil {
		return reactFacts{}, r.failStore(err), true
	}
	if preflight != nil {
		mode = core.HeldByPreflight(mode, preflight.Facts.Mode)
	}
	mandate, err := r.native.db.MandateEvidenceOf(ctx, mode.MandateID)
	if err != nil {
		return reactFacts{}, r.failStore(err), true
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
	// A refused approval does not stop the command: its first refusal stands in the answer of the
	// send guardrail in place of a missing approval, so that it is never doubled.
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
	// the guardrail answers the gate's first refusal first: the gate's refusals stay ahead of it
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

// The decision refusals arrive assembled, to keep the order of the refusals.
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

func (r *reactRun) answer(reaction string, remove bool, mode core.SendMode, refusals []core.Refusal,
	moved []core.ShownMessage, voieAuto bool) int {
	fields := r.summaryFields(mode, reaction, remove, refusals, moved, voieAuto)
	return succeed(r.native, r.internal, objectOf(fields...), r.warnings, r.wantJSON, r.stdout, r.stderr)
}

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

// A connector failure is a warning and nobody is seen; any other failure stops the command.
// A guard written by name is replaced by the account it designates, as the send does.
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
			return nil, nil, readErr // not a connector failure: the command stops on it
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

// The pre-flight is read once: the expected members and the check of its use come from the same row.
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
	reserved, err := r.native.db.ReservedTopics(ctx, preflight.Sealed.ID, &messageID)
	if err != nil {
		return nil, err
	}
	return core.EvaluatePreflightUse(&preflight.Sealed, core.PreflightUse{
		Action: core.PreflightActionReaction, ChannelID: mustIntRow(channel, "id"), Reserved: reserved,
		MessageID: &messageID, TextSeal: seal, RecipientIDs: recipientIDs, OwnerIDs: ownerIDs,
		MemberSeal: memberSeal, CommitmentMandate: commitmentMandate, Now: now}, tr), nil
}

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
		if replyAfter != "" && (since == "" || replyAfter < since) {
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

// New messages since the pre-flight was opened refuse a real reaction until it is confirmed again;
// a dry run reports them and asks nothing.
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

func (r *reactRun) autoSuspended(ctx context.Context) (bool, error) {
	return r.native.db.AutoSuspended(ctx)
}

func (r *reactRun) channelLabel() string {
	if title := rowStringOf(r.channel, "titre"); title != "" {
		return title
	}
	return refOf(r.channel)
}

func (r *reactRun) preflightLabel(tr *core.Translator) string {
	if reference := r.v.text("preflight"); reference != "" {
		return reference
	}
	return tr.M("msg.services_reaction.preflight_absent")
}

// The owner's replies leave out the messages the application wrote.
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
