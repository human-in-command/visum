// Sealed persons (#352, #721, #799): the fragments name their tables in `main`, since whether something is sealed
// is a fact of the whole database. Read through a key's reach, a sealed row would show.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import "github.com/human-in-command/visum/internal/core"

// sealedPersonIDsSQL selects the sealed persons.
const sealedPersonIDsSQL = "SELECT id FROM main.personne WHERE scelle_le IS NOT NULL"

// sealClosesDraftSQL is true for a sealed person `sp` whose seal hides a new message of the owner written at created:
// a full seal, or a seal of the reading set after the writing (#914).
func sealClosesDraftSQL(created string) string {
	return "sp.scelle_le IS NOT NULL AND (sp.scelle_ecriture=0 OR datetime(" + created + ")<datetime(sp.scelle_le))"
}

// ownerMailsSQL selects the addresses known to be the owner's, to tell the owner among the unresolved participants.
const (
	ownerIdentityMailsSQL = "WITH RECURSIVE owner_setting_addrs(addr, rest) AS (" +
		"SELECT '', COALESCE((SELECT valeur FROM main.reglage WHERE cle='adresses_titulaire'), '') || ',' " +
		"UNION ALL " +
		"SELECT trim(substr(rest, 1, instr(rest, ',') - 1)), substr(rest, instr(rest, ',') + 1) " +
		"FROM owner_setting_addrs WHERE instr(rest, ',') > 0) " +
		"SELECT lower(trim(oi.valeur)) FROM main.identite oi JOIN main.personne op ON op.id=oi.personne_id " +
		"WHERE op.est_titulaire=1 AND oi.type='mail' AND trim(COALESCE(oi.valeur,''))<>''"
	ownerMessageMailsSQL = "SELECT lower(trim(om.auteur_mail)) FROM main.message om " +
		"WHERE (om.de_titulaire=1 OR om.emetteur='titulaire') AND trim(COALESCE(om.auteur_mail,''))<>''"
	ownerAccountAndSettingMailsSQL = "SELECT lower(trim(oc.identifiant)) FROM main.compte oc " +
		"WHERE instr(oc.identifiant,'@')>0 AND trim(COALESCE(oc.identifiant,''))<>'' " +
		"UNION SELECT lower(addr) FROM owner_setting_addrs WHERE addr<>''"
	ownerMailsSQL      = ownerIdentityMailsSQL + " UNION " + ownerMessageMailsSQL + " UNION " + ownerAccountAndSettingMailsSQL
	ownerKnownMailsSQL = ownerIdentityMailsSQL + " UNION " + ownerAccountAndSettingMailsSQL
)

// channelParticipantsSQL selects who takes part in the channels whose id is in the given set: the members (departed
// ones included), the authors of the messages that are not the owner's, and the recipients of the mails.
func channelParticipantsSQL(channelSet string) string {
	return "SELECT canal_id, personne_id, mail FROM main.canal_membre WHERE canal_id IN (" + channelSet + ") " +
		"UNION ALL SELECT canal_id, auteur_personne_id, auteur_mail FROM main.message " +
		"WHERE de_titulaire=0 AND canal_id IN (" + channelSet + ") " +
		"UNION ALL SELECT pm.canal_id, pd.personne_id, pd.mail FROM main.message_destinataire pd " +
		"JOIN main.message pm ON pm.id=pd.message_id WHERE pd." + addressedRoles + " AND pm.canal_id IN (" + channelSet + ")"
}

// sealedCandidateChannelsSQL selects the channels where a sealed person appears at all, so that the participants of
// the other channels are never read.
const sealedCandidateChannelsSQL = "SELECT canal_id FROM main.canal_membre WHERE personne_id IN (" + sealedPersonIDsSQL + ") " +
	"UNION SELECT canal_id FROM main.message WHERE auteur_personne_id IN (" + sealedPersonIDsSQL + ") " +
	"UNION SELECT sm.canal_id FROM main.message_destinataire sd JOIN main.message sm ON sm.id=sd.message_id " +
	"WHERE sd." + addressedRoles + " AND sd.personne_id IN (" + sealedPersonIDsSQL + ")"

// sealedChannelIDsSQL selects the sealed conversations, the SQL form of sealedConversation. An unresolved participant
// that is not the owner counts as an unsealed one.
func sealedChannelIDsSQL() string {
	return "SELECT p.canal_id FROM (" + channelParticipantsSQL(sealedCandidateChannelsSQL) + ") p " +
		"JOIN main.canal pc ON pc.id=p.canal_id LEFT JOIN main.personne pe ON pe.id=p.personne_id " +
		"WHERE pc.type NOT IN ('" + core.ChannelNotes + "','" + core.ChannelAgenda + "') " +
		"AND COALESCE(pe.est_titulaire,0)=0 " +
		"AND NOT (p.personne_id IS NULL AND lower(COALESCE(p.mail,'')) IN (" + ownerMailsSQL + ")) " +
		"GROUP BY p.canal_id HAVING MAX(pe.scelle_le IS NOT NULL)=1 " +
		"AND (MAX(pc.type)='" + core.ChannelTypeChat1a1 + "' OR MIN(pe.scelle_le IS NOT NULL)=1)"
}

const (
	closedEventMessagesTable = "temp.visum_closed_event_message"
	sealedChannelsQuery      = "SELECT id FROM " + sealedChannelsTable
)

func sealedMessageCondition(alias string) string {
	return "(" + sealedMessageConditionOn(alias, sealedChannelsQuery) + " OR COALESCE(" + alias + ".id,0) IN (SELECT id FROM " +
		closedEventMessagesTable + "))"
}

// storedSealedMessageCondition is true for a sealed message, alias naming the `message` row of the query (the table name
// itself when the query gives it none). It takes no parameter.
func storedSealedMessageCondition(alias string) string {
	return sealedMessageConditionOn(alias, sealedChannelIDsSQL())
}

func sealedMessageConditionOn(alias, channelIDs string) string {
	return "(COALESCE(" + alias + ".auteur_personne_id,0) IN (" + sealedPersonIDsSQL + ") " +
		"OR COALESCE(" + alias + ".canal_id,0) IN (" + channelIDs + ") " +
		"OR (substr(" + alias + ".ref_message,1,4)='evt:' AND lower(COALESCE(" + alias + ".auteur_mail,'')) IN (" +
		"SELECT lower(valeur) FROM main.identite WHERE type='mail' AND personne_id IN (" + sealedPersonIDsSQL + "))))"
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
