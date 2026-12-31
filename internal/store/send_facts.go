// The due mandates expire first: the one write of this step, and it stays even when a refusal follows.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// Proposal is nil when the send names a message; the answer and approval are nil when there is none.
type SendTarget struct {
	Proposal map[string]any
	Message  map[string]any
	Channel  map[string]any
	Answer   map[string]any
	Approval map[string]any
}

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

// Both are nil when there is none.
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

type SendFactsInput struct {
	Target      SendTarget
	Declared    core.SendDeclaredTopic
	Now         string
	DefaultMark string
	Translator  *core.Translator
}

// GuardMembers are the guard's exact members, or else the expected members of the conversation that
// have an address. Mandate is nil when the mode names none.
type SendFacts struct {
	Mode               core.SendMode
	Interlocutors      []core.SendInterlocutor
	RecipientNames     string
	GuardTypes         []string
	GuardMembers       []string
	ForbiddenTerms     []string
	KnownNoAddress     []core.KnownMemberAccount
	Mandate            *core.MandateEvidence
	MandateSupervision string // "" without a mandate
	MandateTitle       string
	CommitmentMandate  bool
	AutoSuspended      bool
	AuthorIsOwner      bool
	UnreadAttachments  int
	OwnerIDs           []int64
	UncertainSend      *int64 // a first message only: the send of the conversation whose outcome is unknown
}

// The mode is locked and every guardrail fact read in one transaction.
func (d *DB) SendFactsOf(ctx context.Context, in SendFactsInput) (SendFacts, error) {
	var facts SendFacts
	message, channel := in.Target.Message, in.Target.Channel
	err := d.tx(ctx, func(c *sql.Conn) error {
		finish := func(mode core.SendMode, channelType string, msg core.MessageForAuto, answeredAfter bool) core.SendMode {
			return core.SendMessageMode(mode, channelType, msg, answeredAfter, ignoredTopicOf(message), in.Declared, in.Translator)
		}
		var err error
		facts.Mode, facts.Interlocutors, err = d.lockMessageModeWith(ctx, c, message, channel, in.Declared.ID, in.Now, in.DefaultMark, finish)
		if err != nil {
			return err
		}
		if facts.RecipientNames, err = d.entryRecipients(ctx, c, facts.Interlocutors, rowString(message, "auteur_nom")); err != nil {
			return err
		}
		if err = sendGuardsOf(ctx, c, mustInt(channel, "id"), &facts); err != nil {
			return err
		}
		if err = d.sendMandateOf(ctx, c, &facts); err != nil {
			return err
		}
		return d.sendOwnerFactsOf(ctx, c, message, &facts)
	})
	return facts, err
}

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
		expected, err := rowMap(ctx, c, guardSendMembersSQL,
			channelID)
		if err != nil {
			return err
		}
		for _, m := range expected {
			facts.GuardMembers = append(facts.GuardMembers, rowString(m, "mail"))
		}
	}
	known, err := rowMap(ctx, c, guardKnownNoMailSQL+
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

func containsText(list []string, text string) bool {
	for _, item := range list {
		if item == text {
			return true
		}
	}
	return false
}

// No commitment mandate applies in the mode never.
func (d *DB) sendMandateOf(ctx context.Context, c *sql.Conn, facts *SendFacts) error {
	if id := facts.Mode.MandateID; id != nil {
		row, err := d.mandateOnConn(ctx, c, *id)
		if err != nil {
			return err
		}
		if row != nil {
			facts.Mandate = mandateEvidenceFrom(row)
			facts.MandateSupervision = rowString(row, "supervision")
			if !facts.Mode.HiddenRule {
				facts.MandateTitle = rowString(row, "titre")
			}
		}
	}
	if facts.Mode.Send == core.SendNever {
		return nil
	}
	allowed, err := d.commitmentMandateOnConn(ctx, c, facts.Mode.CommitmentMandateID)
	facts.CommitmentMandate = allowed
	return err
}

func (d *DB) sendOwnerFactsOf(ctx context.Context, c *sql.Conn, message map[string]any, facts *SendFacts) error {
	suspended, err := d.autoSuspendedOnConn(ctx, c)
	if err != nil {
		return err
	}
	facts.AutoSuspended = suspended
	facts.AuthorIsOwner = mustInt(message, "de_titulaire") != 0
	if author := intPtr(message, "auteur_personne_id"); author != nil && *author != 0 && !facts.AuthorIsOwner {
		person, err := oneRow(ctx, c, "SELECT est_titulaire FROM personne WHERE id=?", *author)
		if err != nil {
			return err
		}
		facts.AuthorIsOwner = person != nil && mustInt(person, "est_titulaire") != 0
	}
	pieces, err := rowMap(ctx, c, "SELECT lue_le FROM main.piece WHERE message_id=?", mustInt(message, "id"))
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

// The instant `from` is cut to the second.
func (d *DB) OwnerMessagesFrom(ctx context.Context, channelID int64, from string) ([]core.RereadMessage, error) {
	if len(from) > 19 {
		from = from[:19]
	}
	var out []core.RereadMessage
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, "SELECT ref_message, recu_le, de_titulaire, corps_texte, objet, auteur_nom, "+
			"auteur_mail FROM main.message WHERE canal_id=? AND de_titulaire=1 AND recu_le>=?", channelID, from)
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
