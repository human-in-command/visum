// What a key with a reach does not see of the sealed persons, and still has to be decided on (#914 review): the cut
// shows, it never decides a send. These reads go to `main`, around the cut.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// sealedCardsSQL selects the sealed persons and the cards merged into them.
const sealedCardsSQL = "WITH RECURSIVE merged(id) AS (" + sealedPersonIDsSQL +
	" UNION SELECT p.id FROM main.personne p JOIN merged ON merged.id=p.fusionnee_dans_id) SELECT id FROM merged"

const sealedAddressesOfCardsSQL = "SELECT lower(valeur) FROM main.identite WHERE type='mail' AND personne_id IN (" +
	sealedCardsSQL + ")"

// Counts the chat's current members, or everyone who appears in it when the source gives no member.
// A mail names its recipients itself.
func sealedMemberSQL() string {
	receivers := "SELECT personne_id, mail FROM main.canal_membre WHERE canal_id=? AND parti_le IS NULL " +
		"UNION ALL SELECT personne_id, mail FROM (" + channelParticipantsSQL("?") + ") WHERE NOT EXISTS " +
		"(SELECT 1 FROM main.canal_membre WHERE canal_id=?)"
	return "SELECT COUNT(*) FROM (" + receivers + ") r JOIN main.canal c ON c.id=? AND c.type IN ('" +
		core.ChannelTypeChat1a1 + "','" + core.ChannelTypeGroupChat + "','" + core.ChannelTypeTeam + "') " +
		"WHERE r.personne_id IN (" + sealedCardsSQL + ") OR lower(r.mail) IN (" + sealedAddressesOfCardsSQL + ")"
}

// Answers whatever the call sees.
func (d *DB) SealedMemberOfChat(ctx context.Context, channelID int64) (bool, error) {
	return d.countsSome(ctx, sealedMemberSQL(), channelID, channelID, channelID, channelID, channelID, channelID)
}

const hiddenParticipantSQL = "SELECT COUNT(*) FROM (" +
	"SELECT personne_id, mail FROM main.message_destinataire WHERE message_id=? " +
	"UNION ALL SELECT cm.personne_id, cm.mail FROM main.canal_membre cm JOIN main.message m ON m.canal_id=cm.canal_id " +
	"WHERE m.id=? UNION ALL SELECT personne_id, NULL FROM main.message_reaction WHERE message_id=?) r " +
	"WHERE r.personne_id IN (" + sealedCardsSQL + ") OR lower(r.mail) IN (" + sealedAddressesOfCardsSQL + ")"

// Always false without a reach.
func (d *DB) HidesSealedParticipant(ctx context.Context, messageID int64) (bool, error) {
	if d.reach == nil {
		return false, nil
	}
	return d.countsSome(ctx, hiddenParticipantSQL, messageID, messageID, messageID)
}

const sealedParticipantAddressesSQL = sealedAddressesOfCardsSQL +
	" UNION SELECT lower(mail) FROM main.message_destinataire WHERE mail IS NOT NULL AND personne_id IN (" + sealedCardsSQL + ")"

const sealedParticipantNamesSQL = "SELECT nom FROM main.personne WHERE nom IS NOT NULL AND id IN (" + sealedCardsSQL +
	") UNION SELECT alias FROM main.personne_alias WHERE alias IS NOT NULL AND personne_id IN (" + sealedCardsSQL + ")"

func (d *DB) ShownSourceRecipients(ctx context.Context, recipients []core.SourceRecipient) ([]core.SourceRecipient, error) {
	if d.reach == nil || len(recipients) == 0 {
		return recipients, nil
	}
	addresses, names := []string{}, []string{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		for _, read := range []struct {
			into  *[]string
			query string
		}{{&addresses, sealedParticipantAddressesSQL}, {&names, sealedParticipantNamesSQL}} {
			if err := eachRow(ctx, c, read.query, func(scan scanFunc) error {
				var text string
				if err := scan(&text); err != nil {
					return err
				}
				*read.into = append(*read.into, text)
				return nil
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read who the recipients of a mail are: %w", err)
	}
	return core.LeaveOutSealedRecipients(recipients, addresses, names), nil
}
