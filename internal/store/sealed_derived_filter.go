// Hides derived text and containers of sealed persons (#695, #352). Every predicate builds on the one definition in
// sealed_filter.go, never redefines "sealed" and binds no parameter: readers keep their parameter binding.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import "github.com/human-in-command/visum/internal/core"

const messageWakeupMotifsSQL = "'" + core.WakeupOwner + "','" + core.WakeupAutoChannel + "','" +
	core.WakeupUrgent + "','" + core.WakeupIncoming + "','" + core.WakeupTopicToScope + "','relance'"

// Sealed-only: linked to a sealed person or message, with no unsealed non-owner participant and no unsealed message.
// Shared multi-party cases are excluded so that they stay visible.
func sealedOnlyCaseIDsSQL() string { return sealedOnlyCaseIDsOn(sealedMessageCondition) }

func sealedOnlyCaseIDsOn(sealedMessage func(alias string) string) string {
	return "SELECT sdc.id FROM main.dossier sdc WHERE (" +
		"EXISTS (SELECT 1 FROM main.dossier_personne sddp WHERE sddp.dossier_id=sdc.id " +
		"AND sddp.personne_id IN (" + sealedPersonIDsSQL + ")) " +
		"OR EXISTS (SELECT 1 FROM main.message sdm WHERE sdm.dossier_id=sdc.id AND " + sealedMessage("sdm") + ") " +
		"OR EXISTS (SELECT 1 FROM main.journal sdj WHERE sdj.dossier_id=sdc.id AND (" +
		"COALESCE(sdj.personne_id,0) IN (" + sealedPersonIDsSQL + ") " +
		"OR EXISTS (SELECT 1 FROM main.journal_personne sdjp WHERE sdjp.journal_id=sdj.id " +
		"AND sdjp.personne_id IN (" + sealedPersonIDsSQL + "))))) " +
		"AND NOT EXISTS (SELECT 1 FROM main.dossier_personne sddpu JOIN main.personne sdp ON sdp.id=sddpu.personne_id " +
		"WHERE sddpu.dossier_id=sdc.id AND COALESCE(sdp.est_titulaire,0)=0 " +
		"AND sddpu.personne_id NOT IN (" + sealedPersonIDsSQL + ")) " +
		"AND NOT EXISTS (SELECT 1 FROM main.message sdmu WHERE sdmu.dossier_id=sdc.id " +
		"AND NOT " + sealedMessage("sdmu") + ") " +
		"AND NOT EXISTS (SELECT 1 FROM main.journal sdju JOIN main.personne sdjup ON sdjup.id=sdju.personne_id " +
		"WHERE sdju.dossier_id=sdc.id AND COALESCE(sdjup.est_titulaire,0)=0 " +
		"AND sdju.personne_id NOT IN (" + sealedPersonIDsSQL + ")) " +
		"AND NOT EXISTS (SELECT 1 FROM main.journal sdj2 JOIN main.journal_personne sdjp2 ON sdjp2.journal_id=sdj2.id " +
		"JOIN main.personne sdjpp ON sdjpp.id=sdjp2.personne_id WHERE sdj2.dossier_id=sdc.id " +
		"AND COALESCE(sdjpp.est_titulaire,0)=0 AND sdjp2.personne_id NOT IN (" + sealedPersonIDsSQL + "))"
}

// Hides the cases that exist only for sealed persons; shared multi-party cases stay visible.
func sealedCaseCondition(alias string) string {
	return "(" + alias + ".id IN (" + sealedOnlyCaseIDsSQL() + "))"
}

func unsealedCaseCondition(alias string) string {
	return "NOT " + sealedCaseCondition(alias)
}

// The owner's own new message to persons sealed for reading only (#914): it quotes nothing of them, the owner must read
// it to approve it. It answers no message, and all it reaches (conversation or also) were sealed so when it was written.
// Anything older, or about a full seal, stays hidden.
func ownNewTextCondition(alias, also string) string {
	reached := "sp.id IN (SELECT personne_id FROM (" + channelParticipantsSQL(alias+".canal_id") +
		") WHERE personne_id IS NOT NULL)" + also
	return "(" + alias + ".message_id IS NULL AND NOT EXISTS (SELECT 1 FROM main.personne sp WHERE " +
		sealClosesDraftSQL(alias+".cree_le") + " AND (" + reached + ")))"
}

// A proposal on a sealed conversation or message is hidden: its draft text and judgment reasons derive from it.
func sealedProposalCondition(alias string) string {
	return "((COALESCE(" + alias + ".canal_id,0) IN (" + sealedChannelIDsSQL() + ") " +
		"OR EXISTS (SELECT 1 FROM main.message sdm WHERE sdm.id=" + alias + ".message_id " +
		"AND " + sealedMessageCondition("sdm") + ")) AND NOT " + ownNewTextCondition(alias, "") + ")"
}

func unsealedProposalCondition(alias string) string {
	return "NOT " + sealedProposalCondition(alias)
}

// Hidden when the conversation, the message or a JSON destinataires entry is sealed:
// the quoted context, the seen messages and the confirmed text would show it.
func sealedPreflightCondition(alias string) string {
	named := "SELECT json_extract(sdje.value,'$.personne_id') FROM json_each(" + alias + ".destinataires) sdje"
	return "((COALESCE(" + alias + ".canal_id,0) IN (" + sealedChannelIDsSQL() + ") " +
		"OR EXISTS (SELECT 1 FROM main.message sdm WHERE sdm.id=" + alias + ".message_id " +
		"AND " + sealedMessageCondition("sdm") + ") " +
		"OR EXISTS (SELECT 1 FROM json_each(" + alias + ".destinataires) sdje " +
		"WHERE json_extract(sdje.value,'$.personne_id') IN (" + sealedPersonIDsSQL + "))) AND NOT " +
		ownNewTextCondition(alias, " OR sp.id IN ("+named+")") + ")"
}

func unsealedPreflightCondition(alias string) string {
	return "NOT " + sealedPreflightCondition(alias)
}

// Hidden when tied to a sealed person, message or sealed-only case: the stored log summaries describe them.
func sealedJournalCondition(alias string) string {
	return "(COALESCE(" + alias + ".personne_id,0) IN (" + sealedPersonIDsSQL + ") " +
		"OR EXISTS (SELECT 1 FROM main.journal_personne sdjp WHERE sdjp.journal_id=" + alias + ".id " +
		"AND sdjp.personne_id IN (" + sealedPersonIDsSQL + ")) " +
		"OR EXISTS (SELECT 1 FROM main.message sdm WHERE sdm.id=" + alias + ".message_id " +
		"AND " + sealedMessageCondition("sdm") + ") " +
		"OR COALESCE(" + alias + ".dossier_id,0) IN (" + sealedOnlyCaseIDsSQL() + "))"
}

func unsealedJournalCondition(alias string) string {
	return "NOT " + sealedJournalCondition(alias)
}

// Requiring an existing unsealed message or attachment also hides the closed notes left dangling
// after a message deletion.
func sealedNoteCondition(alias string) string {
	return "((" + alias + ".objet_table='personne' AND " + alias + ".objet_id IN (" + sealedPersonIDsSQL + ")) " +
		"OR (" + alias + ".objet_table='canal' AND " + alias + ".objet_id IN (" + sealedChannelIDsSQL() + ")) " +
		"OR (" + alias + ".objet_table='dossier' AND " + alias + ".objet_id IN (" + sealedOnlyCaseIDsSQL() + ")) " +
		"OR (" + alias + ".objet_table='message' AND NOT EXISTS (" +
		"SELECT 1 FROM main.message sdm WHERE sdm.id=" + alias + ".objet_id AND " + unsealedMessageCondition("sdm") + ")) " +
		"OR (" + alias + ".objet_table='piece' AND NOT EXISTS (" +
		"SELECT 1 FROM main.piece sdpi JOIN main.message sdm ON sdm.id=sdpi.message_id " +
		"WHERE sdpi.id=" + alias + ".objet_id AND " + unsealedMessageCondition("sdm") + ")))"
}

func unsealedNoteCondition(alias string) string {
	return "NOT " + sealedNoteCondition(alias)
}

// A style note quotes owner messages: those scoped to a sealed person or conversation are hidden.
func sealedStyleCondition(alias string) string {
	return "(COALESCE(" + alias + ".personne_id,0) IN (" + sealedPersonIDsSQL + ") " +
		"OR COALESCE(" + alias + ".canal_id,0) IN (" + sealedChannelIDsSQL() + "))"
}

func unsealedStyleCondition(alias string) string {
	return "NOT " + sealedStyleCondition(alias)
}

// Checkpoint and health aside, hidden when it has linked messages and none is unsealed and within the call's reach.
// With no linked message (relance, sujet_a_cadrer) it stays visible; purge removes all-sealed ones with the links.
func sealedWakeupCondition(alias string) string {
	return "(" + alias + ".motif IN (" + messageWakeupMotifsSQL + ") " +
		"AND EXISTS (SELECT 1 FROM reveil_message sdrm0 WHERE sdrm0.reveil_id=" + alias + ".id) " +
		"AND NOT EXISTS (SELECT 1 FROM reveil_message sdrm JOIN message sdm ON sdm.id=sdrm.message_id " +
		"WHERE sdrm.reveil_id=" + alias + ".id AND " + unsealedMessageCondition("sdm") + "))"
}

func unsealedWakeupCondition(alias string) string {
	return "NOT " + sealedWakeupCondition(alias)
}

// Hides the send records of sealed exchanges on reads only: audit counts stay intact in the table.
func sealedSendCondition(alias string) string {
	return "(COALESCE(" + alias + ".canal_id,0) IN (" + sealedChannelIDsSQL() + ") " +
		"OR EXISTS (SELECT 1 FROM main.message sdm WHERE sdm.id=" + alias + ".message_id " +
		"AND " + sealedMessageCondition("sdm") + ") " +
		"OR EXISTS (SELECT 1 FROM main.proposition sdp WHERE sdp.id=" + alias + ".proposition_id " +
		"AND " + sealedProposalCondition("sdp") + "))"
}

func unsealedSendCondition(alias string) string {
	return "NOT " + sealedSendCondition(alias)
}

// Hides 1:1 chats with sealed persons and conversations whose non-owner participants are all sealed.
func sealedChannelCondition(alias string) string {
	return "(" + alias + ".id IN (" + sealedChannelIDsSQL() + "))"
}

func unsealedChannelCondition(alias string) string {
	return "NOT " + sealedChannelCondition(alias)
}
