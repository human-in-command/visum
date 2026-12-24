// Read-time SQL conditions hiding derived text and containers of sealed persons (#695, #352). Every predicate
// builds on the single definition of a sealed person, conversation, or message in sealed_filter.go and never
// redefines "sealed" or binds a parameter. Readers in store wire these fragments so sealed entries and detached
// or dangling rows stay hidden without altering query parameter binding.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import "github.com/human-in-command/visum/internal/core"

// messageWakeupMotifsSQL lists the `reveil.motif` values tied to stored messages (excluding `point` and `sante`).
const messageWakeupMotifsSQL = "'" + core.WakeupOwner + "','" + core.WakeupAutoChannel + "','" +
	core.WakeupUrgent + "','" + core.WakeupIncoming + "','" + core.WakeupTopicToScope + "','relance'"

// sealedOnlyCaseIDsSQL selects the `dossier.id` values of sealed-only cases: cases linked to at least one
// sealed person or sealed message (via `dossier_personne`, `message`, or `journal`), with zero unsealed
// non-owner participants and zero unsealed messages. Shared multi-party cases are excluded so they remain
// visible.
func sealedOnlyCaseIDsSQL() string {
	return "SELECT sdc.id FROM main.dossier sdc WHERE (" +
		"EXISTS (SELECT 1 FROM main.dossier_personne sddp WHERE sddp.dossier_id=sdc.id " +
		"AND sddp.personne_id IN (" + sealedPersonIDsSQL + ")) " +
		"OR EXISTS (SELECT 1 FROM main.message sdm WHERE sdm.dossier_id=sdc.id AND " + sealedMessageCondition("sdm") + ") " +
		"OR EXISTS (SELECT 1 FROM main.journal sdj WHERE sdj.dossier_id=sdc.id AND (" +
		"COALESCE(sdj.personne_id,0) IN (" + sealedPersonIDsSQL + ") " +
		"OR EXISTS (SELECT 1 FROM main.journal_personne sdjp WHERE sdjp.journal_id=sdj.id " +
		"AND sdjp.personne_id IN (" + sealedPersonIDsSQL + "))))) " +
		"AND NOT EXISTS (SELECT 1 FROM main.dossier_personne sddpu JOIN main.personne sdp ON sdp.id=sddpu.personne_id " +
		"WHERE sddpu.dossier_id=sdc.id AND COALESCE(sdp.est_titulaire,0)=0 " +
		"AND sddpu.personne_id NOT IN (" + sealedPersonIDsSQL + ")) " +
		"AND NOT EXISTS (SELECT 1 FROM main.message sdmu WHERE sdmu.dossier_id=sdc.id " +
		"AND " + unsealedMessageCondition("sdmu") + ") " +
		"AND NOT EXISTS (SELECT 1 FROM main.journal sdju JOIN main.personne sdjup ON sdjup.id=sdju.personne_id " +
		"WHERE sdju.dossier_id=sdc.id AND COALESCE(sdjup.est_titulaire,0)=0 " +
		"AND sdju.personne_id NOT IN (" + sealedPersonIDsSQL + ")) " +
		"AND NOT EXISTS (SELECT 1 FROM main.journal sdj2 JOIN main.journal_personne sdjp2 ON sdjp2.journal_id=sdj2.id " +
		"JOIN main.personne sdjpp ON sdjpp.id=sdjp2.personne_id WHERE sdj2.dossier_id=sdc.id " +
		"AND COALESCE(sdjpp.est_titulaire,0)=0 AND sdjp2.personne_id NOT IN (" + sealedPersonIDsSQL + "))"
}

// sealedCaseCondition is true for a sealed-only `dossier` row (`alias` naming the table row), hiding cases
// that exist solely for sealed persons while keeping shared multi-party cases visible.
func sealedCaseCondition(alias string) string {
	return "(" + alias + ".id IN (" + sealedOnlyCaseIDsSQL() + "))"
}

// unsealedCaseCondition is true for a `dossier` row a read may show, excluding sealed-only cases.
func unsealedCaseCondition(alias string) string {
	return "NOT " + sealedCaseCondition(alias)
}

// ownNewTextCondition is true for a `proposition` or `preflight` row holding the owner's own new message to persons
// sealed for reading only (#914): it answers no message, and every sealed person it reaches, by the conversation or by
// also, was already sealed that way when it was written. It quotes nothing of them, and the owner must read it to
// approve it. Anything older, or about a full seal, stays hidden.
func ownNewTextCondition(alias, also string) string {
	reached := "sp.id IN (SELECT personne_id FROM (" + channelParticipantsSQL(alias+".canal_id") +
		") WHERE personne_id IS NOT NULL)" + also
	return "(" + alias + ".message_id IS NULL AND NOT EXISTS (SELECT 1 FROM main.personne sp WHERE sp.scelle_le " +
		"IS NOT NULL AND (sp.scelle_ecriture=0 OR datetime(" + alias + ".cree_le)<datetime(sp.scelle_le)) AND (" +
		reached + ")))"
}

// sealedProposalCondition is true for a `proposition` row belonging to a sealed conversation or attached to a
// sealed message, hiding derived draft text and judgment reasons for sealed targets.
func sealedProposalCondition(alias string) string {
	return "((COALESCE(" + alias + ".canal_id,0) IN (" + sealedChannelIDsSQL() + ") " +
		"OR EXISTS (SELECT 1 FROM main.message sdm WHERE sdm.id=" + alias + ".message_id " +
		"AND " + sealedMessageCondition("sdm") + ")) AND NOT " + ownNewTextCondition(alias, "") + ")"
}

// unsealedProposalCondition is true for a `proposition` row a read may show.
func unsealedProposalCondition(alias string) string {
	return "NOT " + sealedProposalCondition(alias)
}

// sealedPreflightCondition is true for a `preflight` row targeting a sealed conversation, attached to a sealed
// message, or naming a sealed person inside its JSON `destinataires` array, hiding quoted context, seen
// messages, and confirmed text.
func sealedPreflightCondition(alias string) string {
	named := "SELECT json_extract(sdje.value,'$.personne_id') FROM json_each(" + alias + ".destinataires) sdje"
	return "((COALESCE(" + alias + ".canal_id,0) IN (" + sealedChannelIDsSQL() + ") " +
		"OR EXISTS (SELECT 1 FROM main.message sdm WHERE sdm.id=" + alias + ".message_id " +
		"AND " + sealedMessageCondition("sdm") + ") " +
		"OR EXISTS (SELECT 1 FROM json_each(" + alias + ".destinataires) sdje " +
		"WHERE json_extract(sdje.value,'$.personne_id') IN (" + sealedPersonIDsSQL + "))) AND NOT " +
		ownNewTextCondition(alias, " OR sp.id IN ("+named+")") + ")"
}

// unsealedPreflightCondition is true for a `preflight` row a read may show.
func unsealedPreflightCondition(alias string) string {
	return "NOT " + sealedPreflightCondition(alias)
}

// sealedJournalCondition is true for a `journal` row linked to a sealed person (`personne_id` or
// `journal_personne`), a sealed message (`message_id`), or a sealed-only case (`dossier_id`), hiding stored
// log summaries of sealed interactions.
func sealedJournalCondition(alias string) string {
	return "(COALESCE(" + alias + ".personne_id,0) IN (" + sealedPersonIDsSQL + ") " +
		"OR EXISTS (SELECT 1 FROM main.journal_personne sdjp WHERE sdjp.journal_id=" + alias + ".id " +
		"AND sdjp.personne_id IN (" + sealedPersonIDsSQL + ")) " +
		"OR EXISTS (SELECT 1 FROM main.message sdm WHERE sdm.id=" + alias + ".message_id " +
		"AND " + sealedMessageCondition("sdm") + ") " +
		"OR COALESCE(" + alias + ".dossier_id,0) IN (" + sealedOnlyCaseIDsSQL() + "))"
}

// unsealedJournalCondition is true for a `journal` row a read may show.
func unsealedJournalCondition(alias string) string {
	return "NOT " + sealedJournalCondition(alias)
}

// sealedNoteCondition is true for a `note` row targeting a sealed person, a sealed conversation, a sealed-only
// case, or a missing/sealed message or attachment. Checking for an existing unsealed message or attachment
// ensures closed notes left dangling after message deletion stay hidden too.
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

// unsealedNoteCondition is true for a `note` row a read may show.
func unsealedNoteCondition(alias string) string {
	return "NOT " + sealedNoteCondition(alias)
}

// sealedStyleCondition is true for a `style_titulaire` row scoped to a sealed person or a sealed conversation,
// hiding style notes and quoted owner message examples tied to sealed contacts.
func sealedStyleCondition(alias string) string {
	return "(COALESCE(" + alias + ".personne_id,0) IN (" + sealedPersonIDsSQL + ") " +
		"OR COALESCE(" + alias + ".canal_id,0) IN (" + sealedChannelIDsSQL() + "))"
}

// unsealedStyleCondition is true for a `style_titulaire` row a read may show.
func unsealedStyleCondition(alias string) string {
	return "NOT " + sealedStyleCondition(alias)
}

// sealedWakeupCondition is true for a message-bearing `reveil` row (`motif` other than checkpoint or health)
// that has at least one `reveil_message` row and zero existing unsealed messages. Message-motif wake-ups
// created with no linked messages (e.g. a `relance` or `sujet_a_cadrer` with zero rows) stay visible, as do
// mixed wake-ups and non-message wake-ups. Its messages are read through the reach of the call, so a mixed wake-up
// whose only unsealed message is out of reach stays hidden; purge removes all-sealed wake-ups directly when deleting links.
func sealedWakeupCondition(alias string) string {
	return "(" + alias + ".motif IN (" + messageWakeupMotifsSQL + ") " +
		"AND EXISTS (SELECT 1 FROM reveil_message sdrm0 WHERE sdrm0.reveil_id=" + alias + ".id) " +
		"AND NOT EXISTS (SELECT 1 FROM reveil_message sdrm JOIN message sdm ON sdm.id=sdrm.message_id " +
		"WHERE sdrm.reveil_id=" + alias + ".id AND " + unsealedMessageCondition("sdm") + "))"
}

// unsealedWakeupCondition is true for a `reveil` row a read may show.
func unsealedWakeupCondition(alias string) string {
	return "NOT " + sealedWakeupCondition(alias)
}

// sealedSendCondition is true for an `envoi` row belonging to a sealed conversation, a sealed message, or a
// sealed proposal, hiding send records of sealed exchanges while keeping audit counts intact in the table.
func sealedSendCondition(alias string) string {
	return "(COALESCE(" + alias + ".canal_id,0) IN (" + sealedChannelIDsSQL() + ") " +
		"OR EXISTS (SELECT 1 FROM main.message sdm WHERE sdm.id=" + alias + ".message_id " +
		"AND " + sealedMessageCondition("sdm") + ") " +
		"OR EXISTS (SELECT 1 FROM main.proposition sdp WHERE sdp.id=" + alias + ".proposition_id " +
		"AND " + sealedProposalCondition("sdp") + "))"
}

// unsealedSendCondition is true for an `envoi` row a read may show.
func unsealedSendCondition(alias string) string {
	return "NOT " + sealedSendCondition(alias)
}

// sealedChannelCondition is true for a sealed `canal` row, hiding 1:1 chats with sealed persons and
// conversations whose non-owner participants are all sealed.
func sealedChannelCondition(alias string) string {
	return "(" + alias + ".id IN (" + sealedChannelIDsSQL() + "))"
}

// unsealedChannelCondition is true for a `canal` row a read may show.
func unsealedChannelCondition(alias string) string {
	return "NOT " + sealedChannelCondition(alias)
}
