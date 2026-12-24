// Read-only. Previews and thread bodies have their secrets masked; a thread gives the full text, never a preview.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

var ErrNoMailThread = errors.New("message has no known thread")

type MailSearchHit struct {
	MessageID       *int64  `json:"message_id,omitempty"`
	RefMessage      *string `json:"message_ref,omitempty"`
	RefConversation *string `json:"conversation_ref,omitempty"`
	Author          *string `json:"author,omitempty"`
	Mail            *string `json:"author_email,omitempty"`
	ReceivedAt      string  `json:"received_at"`
	Subject         *string `json:"subject,omitempty"`
	Excerpt         string  `json:"excerpt"`
}

type MailSearchResult struct {
	Query   string          `json:"query"`
	Results []MailSearchHit `json:"results"`
}

// A max of 0 or less reads 20.
func (d *DB) MailSearchLocal(ctx context.Context, query string, max int) (MailSearchResult, error) {
	ftsQuery, err := core.FTSQuery(query)
	if err != nil {
		return MailSearchResult{}, ErrEmptyMessageSearch
	}
	if max <= 0 {
		max = 20
	}
	result := MailSearchResult{Query: query, Results: []MailSearchHit{}}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c,
			"SELECT m.* FROM message_fts JOIN message m ON m.id=message_fts.rowid "+
				"JOIN canal c ON c.id=m.canal_id WHERE c.type='conversation_mail' AND message_fts MATCH ? AND "+unsealedMessageCondition("m")+" "+
				"ORDER BY m.recu_le DESC LIMIT ?", ftsQuery, max) //nolint:misspell // stored channel type, shared with Python
		if err != nil {
			return err
		}
		for _, row := range rows {
			id := mustInt(row, "id")
			result.Results = append(result.Results, MailSearchHit{
				MessageID: &id, RefMessage: textPtr(row, "ref_message"), RefConversation: textPtr(row, "ref_conversation"),
				Author: textPtr(row, "auteur_nom"), Mail: textPtr(row, "auteur_mail"),
				ReceivedAt: rowString(row, "recu_le"), Subject: textPtr(row, "objet"),
				Excerpt: core.PreviewText(core.MaskSecrets(rowString(row, "corps_texte")), 300),
			})
		}
		return nil
	})
	if err != nil {
		return MailSearchResult{}, fmt.Errorf("search the stored mails: %w", err)
	}
	return result, nil
}

type MailPieceLine struct {
	ID   int64   `json:"id"`
	Name string  `json:"name"`
	Type *string `json:"type,omitempty"`
	Size *int64  `json:"size,omitempty"`
}

type MailThreadLine struct {
	MessageID            *int64                 `json:"message_id,omitempty"`
	RefMessage           *string                `json:"message_ref,omitempty"`
	RefConversation      *string                `json:"conversation_ref,omitempty"`
	Author               *string                `json:"author,omitempty"`
	Mail                 *string                `json:"author_email,omitempty"`
	ReceivedAt           string                 `json:"received_at"`
	Subject              *string                `json:"subject,omitempty"`
	BodyText             string                 `json:"body_text"`
	Recipients           []MessageRecipientLine `json:"recipients"`
	Pieces               []MailPieceLine        `json:"pieces"`
	AttachmentsNotListed bool                   `json:"attachments_not_listed,omitempty"`
}

type MailThreadResult struct {
	MessageID int64            `json:"message_id"`
	Connector string           `json:"connector"`
	Messages  []MailThreadLine `json:"messages"`
}

func (d *DB) MailThreadLocal(ctx context.Context, messageID int64) (MailThreadResult, error) {
	result := MailThreadResult{MessageID: messageID, Messages: []MailThreadLine{}}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		anchor, err := oneRow(ctx, c, readableMessageByIDSQL(), messageID)
		if err != nil {
			return err
		}
		if anchor == nil {
			return fmt.Errorf("%w: #%d", ErrMessageNotFound, messageID)
		}
		refConversation := rowString(anchor, "ref_conversation")
		if refConversation == "" {
			return fmt.Errorf("%w: #%d", ErrNoMailThread, messageID)
		}
		channel, err := oneRow(ctx, c, "SELECT systeme FROM canal WHERE id=?", mustInt(anchor, "canal_id"))
		if err != nil {
			return err
		}
		if channel != nil {
			result.Connector = rowString(channel, "systeme")
		}
		rows, err := rowMap(ctx, c,
			"SELECT * FROM message WHERE ref_conversation=? AND "+unsealedMessageCondition("message")+" ORDER BY recu_le, id", refConversation)
		if err != nil {
			return err
		}
		for _, row := range rows {
			line, err := d.mailThreadLine(ctx, c, row)
			if err != nil {
				return err
			}
			result.Messages = append(result.Messages, line)
		}
		return nil
	})
	if err != nil {
		return MailThreadResult{}, err
	}
	return result, nil
}

func (d *DB) mailThreadLine(ctx context.Context, c *sql.Conn, row map[string]any) (MailThreadLine, error) {
	id := mustInt(row, "id")
	line := MailThreadLine{
		MessageID: &id, RefMessage: textPtr(row, "ref_message"), RefConversation: textPtr(row, "ref_conversation"),
		Author: textPtr(row, "auteur_nom"), Mail: textPtr(row, "auteur_mail"),
		ReceivedAt: rowString(row, "recu_le"), Subject: textPtr(row, "objet"),
		BodyText: core.MaskSecrets(rowString(row, "corps_texte")), Recipients: []MessageRecipientLine{},
	}
	recipients, err := d.messageRecipients(ctx, c, id)
	if err != nil {
		return line, err
	}
	if recipients != nil {
		line.Recipients = recipients.List
	}
	hasAttachments := mustInt(row, "a_pieces") != 0
	pieceRows, err := rowMap(ctx, c, "SELECT id, nom, type, taille FROM piece WHERE message_id=? ORDER BY id", id)
	if err != nil {
		return line, err
	}
	if core.AttachmentsToList(hasAttachments, len(pieceRows)) {
		line.AttachmentsNotListed = true
		line.Pieces = nil
		return line, nil
	}
	line.Pieces = []MailPieceLine{}
	for _, piece := range pieceRows {
		line.Pieces = append(line.Pieces, MailPieceLine{
			ID: mustInt(piece, "id"), Name: rowString(piece, "nom"), Type: textPtr(piece, "type"), Size: intPtr(piece, "taille"),
		})
	}
	return line, nil
}
