// What a first message reads before its guardrails (ported from `envoyer`, `personnes_du_canal`, `personne_du_canal`
// and `envoi_incertain_du_canal` of `assistant/services_chat.py`): who the conversation of a proposal without a message
// goes to, the mode the matrix gives these people, the guards of the conversation, the mandate, the kill switch, the
// owner, and the send of the conversation whose outcome is still uncertain. The due mandates expire first, as
// `mode_personnes` does: that is the one write of this step, and it stays even when a refusal follows.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// The references of a conversation not created yet, read as Python reads them (`fullmatch`, no round trip).
var (
	firstPairRef  = regexp.MustCompile(`^chat-nouveau:([0-9]+)$`)
	firstGroupRef = regexp.MustCompile(`^chat-groupe-nouveau:([0-9]+(?:,[0-9]+)+)$`)
)

// FirstSendPeopleOf is who the first message of a conversation goes to (`personnes_du_canal`): the recipients of a
// group not created yet, otherwise the person of the conversation of two. A recipient gone, or a conversation that is
// not one of two with a known person, is a usage error.
func (d *DB) FirstSendPeopleOf(ctx context.Context, channel map[string]any,
	tr *core.Translator) ([]PreflightPersonRow, error) {
	channelID := mustInt(channel, "id")
	var people []PreflightPersonRow
	err := d.readConn(ctx, func(c *sql.Conn) error {
		ref := rowString(channel, "ref_externe")
		if match := firstGroupRef.FindStringSubmatch(ref); match != nil {
			for _, text := range strings.Split(match[1], ",") {
				id, err := strconv.ParseInt(text, 10, 64)
				if err != nil {
					return &core.AppError{Reason: tr.T("msg.services_chat.group_recipient_gone",
						core.IntParam("canal", channelID))}
				}
				person, err := oneRow(ctx, c, "SELECT * FROM personne WHERE id=?", id)
				if err != nil {
					return err
				}
				if person == nil {
					return &core.AppError{Reason: tr.T("msg.services_chat.group_recipient_gone",
						core.IntParam("canal", channelID))}
				}
				people = append(people, *personRowFromMap(person))
			}
			return nil
		}
		person, err := pairPersonOnConn(ctx, c, channel)
		if err != nil {
			return err
		}
		if person == nil {
			return &core.AppError{Reason: tr.T("msg.services_chat.not_known_pair_chat", core.IntParam("canal", channelID))}
		}
		people = []PreflightPersonRow{*person}
		return nil
	})
	return people, err
}

// pairPersonOnConn is the person of a conversation of two (`personne_du_canal`): the one of a conversation not created
// yet, the one known member besides the owner of a one-to-one chat, or the owner alone in their own conversation. Nil
// when there is none.
func pairPersonOnConn(ctx context.Context, c *sql.Conn, channel map[string]any) (*PreflightPersonRow, error) {
	channelID := mustInt(channel, "id")
	var personID *int64
	if match := firstPairRef.FindStringSubmatch(rowString(channel, "ref_externe")); match != nil {
		if id, err := strconv.ParseInt(match[1], 10, 64); err == nil {
			personID = &id
		}
	}
	if personID == nil && rowString(channel, "type") == core.ChannelTypeChat1a1 {
		var err error
		if personID, err = loneMemberOnConn(ctx, c, channelID); err != nil {
			return nil, err
		}
	}
	if personID == nil {
		return nil, nil
	}
	row, err := oneRow(ctx, c, "SELECT * FROM personne WHERE id=?", *personID)
	if err != nil || row == nil {
		return nil, err
	}
	return personRowFromMap(row), nil
}

// loneMemberOnConn is the one known member of a one-to-one chat besides the owner, or the owner when they are alone in
// it and no member without a record stands beside them; nil otherwise.
func loneMemberOnConn(ctx context.Context, c *sql.Conn, channelID int64) (*int64, error) {
	owners, err := ownerIDsOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	rows, err := rowMap(ctx, c, "SELECT personne_id FROM canal_membre WHERE canal_id=? AND parti_le IS NULL "+
		"AND personne_id IS NOT NULL", channelID)
	if err != nil {
		return nil, err
	}
	members, others := map[int64]bool{}, map[int64]bool{}
	for _, r := range rows {
		id := mustInt(r, "personne_id")
		members[id] = true
		if !slices.Contains(owners, id) {
			others[id] = true
		}
	}
	switch {
	case len(others) == 1:
		for id := range others {
			return &id, nil
		}
	case len(others) == 0 && len(members) == 1:
		ownerMails, err := ownerAddressesInDBOnConn(ctx, c)
		if err != nil {
			return nil, err
		}
		unknown, err := hasUnknownMemberOnConn(ctx, c, channelID, ownerMails)
		if err != nil || unknown {
			return nil, err
		}
		for id := range members {
			return &id, nil
		}
	}
	return nil, nil
}

// ownerIDsOnConn are the people marked as the owner (`titulaire_ids`).
func ownerIDsOnConn(ctx context.Context, c *sql.Conn) ([]int64, error) {
	rows, err := rowMap(ctx, c, "SELECT id FROM personne WHERE est_titulaire=1")
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(rows))
	for i, r := range rows {
		ids[i] = mustInt(r, "id")
	}
	return ids, nil
}

// FirstSendFactsInput is a first message whose mode is to lock: its conversation, the people it goes to and their
// names as the proposal records them, and the instant.
type FirstSendFactsInput struct {
	Channel     map[string]any
	PersonIDs   []int64
	Names       string
	Now         string
	DefaultMark string
	Translator  *core.Translator
}

// FirstSendFactsOf locks the mode a first message goes under (`mode_personnes`) and reads every fact its guardrails
// weigh, in one transaction. A first message answers no message: nobody wrote it, and it has no attachment.
func (d *DB) FirstSendFactsOf(ctx context.Context, in FirstSendFactsInput) (SendFacts, error) {
	facts := SendFacts{RecipientNames: in.Names}
	channelID := mustInt(in.Channel, "id")
	err := d.tx(ctx, func(c *sql.Conn) error {
		if _, err := d.expireDueMandatesOnConn(ctx, c, in.Now); err != nil {
			return err
		}
		rules, err := loadActiveMatrixOnConn(ctx, c, in.Now)
		if err != nil {
			return err
		}
		if facts.Interlocutors, err = interlocutorsOf(ctx, c, in.PersonIDs); err != nil {
			return err
		}
		channelType := rowString(in.Channel, "type")
		mode := core.ResolveSendMode(rules, core.SendContext{ChannelID: &channelID, ChannelType: &channelType,
			Interlocutors: facts.Interlocutors}, in.DefaultMark)
		facts.Mode = core.ProposeFirstMessageMode(mode, channelType, in.Names, in.Translator)
		if err = sendGuardsOf(ctx, c, channelID, &facts); err != nil {
			return err
		}
		if err = sendMandateOf(ctx, c, &facts); err != nil {
			return err
		}
		suspended, err := oneRow(ctx, c, "SELECT valeur FROM reglage WHERE cle='auto_suspendu'")
		if err != nil {
			return err
		}
		facts.AutoSuspended = suspended != nil && rowString(suspended, "valeur") == "1"
		if facts.OwnerIDs, err = ownerIDsOnConn(ctx, c); err != nil {
			return err
		}
		facts.UncertainSend, err = uncertainSendOnConn(ctx, c, channelID)
		return err
	})
	return facts, err
}

// uncertainSendOnConn is the last real send of a conversation that has neither a reference nor a status
// (`envoi_incertain_du_canal`): its outcome is unknown until the owner settles it. Nil without.
func uncertainSendOnConn(ctx context.Context, c *sql.Conn, channelID int64) (*int64, error) {
	row, err := oneRow(ctx, c, "SELECT id, le FROM envoi WHERE canal_id=? AND type='message' AND simule=0 "+
		"AND http IS NULL AND ref_message IS NULL ORDER BY id DESC LIMIT 1", channelID)
	if err != nil || row == nil {
		return nil, err
	}
	id := mustInt(row, "id")
	return &id, nil
}
