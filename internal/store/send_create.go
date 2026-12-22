// The conversation a first message created (ported from `rattacher_chat_cree` and the moves of `envoyer` in
// `assistant/services_chat.py`): the conversation not created yet takes the reference of the real one and its title,
// or the send goes to the conversation the database already knows under that reference; the members read again after
// the creation are recorded. A send whose outcome is unknown follows the conversation too.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// ChatAttachment is a conversation created by a first message: the conversation not created yet it was opened for,
// the reference and the title of the real one, its members read again, and what they are recognized by.
type ChatAttachment struct {
	Channel        map[string]any
	ChatRef        string
	Title          string
	Members        []core.SourcePerson
	Owner          core.SourceAccount
	Correspondence []core.ChatCorrespondence
	Phone          func(string) string
	By             string
	Now            string
}

// AttachCreatedChat records the conversation a first message created, in one transaction, and answers the
// conversation the send belongs to.
func (d *DB) AttachCreatedChat(ctx context.Context, in ChatAttachment) (int64, error) {
	system, channelID := rowString(in.Channel, "systeme"), mustInt(in.Channel, "id")
	var final int64
	err := d.tx(ctx, func(c *sql.Conn) error {
		existing, err := knownChatOnConn(ctx, c, in.Channel, in.ChatRef)
		if err != nil {
			return err
		}
		owners, err := ownerIDsOnConn(ctx, c)
		if err != nil {
			return err
		}
		final = channelID
		if existing != 0 && existing != channelID {
			final = existing
		} else {
			if _, err := d.updateTracedOnConn(ctx, c, "canal", channelID, in.By, 0,
				Field{Name: "ref_externe", Value: in.ChatRef}, Field{Name: "titre", Value: in.Title}); err != nil {
				return err
			}
			if _, err := linkOnConn(ctx, c, "canal", channelID, system, "chat_id", in.ChatRef, ""); err != nil {
				return err
			}
		}
		return d.recordCreatedMembers(ctx, c, final, owners, in)
	})
	return final, err
}

// knownChatOnConn is the conversation the database already knows under this reference, for the same account when
// the conversation not created yet has one; 0 without.
func knownChatOnConn(ctx context.Context, c *sql.Conn, channel map[string]any, chatRef string) (int64, error) {
	system := rowString(channel, "systeme")
	var row map[string]any
	var err error
	if account := intPtr(channel, "compte_id"); account != nil {
		row, err = oneRow(ctx, c, "SELECT id FROM canal WHERE systeme=? AND compte_id=? AND ref_externe=?", system,
			*account, chatRef)
	} else {
		row, err = oneRow(ctx, c, "SELECT id FROM canal WHERE systeme=? AND ref_externe=?", system, chatRef)
	}
	if err != nil || row == nil {
		return 0, err
	}
	return mustInt(row, "id"), nil
}

// recordCreatedMembers records the members of the conversation that are not recorded yet.
func (d *DB) recordCreatedMembers(ctx context.Context, c *sql.Conn, channelID int64, owners []int64,
	in ChatAttachment) error {
	rows, err := rowMap(ctx, c, "SELECT mail, ref_compte FROM canal_membre WHERE canal_id=? AND parti_le IS NULL",
		channelID)
	if err != nil {
		return err
	}
	mails, refs := map[string]bool{}, map[string]bool{}
	for _, r := range rows {
		if mail := rowString(r, "mail"); mail != "" {
			mails[strings.ToLower(mail)] = true
		}
		if ref := rowString(r, "ref_compte"); ref != "" {
			refs[ref] = true
		}
	}
	var ownerID *int64
	if len(owners) > 0 {
		ownerID = &owners[0]
	}
	members := core.CreatedChatMembers(core.CreatedMembersInput{Members: in.Members, Owner: in.Owner,
		OwnerID: ownerID, Correspondence: in.Correspondence, KnownMails: mails, KnownRefs: refs, Phone: in.Phone})
	for _, m := range members {
		if _, err := d.insertOnConn(ctx, c, "canal_membre", "", 0, false,
			Field{"canal_id", channelID}, Field{"personne_id", nullInt64Ptr(m.PersonID)},
			Field{"mail", nullString(m.Mail)}, Field{"nom", nullString(m.Name)}, Field{"attendu", 0},
			Field{"vu_le", in.Now}, Field{"ref_compte", nullString(m.AccountRef)}); err != nil {
			return fmt.Errorf("record a member of channel #%d: %w", channelID, err)
		}
	}
	return nil
}

// MoveSendChannel moves a send, and its proposal, to the conversation it ended in.
func (d *DB) MoveSendChannel(ctx context.Context, sendID, proposalID, channelID int64) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		return moveSendOnConn(ctx, c, sendID, proposalID, channelID)
	})
}

// moveSendOnConn points the send and its proposal at a conversation.
func moveSendOnConn(ctx context.Context, c *sql.Conn, sendID, proposalID, channelID int64) error {
	if _, err := c.ExecContext(ctx, "UPDATE main.envoi SET canal_id=? WHERE id=?", channelID, sendID); err != nil {
		return fmt.Errorf("move send #%d: %w", sendID, err)
	}
	if _, err := c.ExecContext(ctx, "UPDATE main.proposition SET canal_id=? WHERE id=?", channelID, proposalID); err != nil {
		return fmt.Errorf("move proposal #%d: %w", proposalID, err)
	}
	return nil
}
