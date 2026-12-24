// The SQL of the purge of a sealed person's messages and derived stores (#668, #695), built by pure
// functions: selections materialized once before anything changes, and ordered steps so foreign keys hold.
// What "sealed" means stays in sealed_filter.go and sealed_derived_filter.go.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import "github.com/human-in-command/visum/internal/core"

// The selected messages, attachments, and sealed conversations of the person.
const (
	purgedMessages = "(SELECT id FROM temp.seal_purge)"
	purgedPieces   = "(SELECT id FROM piece WHERE message_id IN " + purgedMessages + ")"
	purgedChannels = "(SELECT id FROM temp.seal_purge_channel)"
	purgedLists    = "(SELECT id FROM temp.seal_purge_list)"
)

// purgeDropSQL drops all temporary selections materialized by selectPurge.
var purgeDropSQL = []string{
	"DROP TABLE temp.seal_purge_wakeup_blank",
	"DROP TABLE temp.seal_purge_wakeup",
	"DROP TABLE temp.seal_purge_style",
	"DROP TABLE temp.seal_purge_note",
	"DROP TABLE temp.seal_purge_journal",
	"DROP TABLE temp.seal_purge_preflight",
	"DROP TABLE temp.seal_purge_proposal",
	"DROP TABLE temp.seal_purge_case",
	"DROP TABLE temp.seal_purge_channel",
	"DROP TABLE temp.seal_purge_list",
	"DROP TABLE temp.seal_purge",
}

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

// purgeChannelSelectionSQL selects all sealed conversations the person takes part in (every channel type, titled
// or not). It takes the person id once.
func purgeChannelSelectionSQL() string {
	return "CREATE TEMP TABLE seal_purge_channel AS SELECT id FROM canal WHERE " +
		"id IN (" + sealedChannelIDsSQL() + ") AND id IN (" + personChannelsSQL() + ")"
}

// purgeListSelectionSQL selects the mailing lists the purged mails name, while their message_mail rows still say so.
func purgeListSelectionSQL() string {
	return "CREATE TEMP TABLE seal_purge_list AS SELECT DISTINCT mail_list_id AS id FROM message_mail " +
		"WHERE mail_list_id IS NOT NULL AND message_id IN " + purgedMessages
}

// purgeSelectionSpec is one temp selection created before any counts or deletions run.
type purgeSelectionSpec struct {
	name string
	sql  string
	args []any
}

// purgeSelections lists all temp selections in dependency order for personID.
func purgeSelections(personID int64) []purgeSelectionSpec {
	return []purgeSelectionSpec{
		{"sealed messages", purgeSelectionSQL(), []any{personID, personID}},
		{"sealed conversations", purgeChannelSelectionSQL(), []any{personID}},
		{"named mailing lists", purgeListSelectionSQL(), nil},
		{"sealed-only cases", purgeCaseSelectionSQL(), []any{personID, personID, personID}},
		{"derived proposals", purgeProposalSelectionSQL(), nil},
		{"derived pre-flights", purgePreflightSelectionSQL(), []any{personID, personID}},
		{"derived log entries", purgeJournalSelectionSQL(), []any{personID, personID}},
		{"derived notes", purgeNoteSelectionSQL(), []any{personID}},
		{"derived styles", purgeStyleSelectionSQL(), []any{personID}},
		{"all-purged wake-ups", purgeWakeupSelectionSQL(), nil},
		{"mixed wake-ups", purgeBlankedWakeupSelectionSQL(), nil},
	}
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

// purgeSteps lists the stores in foreign-key order: child rows and history go before parents, and self-references
// are cleared before deletion.
func purgeSteps() []purgeStep {
	orphanedRules := derivedOrphanedRulesCondition()
	semanticObjects := derivedSemanticObjectCondition()
	ofMessage := "message_id IN " + purgedMessages

	steps := []purgeStep{
		{count: func(c *core.SealPurgeCounts) *int64 { return &c.WithdrawnRules },
			countSQL: "SELECT COUNT(*) FROM rule WHERE " + orphanedRules,
			apply:    []string{"UPDATE rule SET retiree_le=? WHERE " + orphanedRules}, takesNow: true},
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.RuleTargets }, "rule_target",
			derivedRuleTargetsCondition()),
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.HistoryEntries }, "historique",
			derivedHistoryCondition()),
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.SemanticEntries }, "embedding", semanticObjects),
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.SemanticEntries }, "embedding_passage",
			semanticObjects),
		deleteStep(nil, "embedding_objet", semanticObjects),
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.Links }, "lien", derivedLinkObjectCondition()),
		{count: func(c *core.SealPurgeCounts) *int64 { return &c.DownloadedAttachments },
			countSQL: "SELECT COUNT(*) FROM piece WHERE lue_le IS NOT NULL AND " + ofMessage},
		{count: func(c *core.SealPurgeCounts) *int64 { return &c.UntrackedAttachments },
			countSQL: "SELECT COUNT(*) FROM piece WHERE lue_le IS NOT NULL AND " + ofMessage +
				" AND NOT EXISTS (SELECT 1 FROM piece_fichier WHERE piece_id=piece.id)"},
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.RecordedAttachmentFiles }, "piece_fichier",
			"piece_id IN "+purgedPieces),
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.Attachments }, "piece", ofMessage),
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.Recipients }, "message_destinataire", ofMessage),
		deleteStep(nil, "message_mail", ofMessage),
		deleteStep(nil, "mail_mark", ofMessage),
		deleteStep(nil, "message_claim", ofMessage),
		deleteStep(nil, "message_key_follow", ofMessage),
		// A list only a purged mail named goes with it.
		deleteStep(nil, "mail_list", "id IN "+purgedLists+
			" AND id NOT IN (SELECT mail_list_id FROM message_mail WHERE mail_list_id IS NOT NULL)"),
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.Reactions }, "message_reaction", ofMessage),
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.StatusEntries }, "message_statut", ofMessage),
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.WakeupLinks }, "reveil_message", ofMessage),
	}
	steps = append(steps, purgeDerivedPreMessageSteps()...)
	steps = append(steps,
		purgeStep{count: func(c *core.SealPurgeCounts) *int64 { return &c.DetachedReplies },
			countSQL: "SELECT COUNT(*) FROM message WHERE repond_a_id IN " + purgedMessages +
				" AND id NOT IN " + purgedMessages,
			apply: []string{"UPDATE message SET repond_a_id=NULL WHERE repond_a_id IN " + purgedMessages}},
		// The index holds no copy of its own (external content): it is told each text while the row still exists,
		// then merged so the removed terms leave its segments.
		purgeStep{count: func(c *core.SealPurgeCounts) *int64 { return &c.FullTextEntries },
			countSQL: "SELECT COUNT(*) FROM message WHERE id IN " + purgedMessages,
			apply: []string{"INSERT INTO message_fts (message_fts, rowid, objet, corps_texte) " +
				"SELECT 'delete', id, objet, corps_texte FROM message WHERE id IN " + purgedMessages,
				"INSERT INTO message_fts (message_fts) VALUES ('optimize')"}},
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.Messages }, "message", "id IN "+purgedMessages),
	)
	steps = append(steps, purgeDerivedCaseSteps()...)
	steps = append(steps, purgeStep{
		count:    func(c *core.SealPurgeCounts) *int64 { return &c.ConversationTitles },
		countSQL: "SELECT COUNT(*) FROM canal WHERE id IN " + purgedChannels + " AND titre IS NOT NULL",
		apply:    []string{"UPDATE canal SET titre=NULL WHERE id IN " + purgedChannels + " AND titre IS NOT NULL"},
	})
	return steps
}
