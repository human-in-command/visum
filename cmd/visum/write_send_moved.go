// A source that cannot be read is a warning, and refuses an automatic send.

//nolint:misspell // the internal keys are French, byte for byte
package main

import (
	"context"
	"slices"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

type sendMoved struct {
	refusals []core.Refusal
	report   []core.Value
}

type sendReread struct {
	state   string
	detail  string
	split   core.RereadSplit
	replies []core.RereadMessage
}

func (s sendReread) shownRefs() []string {
	refs := []string{}
	for _, list := range [][]core.RereadMessage{s.split.New, s.split.Owner, s.replies} {
		for _, m := range list {
			if m.Ref != "" {
				refs = append(refs, m.Ref)
			}
		}
	}
	return refs
}

// answerTo is "" for a send the owner agreed to.
func (r *sendRun) rereadSend(ctx context.Context, since, answerTo string) (sendReread, error) {
	channel := r.source.Channel
	if channel.Ref == core.NewMailChannelRef || core.IsNewChatRef(channel.Ref) ||
		(channel.Type != core.ChannelTypeChat1a1 && channel.Type != core.ChannelTypeGroupChat &&
			channel.Type != core.ChannelMail) {
		return sendReread{state: core.RereadNotNeeded}, nil
	}
	// what is sealed is never read again, at the source either (#914)
	if sealed, err := r.native.db.ChannelTargetSealed(ctx, channel.ID); err != nil || sealed {
		return sendReread{state: core.RereadNotNeeded}, err
	}
	after, err := core.RereadSince(since)
	if err != nil {
		return sendReread{}, err
	}
	bound := after
	if answerTo != "" {
		bound = core.EarlierInstant(after, answerTo)
	}
	tr := r.native.rt.tr
	request := store.RereadRequest{Ref: channel.Ref, Since: bound, OpenedAt: since,
		Seen: store.ParseShownRefs(r.declared.SeenMessages)}
	var read []core.RereadMessage
	var readErr error
	if channel.Type == core.ChannelMail {
		var supported bool
		read, supported, readErr = store.ReadConversationSource(ctx, r.reader, request)
		if !supported {
			out := sendReread{state: core.RereadFailed, detail: tr.T("msg.services_preflight.reread_unsupported")}
			out.replies, err = r.ownerReplies(ctx, nil, answerTo)
			return out, err
		}
	} else {
		read, readErr = store.ReadChatSource(ctx, r.reader, request)
	}
	if readErr != nil {
		out := sendReread{state: core.RereadFailed, detail: tr.T("msg.services_preflight.reread_failed",
			core.StringParam("erreur", rereadFailureText(readErr)))}
		out.replies, err = r.ownerReplies(ctx, nil, answerTo)
		return out, err
	}
	out := sendReread{state: core.RereadDone}
	refs := messageRefs(read)
	known, err := r.native.db.KnownMessageTimes(ctx, refs)
	if err != nil {
		return sendReread{}, err
	}
	agent, err := r.native.db.AgentMessageRefs(ctx, refs)
	if err != nil {
		return sendReread{}, err
	}
	out.split = core.RereadSplit{
		New:   core.SplitReread(read, after, since, request.Seen, known, agent).New,
		Owner: core.OwnerMessagesSince(read, r.declared.CreatedAt, agent),
	}
	out.replies, err = r.ownerReplies(ctx, read, answerTo)
	return out, err
}

func messageRefs(messages []core.RereadMessage) []string {
	refs := make([]string, 0, len(messages))
	for _, m := range messages {
		if m.Ref != "" {
			refs = append(refs, m.Ref)
		}
	}
	return refs
}

func (r *sendRun) ownerReplies(ctx context.Context, read []core.RereadMessage, answerTo string) ([]core.RereadMessage, error) {
	if answerTo == "" {
		return nil, nil
	}
	stored, err := r.native.db.OwnerMessagesFrom(ctx, r.source.Channel.ID, answerTo)
	if err != nil {
		return nil, err
	}
	all := slices.Clone(read)
	readRefs := messageRefs(read)
	for _, m := range stored {
		if !slices.Contains(readRefs, m.Ref) {
			all = append(all, m)
		}
	}
	agent, err := r.native.db.AgentMessageRefs(ctx, messageRefs(all))
	if err != nil {
		return nil, err
	}
	return core.OwnerMessagesSince(all, answerTo, agent), nil
}

func (r *sendRun) localSendActivity(ctx context.Context, shown []string) ([]core.ActivityCandidate, bool, error) {
	if r.declared.Action == core.PreflightActionAgenda ||
		slices.Contains(core.ActivityExcludedChannelTypes, r.source.Channel.Type) {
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
	targets, err := r.native.db.PreflightActivityTargets(ctx, *r.declared)
	if err != nil {
		return nil, false, err
	}
	stored, _, _ := core.ParseConfirmContext(r.declared.Context)
	var maxOpenID *int64
	if value, ok := stored.Get("activite_max_message_id"); ok && value.Kind == core.ValueInt {
		maxOpenID = &value.Int
	}
	seen := append(store.ParseShownRefs(r.declared.SeenMessages), shown...)
	found, err := r.native.db.LocalActivity(ctx, store.LocalActivityRequest{Channel: r.source.Channel,
		Targets: targets, OpenedAt: r.declared.CreatedAt, MaxOpenID: maxOpenID, Seen: seen, Translator: tr})
	return found, true, err
}

// The messages shown are noted on a real send only, before its refusal: the next confirmation passes.
func (r *sendRun) checkMoved(ctx context.Context, c *sendCheck) (*sendMoved, error) {
	var proposalCreated *string
	if r.target.Proposal != nil {
		created := cmdRowString(r.target.Proposal, "cree_le")
		proposalCreated = &created
	}
	since := core.SendMovedSince(proposalCreated, r.declared.CreatedAt)
	answerTo, automatic := "", false
	if c.autoWay && !core.ProposalValidated(c.proposal, c.approval, r.verify) {
		// a first message answers no message: it is automatic all the same (`auto=sans_accord`)
		answerTo = cmdRowString(r.target.Message, "recu_le")
		automatic = answerTo != "" || r.first != nil
	}
	reread, err := r.rereadSend(ctx, since, answerTo)
	if err != nil {
		return nil, err
	}
	if reread.detail != "" {
		r.warnings = append(r.warnings, reread.detail)
	}
	local, localActive, err := r.localSendActivity(ctx, reread.shownRefs())
	if err != nil {
		return nil, err
	}
	tr := r.native.rt.tr
	localShown := core.RereadFromActivity(local, tr.Prog)
	mode, _ := core.ParsePreflightMode(r.declared.Mode)
	outcome := core.EvaluateMoved(core.MovedCheck{Reread: reread.state, RereadDetail: reread.detail,
		Automatic: automatic, AutoMode: mode.Send == core.SendAuto, Simulated: r.simulated,
		ToReconfirm: r.declared.ToReconfirm, Unchecked: reread.state == core.RereadNotNeeded && !localActive,
		NewMessages: append(slices.Clone(reread.split.New), localShown...), OwnerMessages: reread.split.Owner,
		OwnerReplies: reread.replies}, r.native.rt.loc, tr)
	if outcome.Decision == core.MovedShow {
		noted := messageRefs(append(slices.Clone(reread.split.New), localShown...))
		if err := r.native.db.NoteShown(ctx, r.declared.ID, store.ParseShownRefs(r.declared.SeenMessages), noted,
			nowISO(r.native)); err != nil {
			return nil, err
		}
	}
	owner := reread.split.Owner
	if len(reread.replies) > 0 {
		owner = reread.replies
	}
	return &sendMoved{refusals: outcome.Refusals,
		report: core.SendMovedReport(reread.split.New, local, owner, r.native.rt.loc, tr)}, nil
}
