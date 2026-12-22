// The mail part of `message show`: the recipients, then the typed mail fields and the other address roles
// (visum#817). Beside messages_show.go, which is at the file size limit.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// messageMail is the typed fields of a mail with its `sender`, `reply_to` and `bcc` addresses, as stored:
// what may be used of them is core's decision. Nil for a mail stored without them.
func messageMail(ctx context.Context, c *sql.Conn, messageID int64) (*core.SourceMailFacts, error) {
	stored, err := storedMailFacts(ctx, c, []int64{messageID})
	if err != nil || stored[messageID] == nil {
		return nil, err
	}
	facts := stored[messageID]
	rows, err := rowMap(ctx, c, "SELECT nom, mail, role FROM message_destinataire WHERE message_id=? "+
		"AND role IN ('sender','reply_to','bcc') ORDER BY role, id", messageID)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		facts.Addresses = append(facts.Addresses, core.SourceRecipient{
			Name: rowString(row, "nom"), Mail: rowString(row, "mail"), Role: rowString(row, "role"),
		})
	}
	return facts, nil
}

// messageRecipients is the stored To and Cc of a mail, the owner flagged by his stored addresses.
func (d *DB) messageRecipients(ctx context.Context, c *sql.Conn, messageID int64) (*MessageRecipients, error) {
	ownerRows, err := rowMap(ctx, c,
		"SELECT valeur FROM identite WHERE personne_id IN (SELECT id FROM personne WHERE est_titulaire=1) AND valide_au IS NULL")
	if err != nil {
		return nil, err
	}
	ownerAddresses := map[string]bool{}
	for _, owner := range ownerRows {
		ownerAddresses[strings.ToLower(rowString(owner, "valeur"))] = true
	}
	rows, err := rowMap(ctx, c,
		"SELECT nom, mail, role, personne_id FROM message_destinataire WHERE message_id=? AND role IN ('to','cc') "+
			"ORDER BY role DESC, id", messageID)
	if err != nil {
		return nil, err
	}
	out := &MessageRecipients{List: []MessageRecipientLine{}}
	for _, row := range rows {
		mail := strings.ToLower(rowString(row, "mail"))
		line := MessageRecipientLine{
			Role: rowString(row, "role"), Name: textPtr(row, "nom"), Mail: textPtr(row, "mail"),
			IsOwner: ownerAddresses[mail],
		}
		if line.IsOwner {
			out.OwnerListed = true
		}
		out.List = append(out.List, line)
	}
	return out, nil
}
