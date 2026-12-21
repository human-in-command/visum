// What a send reads before its guardrails (ported from `cmd_envoyer` of `assistant/services_envoi.py`, up to the
// reservation): the proposal or the message it answers, the owner's answer and approval, the mode it is locked in, the
// guards of the conversation, the mandate, the attachments, and the owner. The due mandates expire first, as `_mode`
// does: that is the one write of this step, and it stays even when a refusal follows.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// SendTarget is what a send answers: a proposal (nil when the send names a message), its message and conversation,
// and the owner's latest answer to the proposal with its approval (nil when there is none).
type SendTarget struct {
	Proposal map[string]any
	Message  map[string]any
	Channel  map[string]any
	Answer   map[string]any
	Approval map[string]any
}

// SendProposalOf reads a proposal by its id (`_proposition`). An unknown one is ErrProposalNotFound.
func (d *DB) SendProposalOf(ctx context.Context, id int64) (map[string]any, error) {
	var proposal map[string]any
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		if proposal, err = oneRow(ctx, c, "SELECT * FROM proposition WHERE id=?", id); err != nil {
			return err
		}
		if proposal == nil {
			return fmt.Errorf("%w: #%d", ErrProposalNotFound, id)
		}
		return nil
	})
	return proposal, err
}

// SendAnswerOf reads the owner's latest answer to a proposal and the approval it rests on; both are nil when none.
func (d *DB) SendAnswerOf(ctx context.Context, proposalID int64) (answer, approval map[string]any, err error) {
	err = d.readConn(ctx, func(c *sql.Conn) error {
		if answer, err = oneRow(ctx, c, "SELECT * FROM reponse_titulaire WHERE proposition_id=? ORDER BY id DESC LIMIT 1",
			proposalID); err != nil || answer == nil {
			return err
		}
		approvalID := intPtr(answer, "parole_id")
		if approvalID == nil {
			return nil
		}
		approval, err = oneRow(ctx, c, "SELECT * FROM parole WHERE id=?", *approvalID)
		return err
	})
	return answer, approval, err
}

// SendFactsInput is a send whose mode is to lock: its target, the topic its pre-flight declared, and the instant.
type SendFactsInput struct {
	Target      SendTarget
	Declared    core.SendDeclaredTopic
	Now         string
	DefaultMark string
	Translator  *core.Translator
}

// SendFacts are what the guardrails of a send read. GuardMembers are the exact members of the guard, or else the
// expected members of the conversation that have an address (`_garde`). Mandate is nil when the mode names none.
type SendFacts struct {
	Mode               core.SendMode
	Interlocutors      []core.SendInterlocutor
	RecipientNames     string
	GuardTypes         []string
	GuardMembers       []string
	ForbiddenTerms     []string
	KnownNoAddress     []core.KnownMemberAccount
	Mandate            *core.MandateEvidence
	MandateSupervision string // how the automatic sends of the mandate are reported, "" without a mandate
	MandateTitle       string
	CommitmentMandate  bool
	AutoSuspended      bool
	AuthorIsOwner      bool
	UnreadAttachments  int
	OwnerIDs           []int64
	UncertainSend      *int64 // a first message only: the send of the conversation whose outcome is unknown
}

// SendFactsOf locks the mode of the message a send answers and reads every fact its guardrails weigh, in one
// transaction.
func (d *DB) SendFactsOf(ctx context.Context, in SendFactsInput) (SendFacts, error) {
	var facts SendFacts
	message, channel := in.Target.Message, in.Target.Channel
	err := d.tx(ctx, func(c *sql.Conn) error {
		finish := func(mode core.SendMode, channelType string, msg core.MessageForAuto, answeredAfter bool) core.SendMode {
			return core.SendMessageMode(mode, channelType, msg, answeredAfter, ignoredTopicOf(message), in.Declared, in.Translator)
		}
		var err error
		facts.Mode, facts.Interlocutors, err = d.lockMessageModeWith(ctx, c, message, channel, in.Now, in.DefaultMark, finish)
		if err != nil {
			return err
		}
		if facts.RecipientNames, err = d.entryRecipients(ctx, c, facts.Interlocutors, rowString(message, "auteur_nom")); err != nil {
			return err
		}
		if err = sendGuardsOf(ctx, c, mustInt(channel, "id"), &facts); err != nil {
			return err
		}
		if err = sendMandateOf(ctx, c, &facts); err != nil {
			return err
		}
		return sendOwnerFactsOf(ctx, c, message, &facts)
	})
	return facts, err
}

// sendGuardsOf reads the guards of a conversation (`_types_garde`, `_garde`) and its members without an address
// (`comptes_des_membres`).
func sendGuardsOf(ctx context.Context, c *sql.Conn, channelID int64, facts *SendFacts) error {
	guards, err := rowMap(ctx, c, "SELECT type, valeur FROM canal_garde WHERE canal_id=? AND valide_au IS NULL", channelID)
	if err != nil {
		return err
	}
	facts.GuardTypes, facts.GuardMembers, facts.ForbiddenTerms = []string{}, []string{}, []string{}
	for _, g := range guards {
		kind := rowString(g, "type")
		if !containsText(facts.GuardTypes, kind) {
			facts.GuardTypes = append(facts.GuardTypes, kind)
		}
		switch kind {
		case "membres_exacts":
			facts.GuardMembers = append(facts.GuardMembers, rowString(g, "valeur"))
		case "terme_interdit":
			facts.ForbiddenTerms = append(facts.ForbiddenTerms, rowString(g, "valeur"))
		}
	}
	if len(facts.GuardMembers) == 0 {
		expected, err := rowMap(ctx, c, "SELECT mail FROM canal_membre WHERE canal_id=? AND attendu=1 AND mail IS NOT NULL",
			channelID)
		if err != nil {
			return err
		}
		for _, m := range expected {
			facts.GuardMembers = append(facts.GuardMembers, rowString(m, "mail"))
		}
	}
	known, err := rowMap(ctx, c, "SELECT nom, ref_compte FROM canal_membre WHERE canal_id=? AND mail IS NULL "+
		"AND ref_compte IS NOT NULL ORDER BY id", channelID)
	if err != nil {
		return err
	}
	facts.KnownNoAddress = make([]core.KnownMemberAccount, len(known))
	for i, k := range known {
		facts.KnownNoAddress[i] = core.KnownMemberAccount{Name: rowString(k, "nom"), Account: rowString(k, "ref_compte")}
	}
	return nil
}

// containsText reports whether a list holds a text.
func containsText(list []string, text string) bool {
	for _, item := range list {
		if item == text {
			return true
		}
	}
	return false
}

// sendMandateOf reads the mandate the mode names, with the approval behind it, and whether a mandate allows
// commitments in this context (`engagement_du_mandat`: never in the mode never).
func sendMandateOf(ctx context.Context, c *sql.Conn, facts *SendFacts) error {
	if id := facts.Mode.MandateID; id != nil {
		row, err := oneRow(ctx, c, "SELECT m.etat, m.expire_le, m.parole_id, m.supervision, m.titre, "+
			"p.statut_verif AS parole_statut, p.source AS parole_source FROM mandat m "+
			"LEFT JOIN parole p ON p.id=m.parole_id WHERE m.id=?", *id)
		if err != nil {
			return err
		}
		if row != nil {
			facts.Mandate = &core.MandateEvidence{State: rowString(row, "etat"), ExpiresAt: rowString(row, "expire_le"),
				ApprovalID: intPtr(row, "parole_id"), ApprovalStatus: rowString(row, "parole_statut"),
				ApprovalSource: rowString(row, "parole_source")}
			facts.MandateSupervision = rowString(row, "supervision")
			facts.MandateTitle = rowString(row, "titre")
		}
	}
	if facts.Mode.Send == core.SendNever || facts.Mode.CommitmentMandateID == nil {
		return nil
	}
	row, err := oneRow(ctx, c, "SELECT engagement FROM mandat WHERE id=? AND etat='actif'", *facts.Mode.CommitmentMandateID)
	if err != nil || row == nil {
		return err
	}
	value, _ := mapInt(row, "engagement")
	facts.CommitmentMandate = value != 0
	return nil
}

// sendOwnerFactsOf reads the kill switch, whether the owner wrote the message answered, its unread attachments, and who
// the owner is.
func sendOwnerFactsOf(ctx context.Context, c *sql.Conn, message map[string]any, facts *SendFacts) error {
	suspended, err := oneRow(ctx, c, "SELECT valeur FROM reglage WHERE cle='auto_suspendu'")
	if err != nil {
		return err
	}
	facts.AutoSuspended = suspended != nil && rowString(suspended, "valeur") == "1"
	facts.AuthorIsOwner = mustInt(message, "de_titulaire") != 0
	if author := intPtr(message, "auteur_personne_id"); author != nil && *author != 0 && !facts.AuthorIsOwner {
		person, err := oneRow(ctx, c, "SELECT est_titulaire FROM personne WHERE id=?", *author)
		if err != nil {
			return err
		}
		facts.AuthorIsOwner = person != nil && mustInt(person, "est_titulaire") != 0
	}
	pieces, err := rowMap(ctx, c, "SELECT lue_le FROM piece WHERE message_id=?", mustInt(message, "id"))
	if err != nil {
		return err
	}
	read := make([]bool, len(pieces))
	for i, p := range pieces {
		read[i] = rowString(p, "lue_le") != ""
	}
	facts.UnreadAttachments = core.UnreadAttachmentCount(mustInt(message, "a_pieces") != 0, read)
	owners, err := rowMap(ctx, c, "SELECT id FROM personne WHERE est_titulaire=1")
	if err != nil {
		return err
	}
	facts.OwnerIDs = make([]int64, len(owners))
	for i, o := range owners {
		facts.OwnerIDs[i] = mustInt(o, "id")
	}
	return nil
}

// OwnerMessagesFrom reads the messages the owner wrote in a conversation from an instant on, cut to the second
// (`reponses_du_titulaire`, the database half).
func (d *DB) OwnerMessagesFrom(ctx context.Context, channelID int64, from string) ([]core.RereadMessage, error) {
	if len(from) > 19 {
		from = from[:19]
	}
	var out []core.RereadMessage
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, "SELECT ref_message, recu_le, de_titulaire, corps_texte, objet, auteur_nom, "+
			"auteur_mail FROM message WHERE canal_id=? AND de_titulaire=1 AND recu_le>=?", channelID, from)
		if err != nil {
			return err
		}
		out = make([]core.RereadMessage, len(rows))
		for i, r := range rows {
			out[i] = core.RereadMessage{Ref: rowString(r, "ref_message"), ReceivedAt: rowString(r, "recu_le"),
				FromOwner: true, Subject: rowString(r, "objet"), Body: rowString(r, "corps_texte"),
				AuthorName: rowString(r, "auteur_nom"), AuthorMail: rowString(r, "auteur_mail")}
		}
		return nil
	})
	return out, err
}
