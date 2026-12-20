// The native `propose` for a received message, store side (ported from `cmd_proposer`, `rafale_de`, `_mode` and the
// reads around them in `assistant/services_envoi.py`): the message a proposal answers with the burst it belongs to, the
// facts the guardrails read, the one write (the proposal and the status of the messages it covers), and what the answer
// shows after the write (the card, the block to know, the activity of the other conversations).

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// proposedStatus is the stored status of a message whose answer waits for the owner.
const proposedStatus = "propose"

// burstScanLimit is how many messages of the conversation the burst is looked for in.
const burstScanLimit = 200

// ProposeTarget is the message a proposal answers, the conversation it is in and the earlier messages of its burst.
type ProposeTarget struct {
	Message     map[string]any
	Channel     map[string]any
	Precedents  []map[string]any
	RequestedID int64
}

// Retargeted says the burst moved the proposal to a later message than the one asked.
func (t ProposeTarget) Retargeted() bool { return mustInt(t.Message, "id") != t.RequestedID }

// Covered are the messages the proposal covers: the earlier ones of the burst, then the target.
func (t ProposeTarget) Covered() []map[string]any {
	return append(slices.Clone(t.Precedents), t.Message)
}

// ProposeMessage reads the message of a proposal and its conversation (`_message`). An unknown one is ErrMessageNotFound.
func (d *DB) ProposeMessage(ctx context.Context, messageID int64) (message, channel map[string]any, err error) {
	err = d.readConn(ctx, func(c *sql.Conn) error {
		if message, err = oneRow(ctx, c, "SELECT * FROM message WHERE id=?", messageID); err != nil {
			return err
		}
		if message == nil {
			return fmt.Errorf("%w: #%d", ErrMessageNotFound, messageID)
		}
		if channel, err = oneRow(ctx, c, "SELECT * FROM canal WHERE id=?", mustInt(message, "canal_id")); err != nil {
			return err
		}
		if channel == nil {
			return fmt.Errorf("%w: channel #%d of message #%d", ErrRowNotFound, mustInt(message, "canal_id"), messageID)
		}
		return nil
	})
	return message, channel, err
}

// ProposeTargetOf finds the message a proposal answers (`rafale_de`): the last message of the burst of the same person
// in the conversation, or exactly the one asked. The earlier messages of the burst that are still open come with it.
func (d *DB) ProposeTargetOf(ctx context.Context, message, channel map[string]any, exact bool) (ProposeTarget, error) {
	target := ProposeTarget{Message: message, Channel: channel, RequestedID: mustInt(message, "id")}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		metas, statusOf, err := burstScan(ctx, c, mustInt(channel, "id"))
		if err != nil {
			return err
		}
		targetID, precedentIDs, err := core.ProposalTarget(target.RequestedID, metas, exact)
		if err != nil {
			return err
		}
		if targetID != target.RequestedID {
			if target.Message, err = messageRow(ctx, c, targetID); err != nil {
				return err
			}
		}
		for _, id := range precedentIDs {
			if targetID == target.RequestedID && !openStatus(statusOf[id]) {
				continue
			}
			row, err := messageRow(ctx, c, id)
			if err != nil {
				return err
			}
			target.Precedents = append(target.Precedents, row)
		}
		return nil
	})
	return target, err
}

// burstScan reads the last messages of a conversation as the burst rule sees them, and the status of each.
func burstScan(ctx context.Context, c *sql.Conn, channelID int64) ([]core.TriageMessage, map[int64]string, error) {
	rows, err := rowMap(ctx, c, "SELECT id, recu_le, emetteur, de_titulaire, statut, auteur_personne_id FROM message "+
		"WHERE canal_id=? ORDER BY recu_le DESC, id DESC LIMIT ?", channelID, burstScanLimit)
	if err != nil {
		return nil, nil, err
	}
	metas := make([]core.TriageMessage, len(rows))
	statusOf := map[int64]string{}
	for i, row := range rows {
		sender := textPtr(row, "emetteur")
		metas[i] = core.TriageMessage{ID: mustInt(row, "id"), Status: rowString(row, "statut"),
			ReceivedAt: rowString(row, "recu_le"), HasSender: sender != nil, FromOwner: mustInt(row, "de_titulaire") != 0,
			AuthorPersonID: intPtr(row, "auteur_personne_id")}
		if sender != nil {
			metas[i].Sender = *sender
		}
		statusOf[metas[i].ID] = metas[i].Status
	}
	return metas, statusOf, nil
}

// messageRow reads one message, or says it is not there.
func messageRow(ctx context.Context, c *sql.Conn, id int64) (map[string]any, error) {
	row, err := oneRow(ctx, c, "SELECT * FROM message WHERE id=?", id)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, fmt.Errorf("%w: #%d", ErrMessageNotFound, id)
	}
	return row, nil
}

// openStatus is a status of a message nobody handled yet, or whose answer waits for the owner.
func openStatus(status string) bool {
	return status == proposedStatus || slices.Contains(core.ActiveMessageStatuses, status)
}

// ProposeFacts are what the guardrails of a proposal read: the mode, the contacts, the attachments and the reactions.
type ProposeFacts struct {
	Mode          core.SendMode
	Interlocutors []core.SendInterlocutor
	Checks        core.ProposeChecks
}

// ProposeFactsOf locks the mode of the target and reads what the refusals look at. The due mandates expire first, as
// `_mode` does: that is the one write of this step, and it stays even when a refusal follows.
func (d *DB) ProposeFactsOf(ctx context.Context, target ProposeTarget, now, defaultMark string,
	tr *core.Translator) (ProposeFacts, error) {
	var facts ProposeFacts
	err := d.tx(ctx, func(c *sql.Conn) error {
		var err error
		finish := func(mode core.SendMode, channelType string, msg core.MessageForAuto, answeredAfter bool) core.SendMode {
			return core.ProposeMessageMode(mode, channelType, msg, answeredAfter, ignoredTopicOf(target.Message), tr)
		}
		facts.Mode, facts.Interlocutors, err = d.lockMessageModeWith(ctx, c, target.Message, target.Channel, now, defaultMark, finish)
		if err != nil {
			return err
		}
		facts.Checks.Send, facts.Checks.ModeRuleID = facts.Mode.Send, facts.Mode.RuleID
		for _, m := range target.Covered() {
			id := mustInt(m, "id")
			pieces, err := rowMap(ctx, c, "SELECT lue_le FROM piece WHERE message_id=?", id)
			if err != nil {
				return err
			}
			read := make([]bool, len(pieces))
			for i, p := range pieces {
				read[i] = rowString(p, "lue_le") != ""
			}
			hasPieces := mustInt(m, "a_pieces") != 0
			facts.Checks.Unread += core.UnreadAttachmentCount(hasPieces, read)
			note, err := piecesToListNote(ctx, c, id, hasPieces, tr)
			if err != nil {
				return err
			}
			if note != "" {
				facts.Checks.ToList = append(facts.Checks.ToList, note)
			}
		}
		facts.Checks.OwnerReactions, err = ownerReactionsOn(ctx, c, target.Covered())
		return err
	})
	return facts, err
}

// ignoredTopicOf is the topic of a message that does not drive the matrix: it is not an explicit one.
func ignoredTopicOf(message map[string]any) *core.IgnoredTopic {
	id := intPtr(message, "sujet_id")
	if id == nil || rowString(message, "sujet_source") == "explicite" {
		return nil
	}
	return &core.IgnoredTopic{ID: *id, Inherited: rowString(message, "sujet_source") == "herite"}
}

// ownerReactionsOn are the reactions the owner placed by hand on these messages and kept (`reactions_titulaire`).
func ownerReactionsOn(ctx context.Context, c *sql.Conn, messages []map[string]any) ([]core.OwnerReaction, error) {
	ids := make([]int64, len(messages))
	for i, m := range messages {
		ids[i] = mustInt(m, "id")
	}
	rows, err := rowMap(ctx, c, "SELECT message_id, reaction, le FROM message_reaction WHERE emetteur='titulaire' AND "+
		"retiree_le IS NULL AND message_id IN ("+placeHolders(len(ids))+") ORDER BY le", intArgs(ids)...)
	if err != nil {
		return nil, err
	}
	out := make([]core.OwnerReaction, len(rows))
	for i, row := range rows {
		out[i] = core.OwnerReaction{MessageID: mustInt(row, "message_id"), Reaction: rowString(row, "reaction"), At: rowString(row, "le")}
	}
	return out, nil
}

// ProposeToneInput is a text whose tone is checked before it is proposed.
type ProposeToneInput struct {
	Text      string
	Target    ProposeTarget
	PersonIDs []int64
}

// ProposeTone checks the tone of the text as `verifier_ton_ou_reutiliser` does for a proposal: the style of each
// contact of the conversation is the one that applies to them here. A conversation with no tone to check gives found false.
func (d *DB) ProposeTone(ctx context.Context, in ProposeToneInput, tr *core.Translator) (ToneResult, bool, error) {
	channelID := mustInt(in.Target.Channel, "id")
	channel, err := d.PreflightChannelOf(ctx, channelID)
	if err != nil || channel == nil {
		return ToneResult{}, false, err
	}
	var styles []core.ToneStyle
	if channel.Type != "notes" && channel.Type != "agenda" && len(in.PersonIDs) > 0 {
		if styles, err = d.toneStylesOf(ctx, in.PersonIDs, channel, intPtr(in.Target.Message, "sujet_id"), tr); err != nil {
			return ToneResult{}, false, err
		}
	}
	messageID := mustInt(in.Target.Message, "id")
	normalized := core.NormalizePreflightText(in.Text)
	return d.ToneOrReuse(ctx, ToneRequest{Text: normalized, Raw: in.Text, Channel: *channel, Styles: styles, MessageID: &messageID})
}

// toneStylesOf are the validated style rules that apply to each of the people in this conversation (`resoudre_pour`).
func (d *DB) toneStylesOf(ctx context.Context, personIDs []int64, channel *PreflightChannel, topicID *int64,
	tr *core.Translator) ([]core.ToneStyle, error) {
	var styles []core.ToneStyle
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, "SELECT * FROM style_titulaire WHERE valide_au IS NULL AND statut<>'refuse' ORDER BY id")
		if err != nil {
			return err
		}
		lines := make([]core.StyleLine, len(rows))
		for i, row := range rows {
			lines[i] = styleLineOf(row)
		}
		for _, id := range personIDs {
			pid := id
			groups, err := governanceGroupIDs(ctx, c, &pid)
			if err != nil {
				return err
			}
			cid := channel.ID
			res := core.ResolveStyle(lines, core.StyleContext{PersonID: &pid, Groups: groups, ChannelID: &cid,
				ChannelType: channel.Type, TopicID: topicID}, tr)
			if res.Validation == core.StyleValidationValidated {
				styles = append(styles, core.ToneStyle{Validation: res.Validation, Register: res.Style.Register,
					Length: res.Style.Length, Emojis: res.Style.Emojis})
			}
		}
		return nil
	})
	return styles, err
}

// ProposeWriteInput is one proposal to write.
type ProposeWriteInput struct {
	Target     ProposeTarget
	Facts      ProposeFacts
	Text       string
	Options    string // the stored JSON list of the answers offered
	Judgment   string
	Reason     string
	ToneCheck  *string // the stored JSON of the tone check, nil when there is none
	By, Now    string
	Translator *core.Translator
}

// ProposeWrite writes the proposal and puts the messages it covers under it, in one transaction: the entry of the
// message still open is rewritten, or a new one is inserted, then the target and each earlier message of the burst
// that is still open take the status "propose".
func (d *DB) ProposeWrite(ctx context.Context, in ProposeWriteInput) (int64, error) {
	var proposalID int64
	err := d.tx(ctx, func(c *sql.Conn) error {
		messageID := mustInt(in.Target.Message, "id")
		text, options := in.Text, in.Options
		entry := RegisterNoteInput{MessageID: messageID, Text: &text, Options: &options, Judgment: in.Judgment,
			Reason: in.Reason, By: in.By, Now: in.Now, Action: "propose", ToneCheck: in.ToneCheck}
		var err error
		proposalID, err = d.reuseOrCreateEntry(ctx, c, in.Target.Message, in.Target.Channel, in.Facts.Mode,
			in.Facts.Interlocutors, entry)
		if err != nil {
			return err
		}
		tr := in.Translator
		reason := tr.T("msg.services_envoi.status_reason_proposal", core.IntParam("id", proposalID))
		if err := d.AddStateOnConn(ctx, c, "message_statut", messageID, proposedStatus, in.By, reason, 0, in.Now); err != nil {
			return err
		}
		burst := tr.T("msg.services_envoi.status_reason_burst", core.IntParam("id", proposalID))
		for _, m := range in.Target.Precedents {
			if !openStatus(rowString(m, "statut")) {
				continue
			}
			if err := d.AddStateOnConn(ctx, c, "message_statut", mustInt(m, "id"), proposedStatus, in.By, burst, 0, in.Now); err != nil {
				return err
			}
		}
		return nil
	})
	return proposalID, err
}

// ProposeShownInput is what the answer of a proposal shows after the write.
type ProposeShownInput struct {
	Target       ProposeTarget
	PersonIDs    []int64 // the contacts of the conversation, the owner left out
	ProposalID   int64
	Text         string
	Now          string
	Location     *time.Location
	FreshnessMin int
	Translator   *core.Translator
}

// ProposeShown is the card, the block to know, the activity of the other conversations and the warnings they give.
type ProposeShown struct {
	Card      core.Value
	ToKnow    core.OrderedObject
	Activity  *core.ActivityPreview
	Freshness *core.FreshnessReport
	Warnings  []string // the parts that could not be read, in the order they were tried
}

// ProposeShownOf reads what the answer shows, and records the rules it showed. A part that cannot be read is left out
// with a warning: it never stops the command.
func (d *DB) ProposeShownOf(ctx context.Context, in ProposeShownInput) ProposeShown {
	tr := in.Translator
	out := ProposeShown{Card: core.NullValue()}
	if card, err := d.proposeCard(ctx, in); err != nil {
		out.Warnings = append(out.Warnings, briefPartMissingWarning(tr, "carte", err))
	} else {
		out.Card = core.StringValue(card)
	}
	sit := d.proposeSituation(in)
	block := d.ToKnowBlock(ctx, sit, ToKnowBlockOptions{ToKnowOptions: ToKnowOptions{NowISO: in.Now, Location: in.Location,
		Moments: []string{"writing", "owner_card"}, WithoutProposal: &in.ProposalID}}, tr)
	out.ToKnow = block.Block
	out.Warnings = append(out.Warnings, block.Warnings...)
	if err := d.traceRules(ctx, block.Trace, in.ProposalID, in.Now); err != nil {
		out.Warnings = append(out.Warnings, briefPartMissingWarning(tr, "regles", err))
	}
	channelType := rowString(in.Target.Channel, "type")
	if !slices.Contains(core.ActivityExcludedChannelTypes, channelType) {
		var err error
		if out.Activity, out.Freshness, err = d.proposeActivity(ctx, in); err != nil {
			out.Warnings = append(out.Warnings, briefPartMissingWarning(tr, "activite", err))
		}
	}
	return out
}

// proposeCard is the card shown to the owner: each message received word for word, then the reply (`carte`).
func (d *DB) proposeCard(ctx context.Context, in ProposeShownInput) (string, error) {
	tr := in.Translator
	var messages []core.CardMessage
	err := d.readConn(ctx, func(c *sql.Conn) error {
		for _, m := range in.Target.Covered() {
			files, err := rowMap(ctx, c, "SELECT nom FROM piece WHERE message_id=? AND genre='fichier' ORDER BY id", mustInt(m, "id"))
			if err != nil {
				return err
			}
			names := []string{}
			for _, f := range files {
				if name := rowString(f, "nom"); name != "" {
					names = append(names, name)
				}
			}
			text := rowString(m, "corps_texte")
			if text == "" {
				text = rowString(m, "objet")
			}
			when := ""
			if local := localPtr(rowString(m, "recu_le"), in.Location); local != nil {
				when = *local
			}
			messages = append(messages, core.CardMessage{
				Author: authorDisplay(textPtr(m, "emetteur"), mustInt(m, "de_titulaire") != 0, textPtr(m, "auteur_nom"),
					textPtr(m, "auteur_mail"), tr),
				When: when, Text: text, Attachments: names})
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return core.MessageCard(tr, messages, in.Text), nil
}

// proposeSituation is what the block to know is about: the contacts, the conversation, the message and its burst.
func (d *DB) proposeSituation(in ProposeShownInput) ToKnowSituation {
	sit := ToKnowSituation{Channel: in.Target.Channel, Message: in.Target.Message,
		People: core.PersonOrder(intPtr(in.Target.Message, "auteur_personne_id"), in.PersonIDs)}
	for _, m := range in.Target.Precedents {
		sit.Precedents = append(sit.Precedents, mustInt(m, "id"))
	}
	return sit
}

// traceRules records which rules the answer showed, for this proposal (`tracer`).
func (d *DB) traceRules(ctx context.Context, trace []ruleTraceEntry, proposalID int64, now string) error {
	if len(trace) == 0 {
		return nil
	}
	return d.tx(ctx, func(c *sql.Conn) error {
		for _, item := range trace {
			if item.moment == toCheckMoment {
				continue
			}
			if _, err := c.ExecContext(ctx, "INSERT INTO rule_shown (rule_id, moment, proposition_id, cree_le) VALUES (?,?,?,?)",
				item.ruleID, item.moment, proposalID, now); err != nil {
				return fmt.Errorf("trace rule_shown #%d: %w", item.ruleID, err)
			}
		}
		return nil
	})
}

// proposeActivity is the activity of the other conversations about the same people and topic since the message, and the
// freshness of the collection (`activite_et_fraicheur`). Neither blocks anything.
func (d *DB) proposeActivity(ctx context.Context, in ProposeShownInput) (*core.ActivityPreview, *core.FreshnessReport, error) {
	tr := in.Translator
	owners, err := d.OwnerPersonIDs(ctx)
	if err != nil {
		return nil, nil, err
	}
	pids := make([]int64, 0, len(in.PersonIDs))
	for _, id := range in.PersonIDs {
		if !slices.Contains(owners, id) {
			pids = append(pids, id)
		}
	}
	var topicIDs []int64
	if id := intPtr(in.Target.Message, "sujet_id"); id != nil {
		topicIDs = append(topicIDs, *id)
	}
	since := rowString(in.Target.Message, "recu_le")
	channelID := mustInt(in.Target.Channel, "id")
	candidates, err := d.openActivityCandidates(ctx, pids, topicIDs, channelID, since, tr)
	if err != nil {
		return nil, nil, err
	}
	exclude := []int64{}
	for _, m := range in.Target.Covered() {
		exclude = append(exclude, mustInt(m, "id"))
	}
	selected := core.SelectActivity(candidates, core.ActivitySelection{PersonIDs: pids, TopicIDs: topicIDs,
		ChannelID: &channelID, SinceISO: &since, ExcludeIDs: exclude, OwnerIDs: owners, Mode: core.ActivityModePreview})
	preview := core.PreviewActivity(selected, core.ActivityPreviewMax, func(iso string) string {
		if parsed, perr := core.ParseUTC(iso); perr == nil {
			return core.LocalISO(parsed, in.Location)
		}
		return iso
	}, func(id int64) string { return fmt.Sprintf("%s message show %d", tr.Prog, id) })
	passes, err := d.CollectionPasses(ctx)
	if err != nil {
		return nil, nil, err
	}
	return preview, core.EvaluateCollectionFreshness(passes, in.Now, in.Location, in.FreshnessMin, tr), nil
}

// ChannelSystem is the connector the conversation belongs to, "" when it names none.
func (t ProposeTarget) ChannelSystem() string { return rowString(t.Channel, "systeme") }

// ChannelType is the type of the conversation.
func (t ProposeTarget) ChannelType() string { return rowString(t.Channel, "type") }

// PersonIDs are the contacts of the conversation who are not the owner, as the matrix knows them.
func (f ProposeFacts) PersonIDs() []int64 {
	ids := []int64{}
	for _, who := range f.Interlocutors {
		if who.PersonID != nil {
			ids = append(ids, *who.PersonID)
		}
	}
	return ids
}

// PrecedentIDs are the earlier messages of the burst the proposal covers.
func (t ProposeTarget) PrecedentIDs() []int64 {
	ids := make([]int64, len(t.Precedents))
	for i, m := range t.Precedents {
		ids[i] = mustInt(m, "id")
	}
	return ids
}

// TargetID is the message the proposal answers.
func (t ProposeTarget) TargetID() int64 { return mustInt(t.Message, "id") }
