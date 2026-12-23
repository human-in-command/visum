// The messages of `wakeup show` as the native command renders them (ported from `reveil_voir` in
// `services_etat.py`): the short summary of each message with its mode and follow rule, the whole text
// (never a preview, with the quoted end of a mail cut away), the three messages before it, the images and the
// attachment signals. Read-only.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"

	"github.com/human-in-command/visum/internal/core"
)

// WakeupShownPrevious is one of the three messages before a message of the wake-up, as shown.
type WakeupShownPrevious struct {
	Row   WakeupPreviousRow
	Label string // who wrote it, "" when nobody is named
	Body  *string
	Quote *MessageQuoteCut
}

// WakeupShownMessage is one message of the wake-up, as shown.
type WakeupShownMessage struct {
	Summary  MessageSummaryLine
	Row      WakeupMessageRow
	Body     *string
	Quote    *MessageQuoteCut
	Previous []WakeupShownPrevious
	Hints    []MergeHint
}

// authorDisplay is the label of an author for the agent (`auteur_affiche`): an agent is never presented as the
// owner. "" when the message names nobody.
func authorDisplay(sender *string, fromOwner bool, name, mail *string, tr *core.Translator) string {
	switch {
	case sender != nil && containsString(core.AgentSenders, *sender):
		return "[agent]"
	case (sender != nil && *sender == "titulaire") || (sender == nil && fromOwner): //nolint:misspell // stored sender value, shared with Python
		return tr.T("msg.emetteur.owner_label")
	}
	if name != nil && *name != "" {
		return *name
	}
	return textValue(mail)
}

// readableOf is `corps_lisible`: only a mail has its quoted end cut away.
func readableOf(channelType string, body, subject *string, precedents []WakeupPrecedentRow) (*string, *MessageQuoteCut) {
	if body == nil || *body == "" || channelType != "conversation_mail" {
		return body, nil
	}
	quoted := make([]core.QuotedPrecedent, 0, len(precedents))
	for _, p := range precedents {
		quoted = append(quoted, core.QuotedPrecedent{ID: p.ID, Subject: textValue(p.Subject), Body: textValue(p.Body)})
	}
	text, cut := readableBody(*body, textValue(subject), quoted)
	return &text, cut
}

// wakeupSummaries reads the short summaries of the wake-up messages, in the order of `WakeupShow`.
func (d *DB) wakeupSummaries(ctx context.Context, wakeupID int64, opts ContextOptions) ([]MessageSummaryLine, error) {
	var rows []map[string]any
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		rows, err = rowMap(ctx, c,
			"SELECT m.*, c.titre AS canal_titre, c.type AS canal_type FROM reveil_message rm "+
				"JOIN message m ON m.id=rm.message_id LEFT JOIN canal c ON c.id=m.canal_id "+
				"WHERE rm.reveil_id=? AND "+unsealedMessageCondition("m")+" ORDER BY m.recu_le", wakeupID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return d.summarizeMessages(ctx, rows, opts)
}

// shapeWakeupMessages joins the summaries, the rows and the merge hints into the messages as shown.
func shapeWakeupMessages(data WakeupShowData, summaries []MessageSummaryLine, hints map[int64][]MergeHint,
	tr *core.Translator) []WakeupShownMessage {
	out := make([]WakeupShownMessage, 0, len(data.Messages))
	// by id: a message linked between the two reads must not shift the summaries
	byID := make(map[int64]MessageSummaryLine, len(summaries))
	for _, summary := range summaries {
		byID[summary.ID] = summary
	}
	for _, row := range data.Messages {
		shown := WakeupShownMessage{Summary: byID[row.ID], Row: row}
		if row.AuthorPersonID != nil {
			shown.Hints = hints[*row.AuthorPersonID]
		}
		shown.Body, shown.Quote = readableOf(row.ChannelType, row.Body, row.Subject, row.Precedents)
		for _, prev := range row.Previous {
			item := WakeupShownPrevious{Row: prev,
				Label: authorDisplay(prev.Sender, prev.FromOwner, prev.AuthorName, prev.AuthorMail, tr)}
			item.Body, item.Quote = readableOf(row.ChannelType, prev.Body, prev.Subject, prev.Precedents)
			shown.Previous = append(shown.Previous, item)
		}
		out = append(out, shown)
	}
	return out
}
