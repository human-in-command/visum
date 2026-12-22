// Sealed persons, the single definition of a sealed stored message (#352). A message is sealed when its author is
// sealed (`personne.scelle_le` set), or when it belongs to a conversation whose non-owner members are all sealed, at
// least one: the owner's own messages there are sealed too. A group with one unsealed non-owner member keeps
// everything but the sealed person's own messages. This file holds the SQL fragments the reads use (and the purge
// will reuse) and the pure decision of the ingest; the ingest's reads live in sealed_ingest.go.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import "github.com/human-in-command/visum/internal/core"

// sealedPersonIDsSQL selects the sealed persons.
const sealedPersonIDsSQL = "SELECT id FROM personne WHERE scelle_le IS NOT NULL"

// ownerMailsSQL selects the addresses known to be the owner's, to tell the owner among the unresolved participants. It
// names `main.message`: under a client key's reach (#721) an address seen only out of the reach must still be known as
// the owner's, or a sealed conversation in reach would count an unsealed participant and show.
const ownerMailsSQL = "SELECT lower(oi.valeur) FROM identite oi JOIN personne op ON op.id=oi.personne_id " +
	"WHERE op.est_titulaire=1 AND oi.type='mail' " +
	"UNION SELECT lower(om.auteur_mail) FROM main.message om WHERE om.de_titulaire=1 AND om.auteur_mail IS NOT NULL"

// channelParticipantsSQL selects who takes part in the channels whose id is in the given set: the members (departed
// ones included), the authors of the messages that are not the owner's, and the recipients of the mails.
func channelParticipantsSQL(channelSet string) string {
	return "SELECT canal_id, personne_id, mail FROM canal_membre WHERE canal_id IN (" + channelSet + ") " +
		"UNION ALL SELECT canal_id, auteur_personne_id, auteur_mail FROM message " +
		"WHERE de_titulaire=0 AND canal_id IN (" + channelSet + ") " +
		"UNION ALL SELECT pm.canal_id, pd.personne_id, pd.mail FROM message_destinataire pd " +
		"JOIN message pm ON pm.id=pd.message_id WHERE pd." + addressedRoles + " AND pm.canal_id IN (" + channelSet + ")"
}

// sealedCandidateChannelsSQL selects the channels where a sealed person appears at all, so that the participants of
// the other channels are never read.
const sealedCandidateChannelsSQL = "SELECT canal_id FROM canal_membre WHERE personne_id IN (" + sealedPersonIDsSQL + ") " +
	"UNION SELECT canal_id FROM message WHERE auteur_personne_id IN (" + sealedPersonIDsSQL + ") " +
	"UNION SELECT sm.canal_id FROM message_destinataire sd JOIN message sm ON sm.id=sd.message_id " +
	"WHERE sd." + addressedRoles + " AND sd.personne_id IN (" + sealedPersonIDsSQL + ")"

// sealedChannelIDsSQL selects the sealed conversations, the SQL form of sealedConversation. An unresolved participant
// that is not the owner counts as an unsealed one.
func sealedChannelIDsSQL() string {
	return "SELECT p.canal_id FROM (" + channelParticipantsSQL(sealedCandidateChannelsSQL) + ") p " +
		"JOIN canal pc ON pc.id=p.canal_id LEFT JOIN personne pe ON pe.id=p.personne_id " +
		"WHERE pc.type NOT IN ('" + core.ChannelNotes + "','" + core.ChannelAgenda + "') " +
		"AND COALESCE(pe.est_titulaire,0)=0 " +
		"AND NOT (p.personne_id IS NULL AND lower(COALESCE(p.mail,'')) IN (" + ownerMailsSQL + ")) " +
		"GROUP BY p.canal_id HAVING MAX(pe.scelle_le IS NOT NULL)=1 " +
		"AND (MAX(pc.type)='" + core.ChannelTypeChat1a1 + "' OR MIN(pe.scelle_le IS NOT NULL)=1)"
}

// sealedMessageCondition is true for a sealed message, alias naming the `message` row of the query (the table name
// itself when the query gives it none). It takes no parameter.
func sealedMessageCondition(alias string) string {
	return "(COALESCE(" + alias + ".auteur_personne_id,0) IN (" + sealedPersonIDsSQL + ") " +
		"OR COALESCE(" + alias + ".canal_id,0) IN (" + sealedChannelIDsSQL() + "))"
}

// unsealedMessageCondition is true for a message a read may show.
func unsealedMessageCondition(alias string) string {
	return "NOT " + sealedMessageCondition(alias)
}

// readableMessageByIDSQL reads one message, no row when it is sealed.
func readableMessageByIDSQL() string {
	return "SELECT * FROM message WHERE id=? AND " + unsealedMessageCondition("message")
}

// sealedParticipant is one non-owner or owner participant of a conversation, as the ingest sees it.
type sealedParticipant struct {
	Owner  bool
	Sealed bool
}

// sealedConversation reports whether every message of a conversation is sealed: its non-owner participants are all
// sealed, at least one. A one-to-one chat holds a single one by nature, so a sealed one there is enough, whatever
// unresolved double stands beside it. The notes chat and the calendars are not conversations. Pure.
func sealedConversation(channelType string, participants []sealedParticipant) bool {
	if channelType == core.ChannelNotes || channelType == core.ChannelAgenda {
		return false
	}
	sealed, open := false, false
	for _, p := range participants {
		switch {
		case p.Owner:
		case p.Sealed:
			sealed = true
		default:
			open = true
		}
	}
	return sealed && (!open || channelType == core.ChannelTypeChat1a1)
}

// dropsSealedMessage is the ingest decision: a sealed message is dropped before insertion. Pure.
func dropsSealedMessage(authorSealed bool, channelType string, participants []sealedParticipant) bool {
	return authorSealed || sealedConversation(channelType, participants)
}
