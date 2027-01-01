//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func quotedCutBodyOnConn(ctx context.Context, c *sql.Conn, row map[string]any, channelID, messageID int64) (string, *MessageQuoteCut, error) {
	precedentRows, err := rowMap(ctx, c, quotedPrecedentsSQL(), channelID, messageID, rowString(row, "recu_le"))
	if err != nil {
		return "", nil, err
	}
	precedents := make([]core.QuotedPrecedent, 0, len(precedentRows))
	for _, precedent := range precedentRows {
		precedents = append(precedents, core.QuotedPrecedent{
			ID: mustInt(precedent, "source_id"), Subject: rowString(precedent, "objet"), Body: rowString(precedent, "corps_texte"),
		})
	}
	body, cut := readableBody(rowString(row, "corps_texte"), rowString(row, "objet"), precedents)
	return body, cut, nil
}

func appendRecentConversation(lines []RecentMessageLine, recentRows []map[string]any, loc *time.Location) []RecentMessageLine {
	for i := len(recentRows) - 1; i >= 0; i-- {
		recent := recentRows[i]
		author := textPtr(recent, "auteur_nom")
		if author == nil {
			author = textPtr(recent, "auteur_mail")
		}
		lines = append(lines, RecentMessageLine{
			ID: mustInt(recent, "id"), Author: author, Sender: textPtr(recent, "emetteur"),
			ReceivedLocal: localPtr(rowString(recent, "recu_le"), loc),
			Preview:       core.PreviewText(rowString(recent, "corps_texte"), 200), Status: rowString(recent, "statut"),
		})
	}
	return lines
}

func fillMessageBody(ctx context.Context, c *sql.Conn, result *MessageShowResult, row map[string]any, whole bool) error {
	body := rowString(row, "corps_texte")
	result.WholeBodyText = body
	if whole {
		result.BodyText = body
	} else {
		var err error
		channelID, _ := mapInt(row, "canal_id")
		result.BodyText, result.QuotedCut, err = quotedCutBodyOnConn(ctx, c, row, channelID, result.ID)
		if err != nil {
			return err
		}
	}
	result.NoText = strings.TrimSpace(body) == ""
	return nil
}

func fillMessageFacts(ctx context.Context, c *sql.Conn, result *MessageShowResult, row map[string]any, opts MessageShowOptions) error {
	claim, err := readClaimOnConn(ctx, c, result.ID)
	if err != nil {
		return err
	}
	if now, err := core.ParseUTC(opts.Now); err == nil && claim.Active(now) {
		result.Claim = claim
	}
	result.SourceClass = textPtr(row, "source_class")
	result.AuthorEmail = textPtr(row, "auteur_mail")
	result.Links = MessageLinks{
		MessageRef: textPtr(row, "ref_message"), ConversationRef: textPtr(row, "ref_conversation"),
		InternetID: textPtr(row, "internet_message_id"),
	}
	if authorID, ok := mapInt(row, "auteur_personne_id"); ok && authorID != 0 {
		person, err := oneRow(ctx, c, "SELECT id, slug, nom FROM personne WHERE id=?", authorID)
		if err != nil {
			return err
		}
		if person != nil {
			result.AuthorPerson = &PersonBrief{ID: mustInt(person, "id"), Slug: rowString(person, "slug"), Name: rowString(person, "nom")}
		}
	}
	if sourceRead, err := messageSourceRead(ctx, c, result.ID); err != nil {
		return err
	} else if sourceRead != nil {
		result.SourceRead = sourceRead
	}
	if ruleID, ok := mapInt(row, "regle_suivi_id"); ok && ruleID != 0 {
		ruleRow, err := oneRow(ctx, c, followRulesQuery+" WHERE f.id=?", ruleID)
		if err != nil {
			return err
		}
		if ruleRow != nil {
			line := followLineOf(ruleRow)
			result.FollowRule = &line
		}
	}
	return nil
}

func (d *DB) fillMessageMailFacts(ctx context.Context, c *sql.Conn, result *MessageShowResult, row map[string]any) error {
	if echoOf, err := d.messageEchoOf(ctx, c, row); err != nil {
		return err
	} else if echoOf != nil {
		result.EchoOf = echoOf
	}
	recipients, err := d.messageRecipients(ctx, c, result.ID)
	if err != nil {
		return err
	}
	result.Recipients = recipients
	result.Mail, err = messageMail(ctx, c, result.ID)
	return err
}

func fillMessageStatusHistory(ctx context.Context, c *sql.Conn, result *MessageShowResult, loc *time.Location) error {
	statusRows, err := rowMap(ctx, c, "SELECT * FROM message_statut WHERE message_id=? ORDER BY id", result.ID)
	if err != nil {
		return err
	}
	for i, status := range statusRows {
		reason, err := statusReasonOnConn(ctx, c, textPtr(status, "raison"))
		if err == nil {
			reason, err = storedReasonOnConn(ctx, c, result.ID, i == 0, status, reason)
		}
		if err != nil {
			return err
		}
		result.StatusHistory = append(result.StatusHistory, MessageStatusLine{
			Status: textPtr(status, "statut"), At: localPtr(rowString(status, "le"), loc),
			By: textPtr(status, "par"), Reason: reason,
		})
	}
	return nil
}

func storedReasonOnConn(ctx context.Context, c *sql.Conn, messageID int64, first bool, line map[string]any,
	reason *string) (*string, error) {
	if reason == nil {
		return nil, nil
	}
	word := core.MessageStateReason(first, rowString(line, "statut"), rowString(line, "par"), *reason)
	if sendID, ok := core.StoredSendReason(word); ok && rowString(line, "statut") == "envoye" { //nolint:misspell // stored status
		send, err := oneRow(ctx, c, "SELECT id FROM envoi WHERE id=? AND message_id=? AND le=?",
			sendID, messageID, rowString(line, "le"))
		if err != nil {
			return nil, err
		}
		if send != nil {
			word = core.SendReason(sendID)
		}
	}
	return &word, nil
}

func fillMessageReactions(ctx context.Context, c *sql.Conn, result *MessageShowResult, loc *time.Location) error {
	reactionRows, err := rowMap(ctx, c, "SELECT * FROM message_reaction WHERE message_id=? AND COALESCE(personne_id,0) NOT IN ("+sealedPersonIDsSQL+") ORDER BY le, id", result.ID)
	if err != nil {
		return err
	}
	for _, reaction := range reactionRows {
		result.Reactions = append(result.Reactions, MessageReactionLine{
			Reaction: rowString(reaction, "reaction"), Name: textPtr(reaction, "nom"), Sender: textPtr(reaction, "emetteur"),
			At: localPtr(rowString(reaction, "le"), loc), RemovedAt: localPtr(rowString(reaction, "retiree_le"), loc),
		})
	}
	return nil
}
