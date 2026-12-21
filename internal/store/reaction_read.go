// The reads of a native reaction (`react`), ported from the reading half of `cmd_reagir` of
// `assistant/services_reaction.py` and the helpers it calls: the mode of a reaction (`_mode` with reaction=True), the
// mandate row of that mode, the expected members of a channel (`_garde`), the interlocutors (`interlocuteurs`), a
// pre-flight as its use is checked (`charger`, decoded), and the earlier reaction of uncertain outcome. Read-only: a
// reaction that passes every guard is Python's to write.

//nolint:misspell // the SQL and JSON names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// reactInterlocutorIDsOnConn lists the people a conversation is with, for the matrix and for a pre-flight
// (`interlocuteurs`): the author of the message when it is not the owner, the known members of a many-party channel,
// nobody identified when neither answers. The owner never is one.
func reactInterlocutorIDsOnConn(ctx context.Context, c *sql.Conn, message, channel map[string]any) ([]int64, error) {
	ids := []int64{}
	add := func(pid *int64) error {
		if pid == nil {
			return nil
		}
		for _, known := range ids {
			if known == *pid {
				return nil
			}
		}
		row, err := oneRow(ctx, c, "SELECT est_titulaire FROM personne WHERE id=?", *pid)
		if err != nil {
			return err
		}
		if row != nil && mustInt(row, "est_titulaire") == 0 {
			ids = append(ids, *pid)
		}
		return nil
	}
	if message != nil {
		if err := add(intPtr(message, "auteur_personne_id")); err != nil {
			return nil, err
		}
	}
	ctype := rowString(channel, "type")
	if channel != nil && (ctype == "chat_groupe" || ctype == "canal_equipe" || len(ids) == 0) {
		rows, err := rowMap(ctx, c, "SELECT personne_id FROM canal_membre WHERE canal_id=? AND parti_le IS NULL",
			mustInt(channel, "id"))
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			if err := add(intPtr(row, "personne_id")); err != nil {
				return nil, err
			}
		}
	}
	return ids, nil
}

// ReactInterlocutorIDs lists the people the reaction is with, as a pre-flight names its recipients.
func (d *DB) ReactInterlocutorIDs(ctx context.Context, message, channel map[string]any) ([]int64, error) {
	var ids []int64
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var inErr error
		ids, inErr = reactInterlocutorIDsOnConn(ctx, c, message, channel)
		return inErr
	})
	return ids, err
}

// ReactModeFor resolves the mode of a reaction about a message (`_mode` with reaction=True): the matrix at now over the
// interlocutors of the conversation, no reply guard (a reaction answers nobody), the mark imposed in the notes chat,
// and an inherited topic told apart from a declared one.
func (d *DB) ReactModeFor(ctx context.Context, message, channel map[string]any, defaultMark, now string,
	tr *core.Translator) (core.SendMode, error) {
	rules, err := d.sendRules(ctx, now)
	if err != nil {
		return core.SendMode{}, err
	}
	var inter []core.SendInterlocutor
	err = d.readConn(ctx, func(c *sql.Conn) error {
		ids, inErr := reactInterlocutorIDsOnConn(ctx, c, message, channel)
		if inErr != nil {
			return inErr
		}
		inter, inErr = interlocutorsOf(ctx, c, ids)
		return inErr
	})
	if err != nil {
		return core.SendMode{}, err
	}
	cid, ctype := mustInt(channel, "id"), rowString(channel, "type")
	// an inherited topic does not bind the matrix: only a declared one does
	var topicID *int64
	if rowString(message, "sujet_source") == "explicite" {
		topicID = intPtr(message, "sujet_id")
	}
	mode := core.ResolveSendMode(rules, core.SendContext{ChannelID: &cid, ChannelType: &ctype, TopicID: topicID,
		Interlocutors: inter}, defaultMark)
	if ctype == core.ChannelNotes && mode.Mark != core.MarkMarquee {
		mode.Mark = core.MarkMarquee
		mode.MarkedText = nil
		mode.Explanation = append(mode.Explanation, tr.T("msg.services_envoi.notes_mark_imposed",
			core.StringParam("marque", core.DefaultMarkText)))
	}
	if topicID == nil && intPtr(message, "sujet_id") != nil {
		origin := tr.T("msg.services_envoi.topic_unknown_origin")
		if rowString(message, "sujet_source") == "herite" {
			origin = tr.T("msg.services_envoi.topic_inherited")
		}
		mode.Explanation = append(mode.Explanation, tr.M("msg.services_envoi.topic_ignored",
			core.IntParam("id", *intPtr(message, "sujet_id")), core.StringParam("origine", origin)))
	}
	return mode, nil
}

// ReactMandateEvidence reads the mandate a resolved mode names, with the approval that backs it: its stored state, its
// end, and the approval with its check status and source. Nil when the mode names none.
func (d *DB) ReactMandateEvidence(ctx context.Context, mandateID *int64) (*core.MandateEvidence, error) {
	if mandateID == nil {
		return nil, nil
	}
	evidence := &core.MandateEvidence{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, inErr := oneRow(ctx, c, "SELECT m.etat, m.expire_le, m.parole_id, p.statut_verif, p.source "+
			"FROM mandat m LEFT JOIN parole p ON p.id=m.parole_id WHERE m.id=?", *mandateID)
		if inErr != nil || row == nil {
			return inErr
		}
		evidence.State = rowString(row, "etat")
		evidence.ExpiresAt = rowString(row, "expire_le")
		evidence.ApprovalID = intPtr(row, "parole_id")
		evidence.ApprovalStatus = rowString(row, "statut_verif")
		evidence.ApprovalSource = rowString(row, "source")
		return nil
	})
	if err != nil {
		return nil, err
	}
	return evidence, nil
}

// ReactMemberGuard reads the members a channel expects (`_garde`, members half): the values of a valid exact-members
// guard, else the mails of the members marked expected.
func (d *DB) ReactMemberGuard(ctx context.Context, channelID int64) ([]string, error) {
	expected := []string{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, inErr := rowMap(ctx, c, "SELECT valeur FROM canal_garde WHERE canal_id=? AND valide_au IS NULL "+
			"AND type='membres_exacts'", channelID)
		if inErr != nil {
			return inErr
		}
		for _, row := range rows {
			expected = append(expected, rowString(row, "valeur"))
		}
		if len(expected) > 0 {
			return nil
		}
		mails, inErr := rowMap(ctx, c, "SELECT mail FROM canal_membre WHERE canal_id=? AND attendu=1 "+
			"AND mail IS NOT NULL", channelID)
		if inErr != nil {
			return inErr
		}
		for _, row := range mails {
			expected = append(expected, rowString(row, "mail"))
		}
		return nil
	})
	return expected, err
}

// ReactKnownNoAddressMembers lists the members without an address noted in a conversation, with their account id
// (`comptes_des_membres`): what a guard written by name designates.
func (d *DB) ReactKnownNoAddressMembers(ctx context.Context, channelID int64) ([]core.KnownMemberAccount, error) {
	known := []core.KnownMemberAccount{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, inErr := rowMap(ctx, c, "SELECT nom, ref_compte FROM canal_membre WHERE canal_id=? AND mail IS NULL "+
			"AND ref_compte IS NOT NULL ORDER BY id", channelID)
		if inErr != nil {
			return inErr
		}
		for _, row := range rows {
			known = append(known, core.KnownMemberAccount{Name: rowString(row, "nom"),
				Account: rowString(row, "ref_compte")})
		}
		return nil
	})
	return known, err
}

// ReactOwnerIDs lists the owner's people, left out of both sides of a recipient check.
func (d *DB) ReactOwnerIDs(ctx context.Context) ([]int64, error) {
	ids := []int64{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, inErr := rowMap(ctx, c, "SELECT id FROM personne WHERE est_titulaire=1")
		if inErr != nil {
			return inErr
		}
		for _, row := range rows {
			ids = append(ids, mustInt(row, "id"))
		}
		return nil
	})
	return ids, err
}

// ReactUncertainSend reads the earlier reaction of uncertain outcome on a message: a real reaction, never posted nor
// answered. Nil when there is none.
func (d *DB) ReactUncertainSend(ctx context.Context, messageID int64) (*int64, error) {
	var sendID *int64
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, inErr := oneRow(ctx, c, "SELECT id FROM envoi WHERE message_id=? AND type='reaction' AND simule=0 "+
			"AND ref_message IS NULL AND http IS NULL ORDER BY id DESC LIMIT 1", messageID)
		if inErr != nil || row == nil {
			return inErr
		}
		sendID = intPtr(row, "id")
		return nil
	})
	return sendID, err
}

// reactContext is the stored context of a pre-flight, as a reaction reads it.
type reactContext struct {
	Members []string `json:"membres_chat"`
}

// ReactPreflight is a stored pre-flight as a reaction reads it: the facts the moved-discussion check rereads, and the
// sealed row the use check weighs.
type ReactPreflight struct {
	Facts  PreflightFacts
	Sealed core.SealedPreflight
}

// ReactPreflightOf reads one pre-flight by its reference the way `charger` does: a blank, unreadable or unknown
// reference is no pre-flight at all (found=false), never a failure.
func (d *DB) ReactPreflightOf(ctx context.Context, reference string) (ReactPreflight, bool, error) {
	if strings.TrimSpace(reference) == "" {
		return ReactPreflight{}, false, nil
	}
	facts, err := d.PreflightFactsOf(ctx, reference)
	if errors.Is(err, ErrPreflightNotFound) {
		return ReactPreflight{}, false, nil
	}
	if err != nil {
		return ReactPreflight{}, false, err
	}
	sealed := core.SealedPreflight{ID: facts.ID, State: facts.State, ExpiresAt: facts.ExpiresAt, Action: facts.Action,
		ChannelID: derefInt(facts.ChannelID), EventID: facts.EventID, MessageID: facts.MessageID,
		Commitment: facts.Commitment, TextSeal: facts.TextSeal}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		row, inErr := oneRow(ctx, c, "SELECT envoi_id, espace_id, compte_id, destinataires, contexte FROM preflight WHERE id=?",
			facts.ID)
		if inErr != nil || row == nil {
			return inErr
		}
		sealed.SendID = intPtr(row, "envoi_id")
		sealed.SpaceID = intPtr(row, "espace_id")
		sealed.AccountID = intPtr(row, "compte_id")
		if text := rowString(row, "destinataires"); text != "" {
			recipients := []preflightRecipient{}
			if err := json.Unmarshal([]byte(text), &recipients); err != nil {
				return fmt.Errorf("read the preflight recipients: %w", err)
			}
			sealed.Recipients = make([]core.PreflightRecipient, len(recipients))
			for i, recipient := range recipients {
				sealed.Recipients[i] = core.PreflightRecipient{PersonID: recipient.PersonID, Name: recipient.Name}
			}
		}
		if text := rowString(row, "contexte"); text != "" {
			stored := reactContext{}
			if err := json.Unmarshal([]byte(text), &stored); err != nil {
				return fmt.Errorf("read the preflight context: %w", err)
			}
			sealed.Members = core.SealedMembers(stored.Members)
			sealed.MemberSeal = core.SealMembers(stored.Members)
		}
		return nil
	})
	if err != nil {
		return ReactPreflight{}, false, err
	}
	return ReactPreflight{Facts: facts, Sealed: sealed}, true, nil
}

// derefInt is the value of an optional integer, 0 when absent.
func derefInt(raw *int64) int64 {
	if raw == nil {
		return 0
	}
	return *raw
}

// ReactNotesApproval verifies an approval of the owner's notes chat without recording anything (the dry-run half of
// `exiger_ligne`): the check of `controler_notes` with stocker=False. The refusal of the check is an error.
func (d *DB) ReactNotesApproval(ctx context.Context, notesID string, tr *core.Translator) (core.ApprovalEvidence, error) {
	evidence := core.ApprovalEvidence{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		message, inErr := notesMessageOnConn(ctx, c, notesID)
		if inErr != nil {
			return inErr
		}
		msg, inErr := notesMessageForCheckOnConn(ctx, c, message)
		if inErr != nil {
			return inErr
		}
		check := core.VerifyNotesApproval(msg, tr)
		if check.Status != core.ApprovalStatusVerified {
			return core.NotesApprovalRefusal(check, notesID, tr)
		}
		evidence = core.ApprovalEvidence{Present: true, CheckStatus: check.Status, Source: core.ApprovalSourceNotes}
		return nil
	})
	if err != nil {
		return core.ApprovalEvidence{}, err
	}
	return evidence, nil
}

// ReactOwnerMessagesSince reads the messages the owner wrote in a channel since an instant, as the reply check of an
// automatic reaction weighs them (`reponses_du_titulaire`, the base half): the source half arrives with the call.
func (d *DB) ReactOwnerMessagesSince(ctx context.Context, channelID int64, sinceISO string) ([]core.RereadMessage, error) {
	out := []core.RereadMessage{}
	bound := sinceISO
	if len(bound) > 19 {
		bound = bound[:19] // the stored instant compares to the second, as Python slices it
	}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, inErr := rowMap(ctx, c, "SELECT ref_message, recu_le, corps_texte, objet, auteur_nom, auteur_mail "+
			"FROM message WHERE canal_id=? AND de_titulaire=1 AND recu_le>=? AND "+unsealedMessageCondition("message"), channelID, bound)
		if inErr != nil {
			return inErr
		}
		for _, row := range rows {
			out = append(out, core.RereadMessage{Ref: rowString(row, "ref_message"),
				ReceivedAt: rowString(row, "recu_le"), Subject: rowString(row, "objet"),
				Body: rowString(row, "corps_texte"), AuthorName: rowString(row, "auteur_nom"),
				AuthorMail: rowString(row, "auteur_mail"), FromOwner: true})
		}
		return nil
	})
	return out, err
}
