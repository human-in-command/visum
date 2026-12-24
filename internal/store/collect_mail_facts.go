// Header values are stored as read: whether they may be trusted is core's decision at reading time
// (SourceMailFacts.Trusted).

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// The recipient rows of people a mail was addressed to; `sender` and `reply_to` say who to answer, not
// who takes part.
const addressedRoles = "role IN ('to','cc','bcc')"

func mailFactsFields(f core.SourceMailFacts) []Field {
	return []Field{
		{Name: "kind", Value: nullString(f.Kind)},
		{Name: "auto_submitted", Value: nullString(f.AutoSubmitted)},
		{Name: "precedence", Value: nullString(f.Precedence)},
		{Name: "unsubscribe", Value: nullString(f.Unsubscribe)},
		{Name: "importance", Value: nullString(f.Importance)},
		{Name: "read_receipt_requested", Value: boolToInt(f.ReadReceiptRequested)},
		{Name: "dmarc", Value: nullString(f.DMARC)},
		{Name: "notification_reason", Value: nullString(f.NotificationReason)},
		{Name: "flagged", Value: boolToInt(f.Flagged)},
		{Name: "in_reply_to", Value: nullString(f.InReplyTo)},
		{Name: "parser_version", Value: core.MailParserVersion},
	}
}

// A stored row is kept.
func (b *ingestBatch) recordMailFacts(ctx context.Context, c *sql.Conn, messageID int64, f *core.SourceMailFacts) error {
	if f == nil {
		return nil
	}
	existing, err := oneRow(ctx, c, "SELECT message_id FROM message_mail WHERE message_id=?", messageID)
	if err != nil || existing != nil {
		return err
	}
	own, err := ownerFactsOnConn(ctx, c, messageID, *f)
	if err != nil {
		return err
	}
	values := append([]Field{{Name: "message_id", Value: messageID}}, mailFactsFields(own)...)
	if f.ListID != "" {
		if _, err := c.ExecContext(ctx, "INSERT OR IGNORE INTO mail_list (list_id) VALUES (?)", f.ListID); err != nil {
			return fmt.Errorf("insert into mail_list: %w", err)
		}
		row, err := oneRow(ctx, c, "SELECT id FROM mail_list WHERE list_id=?", f.ListID)
		if err != nil {
			return err
		}
		values = append(values, Field{Name: "mail_list_id", Value: mustInt(row, "id")})
	}
	names, args, err := fields(values)
	if err != nil {
		return err
	}
	if _, err := c.ExecContext(ctx, fmt.Sprintf("INSERT INTO message_mail (%s) VALUES (%s)",
		strings.Join(names, ","), placeHolders(len(names))), args...); err != nil {
		return fmt.Errorf("insert into message_mail: %w", err)
	}
	return nil
}

// Drops the flag Visum set itself, so it is not read as the owner's (visum#843).
func ownerFactsOnConn(ctx context.Context, c *sql.Conn, messageID int64,
	f core.SourceMailFacts) (core.SourceMailFacts, error) {
	row, err := oneRow(ctx, c, "SELECT state FROM mail_mark WHERE message_id=?", messageID)
	if err != nil || row == nil {
		return f, err
	}
	return core.OwnerMailFacts(f, core.MarkState(rowString(row, "state"))), nil
}

func (b *ingestBatch) recordStoredMailFacts(ctx context.Context, c *sql.Conn, m core.SourceMessage) error {
	if m.MailFacts == nil {
		return nil
	}
	row, err := oneRow(ctx, c, "SELECT id FROM message WHERE ref_message=?", m.Ref)
	if err != nil || row == nil {
		return err
	}
	return b.recordMailFacts(ctx, c, mustInt(row, "id"), m.MailFacts)
}

// Only a blind copy of the owner's may create a person.
func (b *ingestBatch) ingestMailAddresses(ctx context.Context, c *sql.Conn, messageID int64,
	f *core.SourceMailFacts, createUnknown bool, channelID int64) error {
	if f == nil {
		return nil
	}
	for _, address := range f.Addresses {
		switch address.Role {
		case core.MailRoleSender, core.MailRoleReplyTo, core.MailRoleBcc:
		default:
			continue
		}
		create := createUnknown && address.Role == core.MailRoleBcc
		if _, err := b.insertRecipient(ctx, c, messageID, address, create, channelID); err != nil {
			return err
		}
	}
	return nil
}

func repliedMessage(ctx context.Context, c *sql.Conn, m core.SourceMessage) (*int64, error) {
	lookups := [][2]string{{"SELECT id FROM message WHERE ref_message=?", m.ReplyToRef}}
	if m.MailFacts != nil {
		lookups = append(lookups, [2]string{
			"SELECT id FROM message WHERE internet_message_id=? ORDER BY id LIMIT 1", m.MailFacts.InReplyTo})
	}
	for _, lookup := range lookups {
		if lookup[1] == "" {
			continue
		}
		row, err := oneRow(ctx, c, lookup[0], lookup[1])
		if err != nil {
			return nil, err
		}
		if row != nil {
			id := mustInt(row, "id")
			return &id, nil
		}
	}
	return nil, nil
}
