// The first message of the native `send` (ported from `envoyer` of `assistant/services_chat.py`): `--person`, or a
// proposal without an original message. It goes through the same guardrails as a reply, with the people it goes to in
// place of a message. Go sends it to a conversation that exists; a real send that would create the conversation, and
// a dry run whose connector plans its own calls, are handed to Python before anything is reserved.

//nolint:misspell // the internal keys and stored values are French, byte for byte
package main

import (
	"context"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// firstSend is a first message: the people it goes to, and the conversation not created yet when it is one, with
// what its creation would take (the person's account, the group's, the group a previous attempt already created).
type firstSend struct {
	people       []store.PreflightPersonRow
	ids          []int64
	names        string
	pseudo       bool
	group        bool
	pairTarget   *core.ChatTarget
	groupTargets *core.GroupTargets
	createdRef   string
}

// newFirstSend is the first message to these people in this conversation.
func newFirstSend(channel map[string]any, people []store.PreflightPersonRow) *firstSend {
	f := &firstSend{people: people, ids: make([]int64, len(people))}
	names := make([]string, len(people))
	for i, p := range people {
		f.ids[i], names[i] = p.ID, p.Name
	}
	f.names = strings.Join(names, ", ")
	ref := cmdRowString(channel, "ref_externe")
	_, f.group = core.PeopleOfNewGroupRef(ref)
	f.pseudo = core.IsNewChatRef(ref)
	return f
}

// readPersonTarget reads `send --person`: the conversation `propose --person` would choose, and the text given.
func (r *sendRun) readPersonTarget(ctx context.Context) (int, bool) {
	tr := r.native.rt.tr
	entries, allAccounts, defSys, readable, err := loadChatAccounts(ctx, r.native)
	if err != nil {
		return r.failUsage(err.Error()), true
	}
	if !readable {
		return r.python(), true
	}
	chat, err := resolvePersonChat(ctx, r.native, r.v, entries, allAccounts, defSys)
	if err != nil {
		return r.fail(err), true
	}
	raw, err := readMailTextArg(r.v, tr)
	if err != nil {
		return r.fail(err), true
	}
	r.target.Channel = chat.target.Channel
	r.first = newFirstSend(chat.target.Channel, chat.people)
	return r.firstText(raw)
}

// readProposalFirst reads a proposal without an original message: its conversation, the people of it, and the text
// the owner validated.
func (r *sendRun) readProposalFirst(ctx context.Context, proposal map[string]any) (int, bool) {
	tr := r.native.rt.tr
	if r.v.text("texte") != "" {
		return r.failUsage(tr.T("msg.services_chat.text_only_with_person")), true
	}
	proposalID := cmdMustInt(proposal, "id")
	var channel map[string]any
	if channelID := intField(proposal, "canal_id"); channelID != nil {
		var err error
		if channel, err = r.native.db.ChannelRowByID(ctx, *channelID); err != nil {
			return r.failUsage(err.Error()), true
		}
	}
	if channel == nil {
		return r.failUsage(tr.T("msg.services_chat.proposal_without_channel",
			core.IntParam("proposition", proposalID))), true
	}
	people, err := r.native.db.FirstSendPeopleOf(ctx, channel, tr)
	if err != nil {
		return r.fail(err), true
	}
	r.target.Proposal, r.target.Channel = proposal, channel
	r.first = newFirstSend(channel, people)
	if r.v.has("personne") {
		var refs []string
		for _, raw := range r.v.all("personne") {
			if strings.TrimSpace(raw) != "" {
				refs = append(refs, raw)
			}
		}
		given, err := resolveChatRecipients(ctx, r.native.db, refs, tr)
		if err != nil {
			return r.fail(err), true
		}
		if !samePeople(given, r.first.ids) {
			return r.failUsage(tr.T("msg.services_chat.person_mismatch", core.IntParam("proposition", proposalID),
				core.StringParam("noms", r.first.names))), true
		}
	}
	if r.target.Answer, r.target.Approval, err = r.native.db.SendAnswerOf(ctx, proposalID); err != nil {
		return r.failUsage(err.Error()), true
	}
	raw := cmdRowString(r.target.Answer, "texte_final")
	if raw == "" {
		raw = cmdRowString(proposal, "texte")
	}
	return r.firstText(raw)
}

// samePeople says whether the people given are the people of the conversation, in any order.
func samePeople(given []store.PreflightPersonRow, ids []int64) bool {
	set := map[int64]bool{}
	for _, p := range given {
		set[p.ID] = true
	}
	if len(set) != len(ids) {
		return false
	}
	for _, id := range ids {
		if !set[id] {
			return false
		}
	}
	return true
}

// firstText keeps the text of a first message, refused when empty, and checks its inline markers.
func (r *sendRun) firstText(raw string) (int, bool) {
	tr := r.native.rt.tr
	text := core.RegisterNoteText(raw)
	if text == nil {
		return r.failUsage(tr.T("msg.services_chat.empty_text")), true
	}
	r.text = *text
	if _, err := core.CheckInlineMarkers(r.text, r.v.all("inline"), tr); err != nil {
		return r.fail(err), true
	}
	if r.first.pseudo && !r.simulated {
		return r.python(), true // the conversation is created at the send: Python's whole, before any reservation
	}
	return 0, false
}

// firstHandOver says whether Python answers the dry run of a conversation of two not created yet: a messaging
// connector plans its own calls (`appels_prevus` of the connector).
func (r *sendRun) firstHandOver(source messageSource) bool {
	if r.first == nil || !r.first.pseudo || r.first.group {
		return false
	}
	meta, _ := chatMetaFor(source.Provider)
	return meta.prefix != ""
}

// readCreation reads what the creation of a conversation not created yet would take (`_cible_pour_connecteur`,
// `cibles_groupe`, `chat_cree_sans_message`).
func (r *sendRun) readCreation(ctx context.Context) error {
	f := r.first
	if !f.pseudo {
		return nil
	}
	tr := r.native.rt.tr
	if f.group {
		targets, err := groupTargetsOf(ctx, r.native.db, f.people, tr)
		if err != nil {
			return err
		}
		f.groupTargets = &targets
		f.createdRef, err = r.native.db.CreatedGroupChatRef(ctx, cmdMustInt(r.target.Channel, "id"),
			cmdRowString(r.target.Channel, "systeme"))
		return err
	}
	idents, err := r.native.db.PersonIdentitiesOf(ctx, f.ids[0])
	if err != nil {
		return err
	}
	meta, _ := chatMetaFor(r.source.Provider)
	target := targetForConnector(idents, meta, r.native.conf.Opt("general", "default_country_code"), tr)
	f.pairTarget = &target
	return nil
}

// firstRefusals are the refusals proper to a first message: a conversation that cannot be created, and a send of the
// conversation whose outcome is still uncertain.
func (r *sendRun) firstRefusals(c *sendCheck) []core.Refusal {
	checks := core.FirstSendChecks{PairTarget: r.first.pairTarget, UncertainSend: c.facts.UncertainSend}
	if r.first.groupTargets != nil {
		checks.GroupRefusals = r.first.groupTargets.Refusals
	}
	return core.FirstSendRefusals(checks, r.native.rt.tr)
}

// firstOwnersIgnored are the owners the pre-flight of a first message leaves out: those who are not among its people.
func (r *sendRun) firstOwnersIgnored(owners []int64) []int64 {
	out := []int64{}
	for _, id := range owners {
		if !slices.Contains(r.first.ids, id) {
			out = append(out, id)
		}
	}
	return out
}

// sealedTitle is the title of the group the pre-flight declared (`contexte.nouveau_chat.titre_discussion`), "" without.
func (r *sendRun) sealedTitle() string {
	if r.declared == nil || !r.first.group {
		return ""
	}
	stored, _, _ := core.ParseConfirmContext(r.declared.Context)
	block, ok := stored.Get("nouveau_chat")
	if !ok || block.Kind != core.ValueObject {
		return ""
	}
	title, ok := block.Object.Get("titre_discussion")
	if !ok || title.Kind != core.ValueString {
		return ""
	}
	return title.Text
}

// creation is the conversation the dry run would create (`creation_du_chat`), nil for one that exists.
func (r *sendRun) creation() *core.Value {
	f := r.first
	if !f.pseudo {
		return nil
	}
	tr := r.native.rt.tr
	channelID := cmdMustInt(r.target.Channel, "id")
	ref := cmdRowString(r.target.Channel, "ref_externe")
	var block core.Value
	if f.group {
		title := r.sealedTitle()
		render := core.NewChatGroupRender(&channelID, title, *f.groupTargets, nil, f.createdRef, tr)
		if r.declared == nil {
			render.Object.Set("titre_discussion", core.StringValue(tr.T("msg.services_chat.title_see_preflight")))
		}
		block = core.WithCalls(render, core.PlannedGroupCalls(*f.groupTargets, ref, title, f.createdRef, tr))
	} else {
		render := core.NewChatPairRender(f.people[0].Name, false, &channelID, nil, f.pairTarget, tr)
		block = core.WithCalls(render, core.PlannedPairCalls(*f.pairTarget, ref, tr))
	}
	return &block
}

// firstSummaryOf is what the dry run of a first message reports, which a real send completes.
func (r *sendRun) firstSummaryOf(c *sendCheck) core.FirstSendSummary {
	caps := r.connector.Capabilities()
	s := core.FirstSendSummary{Mode: c.mode, DefaultMark: c.defaultMark, AutoWay: c.autoWay, Simulated: r.simulated,
		TargetKind: c.target, MarkedText: c.markedText, Refusals: c.refusals, People: r.first.names,
		Channel: r.channelName(), NewChat: r.first.pseudo, Preflight: r.v.text("preflight"),
		Plain: caps.PlainTextOnly, Limit: caps.MaxTextRunes, HTML: c.html, Images: c.images, Creation: r.creation()}
	if c.moved != nil {
		s.Moved = c.moved.report
	}
	return s
}
