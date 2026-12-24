// What a key with a reach does not see of the sealed persons, and still has to be decided on (#914 review): the cut
// shows, it never decides a send. These reads go to `main`, around the cut.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"

	"github.com/human-in-command/visum/internal/core"
)

// sealedCardsSQL selects the sealed persons and the cards merged into them.
const sealedCardsSQL = "WITH RECURSIVE merged(id) AS (" + sealedPersonIDsSQL +
	" UNION SELECT p.id FROM main.personne p JOIN merged ON merged.id=p.fusionnee_dans_id) SELECT id FROM merged"

// sealedAddressesOfCardsSQL selects the addresses of the sealed cards, lower-case.
const sealedAddressesOfCardsSQL = "SELECT lower(valeur) FROM main.identite WHERE type='mail' AND personne_id IN (" +
	sealedCardsSQL + ")"

// sealedMemberSQL counts the sealed persons who would receive a message written in one chat: its current members, or
// everyone who appears in it when the source gives no member. A mail names its recipients itself.
func sealedMemberSQL() string {
	receivers := "SELECT personne_id, mail FROM main.canal_membre WHERE canal_id=? AND parti_le IS NULL " +
		"UNION ALL SELECT personne_id, mail FROM (" + channelParticipantsSQL("?") + ") WHERE NOT EXISTS " +
		"(SELECT 1 FROM main.canal_membre WHERE canal_id=?)"
	return "SELECT COUNT(*) FROM (" + receivers + ") r JOIN main.canal c ON c.id=? AND c.type IN ('" +
		core.ChannelTypeChat1a1 + "','" + core.ChannelTypeGroupChat + "','" + core.ChannelTypeTeam + "') " +
		"WHERE r.personne_id IN (" + sealedCardsSQL + ") OR lower(r.mail) IN (" + sealedAddressesOfCardsSQL + ")"
}

// SealedMemberOfChat reports whether a message written in this chat would reach a sealed person, whatever the call
// sees.
func (d *DB) SealedMemberOfChat(ctx context.Context, channelID int64) (bool, error) {
	return d.countsSome(ctx, sealedMemberSQL(), channelID, channelID, channelID, channelID, channelID, channelID)
}

// hiddenParticipantSQL counts the sealed persons named by one message or by its conversation.
const hiddenParticipantSQL = "SELECT COUNT(*) FROM (" +
	"SELECT personne_id, mail FROM main.message_destinataire WHERE message_id=? " +
	"UNION ALL SELECT cm.personne_id, cm.mail FROM main.canal_membre cm JOIN main.message m ON m.canal_id=cm.canal_id " +
	"WHERE m.id=? UNION ALL SELECT personne_id, NULL FROM main.message_reaction WHERE message_id=?) r " +
	"WHERE r.personne_id IN (" + sealedCardsSQL + ") OR lower(r.mail) IN (" + sealedAddressesOfCardsSQL + ")"

// HidesSealedParticipant reports whether the cut leaves a participant of a message out of what it shows. Never
// without a reach.
func (d *DB) HidesSealedParticipant(ctx context.Context, messageID int64) (bool, error) {
	if d.reach == nil {
		return false, nil
	}
	return d.countsSome(ctx, hiddenParticipantSQL, messageID, messageID, messageID)
}
