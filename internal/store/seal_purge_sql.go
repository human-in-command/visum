// The SQL of the purge of a sealed person's messages (#668), built by pure functions: the selection of the
// messages, materialized once before anything changes, and one step per store that holds them or points at them.
// What "sealed" means stays in sealed_filter.go; the selection only narrows it to the named person.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import "github.com/human-in-command/visum/internal/core"

// The selected messages and the mail conversations whose title (the subject) goes, and the ids read from them.
const (
	purgedMessages = "(SELECT id FROM temp.seal_purge)"
	purgedPieces   = "(SELECT id FROM piece WHERE message_id IN " + purgedMessages + ")"
	purgedTitles   = "(SELECT id FROM temp.seal_purge_channel)"
)

// purgeDropSQL drops the temporary selections.
var purgeDropSQL = []string{"DROP TABLE temp.seal_purge", "DROP TABLE temp.seal_purge_channel"}

// personChannelsSQL selects the conversations one person takes part in; it takes the person id once.
func personChannelsSQL() string {
	return "SELECT tp.canal_id FROM (" + channelParticipantsSQL("SELECT id FROM canal") + ") tp WHERE tp.personne_id=?"
}

// purgeSelectionSQL selects the sealed messages of one person: those they wrote, and those of the sealed
// conversations they take part in. It takes the person id twice.
func purgeSelectionSQL() string {
	return "CREATE TEMP TABLE seal_purge AS SELECT m.id AS id FROM message m WHERE " + sealedMessageCondition("m") +
		" AND (COALESCE(m.auteur_personne_id,0)=? OR (m.canal_id IN (" + sealedChannelIDsSQL() + ") " +
		"AND m.canal_id IN (" + personChannelsSQL() + ")))"
}

// purgeTitleSelectionSQL selects the sealed mail conversations of one person that still carry a title. It takes the
// person id once.
func purgeTitleSelectionSQL() string {
	return "CREATE TEMP TABLE seal_purge_channel AS SELECT id FROM canal WHERE type='" + core.ChannelMail + "' " +
		"AND titre IS NOT NULL AND id IN (" + sealedChannelIDsSQL() + ") AND id IN (" + personChannelsSQL() + ")"
}

// purgedFilePathsSQL lists the recorded attachment paths of the purged messages, in insertion order.
func purgedFilePathsSQL() string {
	return "SELECT chemin FROM piece_fichier WHERE piece_id IN " + purgedPieces + " ORDER BY id"
}

// purgeStep is one store of the purge: the count it announces and the statements that carry it out.
type purgeStep struct {
	count    func(*core.SealPurgeCounts) *int64 // nil: nothing announced
	countSQL string
	apply    []string
	takesNow bool // every apply statement binds the instant of the call
}

// deleteStep counts and deletes the rows of table matching where.
func deleteStep(count func(*core.SealPurgeCounts) *int64, table, where string) purgeStep {
	return purgeStep{count: count, countSQL: "SELECT COUNT(*) FROM " + table + " WHERE " + where,
		apply: []string{"DELETE FROM " + table + " WHERE " + where}}
}

// detachStep counts the rows pointing at a purged message and empties the pointer: the row has its own meaning.
func detachStep(count func(*core.SealPurgeCounts) *int64, table, column string) purgeStep {
	where := column + " IN " + purgedMessages
	return purgeStep{count: count, countSQL: "SELECT COUNT(*) FROM " + table + " WHERE " + where,
		apply: []string{"UPDATE " + table + " SET " + column + "=NULL WHERE " + where}}
}

// objectCondition matches the rows that name a purged message or one of its attachments by table and id.
const objectCondition = "((objet_table='message' AND objet_id IN " + purgedMessages + ") " +
	"OR (objet_table='piece' AND objet_id IN " + purgedPieces + "))"

// purgeSteps lists the stores in the order they are emptied: what reads `piece` or `message` comes before the rows
// of those tables go.
func purgeSteps() []purgeStep {
	// A rule left without any target would apply everywhere (core.RuleIsGeneral): it is withdrawn instead.
	orphanedRules := "retiree_le IS NULL AND id IN (SELECT rule_id FROM rule_target WHERE message_id IN " +
		purgedMessages + ") AND id NOT IN (SELECT rule_id FROM rule_target WHERE message_id IS NULL " +
		"OR message_id NOT IN " + purgedMessages + ")"
	openNotes := "valide_au IS NULL AND " + objectCondition
	history := "(table_nom='message' AND ligne_id IN " + purgedMessages + ") " +
		"OR (table_nom='piece' AND ligne_id IN " + purgedPieces + ") " +
		"OR (table_nom='canal' AND champ='titre' AND ligne_id IN " + purgedTitles + ")"
	ofMessage := "message_id IN " + purgedMessages

	return []purgeStep{
		{count: func(c *core.SealPurgeCounts) *int64 { return &c.WithdrawnRules },
			countSQL: "SELECT COUNT(*) FROM rule WHERE " + orphanedRules,
			apply:    []string{"UPDATE rule SET retiree_le=? WHERE " + orphanedRules}, takesNow: true},
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.RuleTargets }, "rule_target", ofMessage),
		{count: func(c *core.SealPurgeCounts) *int64 { return &c.ClosedNotes },
			countSQL: "SELECT COUNT(*) FROM note WHERE " + openNotes,
			apply:    []string{"UPDATE note SET valide_au=? WHERE " + openNotes}, takesNow: true},
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.HistoryEntries }, "historique", history),
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.SemanticEntries }, "embedding", objectCondition),
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.SemanticEntries }, "embedding_passage",
			objectCondition),
		deleteStep(nil, "embedding_objet", objectCondition),
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.Links }, "lien", objectCondition),
		{count: func(c *core.SealPurgeCounts) *int64 { return &c.DownloadedAttachments },
			countSQL: "SELECT COUNT(*) FROM piece WHERE lue_le IS NOT NULL AND " + ofMessage},
		{count: func(c *core.SealPurgeCounts) *int64 { return &c.UntrackedAttachments },
			countSQL: "SELECT COUNT(*) FROM piece WHERE lue_le IS NOT NULL AND " + ofMessage +
				" AND NOT EXISTS (SELECT 1 FROM piece_fichier WHERE piece_id=piece.id)"},
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.RecordedAttachmentFiles }, "piece_fichier",
			"piece_id IN "+purgedPieces),
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.Attachments }, "piece", ofMessage),
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.Recipients }, "message_destinataire", ofMessage),
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.Reactions }, "message_reaction", ofMessage),
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.StatusEntries }, "message_statut", ofMessage),
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.WakeupLinks }, "reveil_message", ofMessage),
		{count: func(c *core.SealPurgeCounts) *int64 { return &c.DetachedReplies },
			countSQL: "SELECT COUNT(*) FROM message WHERE repond_a_id IN " + purgedMessages +
				" AND id NOT IN " + purgedMessages,
			apply: []string{"UPDATE message SET repond_a_id=NULL WHERE repond_a_id IN " + purgedMessages}},
		detachStep(func(c *core.SealPurgeCounts) *int64 { return &c.DetachedLogEntries }, "journal", "message_id"),
		detachStep(func(c *core.SealPurgeCounts) *int64 { return &c.DetachedProposals }, "proposition", "message_id"),
		detachStep(func(c *core.SealPurgeCounts) *int64 { return &c.DetachedPreflights }, "preflight", "message_id"),
		detachStep(func(c *core.SealPurgeCounts) *int64 { return &c.DetachedSends }, "envoi", "message_id"),
		// The index holds no copy of its own (external content): it is told each text while the row still exists,
		// then merged so the removed terms leave its segments.
		{count: func(c *core.SealPurgeCounts) *int64 { return &c.FullTextEntries },
			countSQL: "SELECT COUNT(*) FROM message WHERE id IN " + purgedMessages,
			apply: []string{"INSERT INTO message_fts (message_fts, rowid, objet, corps_texte) " +
				"SELECT 'delete', id, objet, corps_texte FROM message WHERE id IN " + purgedMessages,
				"INSERT INTO message_fts (message_fts) VALUES ('optimize')"}},
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.Messages }, "message", "id IN "+purgedMessages),
		{count: func(c *core.SealPurgeCounts) *int64 { return &c.ConversationTitles },
			countSQL: "SELECT COUNT(*) FROM canal WHERE id IN " + purgedTitles,
			apply:    []string{"UPDATE canal SET titre=NULL WHERE id IN " + purgedTitles}},
	}
}
