// Every selection is materialized into a temp table before messages are deleted or detached (#695), and
// child rows go before parents so PRAGMA foreign_keys=ON always holds.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import "github.com/human-in-command/visum/internal/core"

const (
	purgedCases          = "(SELECT id FROM temp.seal_purge_case)"
	purgedProposals      = "(SELECT id FROM temp.seal_purge_proposal)"
	purgedPreflights     = "(SELECT id FROM temp.seal_purge_preflight)"
	purgedJournals       = "(SELECT id FROM temp.seal_purge_journal)"
	purgedNotes          = "(SELECT id FROM temp.seal_purge_note)"
	purgedStyles         = "(SELECT id FROM temp.seal_purge_style)"
	purgedWakeups        = "(SELECT id FROM temp.seal_purge_wakeup)"
	purgedBlankedWakeups = "(SELECT id FROM temp.seal_purge_wakeup_blank)"
)

// Binds the person id 3 times.
func purgeCaseSelectionSQL() string {
	return "CREATE TEMP TABLE seal_purge_case AS SELECT d.id AS id FROM dossier d " +
		"WHERE d.id IN (" + sealedOnlyCaseIDsOn(storedSealedMessageCondition) + ") AND (" +
		"EXISTS (SELECT 1 FROM dossier_personne dp WHERE dp.dossier_id=d.id AND dp.personne_id=?) " +
		"OR EXISTS (SELECT 1 FROM message m WHERE m.dossier_id=d.id AND m.id IN " + purgedMessages + ") " +
		"OR EXISTS (SELECT 1 FROM journal j WHERE j.dossier_id=d.id AND (" +
		"j.personne_id=? OR EXISTS (SELECT 1 FROM journal_personne jp WHERE jp.journal_id=j.id AND jp.personne_id=?) " +
		"OR j.message_id IN " + purgedMessages + ")))"
}

func purgeProposalSelectionSQL() string {
	return "CREATE TEMP TABLE seal_purge_proposal AS SELECT id FROM proposition " +
		"WHERE message_id IN " + purgedMessages + " OR canal_id IN " + purgedChannels
}

// Binds the person id twice.
func purgePreflightSelectionSQL() string {
	return "CREATE TEMP TABLE seal_purge_preflight AS SELECT id FROM preflight " +
		"WHERE message_id IN " + purgedMessages + " OR canal_id IN " + purgedChannels + " " +
		"OR EXISTS (SELECT 1 FROM json_each(destinataires) je WHERE json_extract(je.value,'$.personne_id')=?) " +
		"OR EXISTS (SELECT 1 FROM qualification_differee qd WHERE qd.preflight_id=preflight.id AND qd.personne_id=?)"
}

// Binds the person id twice.
func purgeJournalSelectionSQL() string {
	return "CREATE TEMP TABLE seal_purge_journal AS SELECT id FROM journal " +
		"WHERE personne_id=? OR EXISTS (SELECT 1 FROM journal_personne jp WHERE jp.journal_id=journal.id AND jp.personne_id=?) " +
		"OR message_id IN " + purgedMessages + " OR dossier_id IN " + purgedCases
}

// All note versions, closed ones included, are purged. Binds the person id once.
func purgeNoteSelectionSQL() string {
	return "CREATE TEMP TABLE seal_purge_note AS SELECT id FROM note " +
		"WHERE (objet_table='personne' AND objet_id=?) " +
		"OR (objet_table='canal' AND objet_id IN " + purgedChannels + ") " +
		"OR (objet_table='dossier' AND objet_id IN " + purgedCases + ") " +
		"OR (objet_table='proposition' AND objet_id IN " + purgedProposals + ") " +
		"OR (objet_table='journal' AND objet_id IN " + purgedJournals + ") " +
		"OR (objet_table='message' AND (objet_id IN " + purgedMessages +
		" OR NOT EXISTS (SELECT 1 FROM message m WHERE m.id=note.objet_id))) " +
		"OR (objet_table='piece' AND (objet_id IN " + purgedPieces +
		" OR NOT EXISTS (SELECT 1 FROM piece p WHERE p.id=note.objet_id)))"
}

// Binds the person id once.
func purgeStyleSelectionSQL() string {
	return "CREATE TEMP TABLE seal_purge_style AS SELECT id FROM style_titulaire " +
		"WHERE personne_id=? OR canal_id IN " + purgedChannels
}

func purgeWakeupSelectionSQL() string {
	return "CREATE TEMP TABLE seal_purge_wakeup AS SELECT r.id AS id FROM reveil r " +
		"WHERE r.motif IN (" + messageWakeupMotifsSQL + ") " +
		"AND EXISTS (SELECT 1 FROM reveil_message rm WHERE rm.reveil_id=r.id AND rm.message_id IN " + purgedMessages + ") " +
		"AND NOT EXISTS (SELECT 1 FROM reveil_message rm WHERE rm.reveil_id=r.id AND rm.message_id NOT IN " + purgedMessages + ")"
}

func purgeBlankedWakeupSelectionSQL() string {
	return "CREATE TEMP TABLE seal_purge_wakeup_blank AS SELECT r.id AS id FROM reveil r " +
		"WHERE EXISTS (SELECT 1 FROM reveil_message rm WHERE rm.reveil_id=r.id AND rm.message_id IN " + purgedMessages + ") " +
		"AND EXISTS (SELECT 1 FROM reveil_message rm WHERE rm.reveil_id=r.id AND rm.message_id NOT IN " + purgedMessages + ") " +
		"AND (r.detail IS NOT NULL OR r.notify_detail IS NOT NULL)"
}

func derivedSemanticObjectCondition() string {
	return "(objet_table='message' AND objet_id IN " + purgedMessages + ") " +
		"OR (objet_table='piece' AND objet_id IN " + purgedPieces + ") " +
		"OR (objet_table='proposition' AND objet_id IN " + purgedProposals + ") " +
		"OR (objet_table='journal' AND objet_id IN " + purgedJournals + ") " +
		"OR (objet_table='note' AND objet_id IN " + purgedNotes + ") " +
		"OR (objet_table='dossier' AND objet_id IN " + purgedCases + ") " +
		"OR (objet_table='style_titulaire' AND objet_id IN " + purgedStyles + ")"
}

func derivedLinkObjectCondition() string {
	return "(objet_table='message' AND objet_id IN " + purgedMessages + ") " +
		"OR (objet_table='piece' AND objet_id IN " + purgedPieces + ") " +
		"OR (objet_table='dossier' AND objet_id IN " + purgedCases + ") " +
		"OR (objet_table='proposition' AND objet_id IN " + purgedProposals + ") " +
		"OR (objet_table='journal' AND objet_id IN " + purgedJournals + ") " +
		"OR (objet_table='note' AND objet_id IN " + purgedNotes + ") " +
		"OR (objet_table='preflight' AND objet_id IN " + purgedPreflights + ") " +
		"OR (objet_table='style_titulaire' AND objet_id IN " + purgedStyles + ")"
}

func derivedHistoryCondition() string {
	purgedSends := "(SELECT id FROM envoi WHERE message_id IN " + purgedMessages +
		" OR proposition_id IN " + purgedProposals +
		" OR canal_id IN " + purgedChannels + ")"
	return "(table_nom='message' AND ligne_id IN " + purgedMessages + ") " +
		"OR (table_nom='message_claim' AND ligne_id IN " + purgedMessages + ") " +
		"OR (table_nom='piece' AND ligne_id IN " + purgedPieces + ") " +
		"OR (table_nom='canal' AND champ='titre' AND ligne_id IN " + purgedChannels + ") " +
		"OR (table_nom='proposition' AND ligne_id IN " + purgedProposals + ") " +
		"OR (table_nom='reponse_titulaire' AND ligne_id IN (SELECT id FROM reponse_titulaire WHERE proposition_id IN " + purgedProposals + ")) " +
		"OR (table_nom='preflight' AND ligne_id IN " + purgedPreflights + ") " +
		"OR (table_nom='journal' AND ligne_id IN " + purgedJournals + ") " +
		"OR (table_nom='note' AND ligne_id IN " + purgedNotes + ") " +
		"OR (table_nom='style_titulaire' AND ligne_id IN " + purgedStyles + ") " +
		"OR (table_nom='dossier' AND ligne_id IN " + purgedCases + ") " +
		"OR (table_nom='dossier_etat' AND ligne_id IN (SELECT id FROM dossier_etat WHERE dossier_id IN " + purgedCases + ")) " +
		"OR (table_nom='reveil' AND ligne_id IN " + purgedWakeups + ") " +
		"OR (table_nom='envoi' AND champ='destinataires_refuses' AND ligne_id IN " + purgedSends + ")"
}

func derivedRuleTargetsCondition() string {
	return "message_id IN " + purgedMessages + " OR dossier_id IN " + purgedCases
}

func derivedOrphanedRulesCondition() string {
	return "retiree_le IS NULL AND id IN (SELECT rule_id FROM rule_target WHERE " + derivedRuleTargetsCondition() + ") " +
		"AND id NOT IN (SELECT rule_id FROM rule_target WHERE (message_id IS NULL OR message_id NOT IN " + purgedMessages +
		") AND (dossier_id IS NULL OR dossier_id NOT IN " + purgedCases + "))"
}

// Runs before the `message` and `dossier` rows go.
func purgeDerivedPreMessageSteps() []purgeStep {
	return []purgeStep{
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.Wakeups }, "reveil", "id IN "+purgedWakeups),
		{count: func(c *core.SealPurgeCounts) *int64 { return &c.BlankedWakeups },
			countSQL: "SELECT COUNT(*) FROM reveil WHERE id IN " + purgedBlankedWakeups,
			apply:    []string{"UPDATE reveil SET detail=NULL, notify_detail=NULL WHERE id IN " + purgedBlankedWakeups}},
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.DeferredQualifications },
			"qualification_differee", "preflight_id IN "+purgedPreflights),
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.Preflights }, "preflight", "id IN "+purgedPreflights),
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.ProposalAnswers },
			"reponse_titulaire", "proposition_id IN "+purgedProposals),
		deleteStep(nil, "rule_shown", "proposition_id IN "+purgedProposals),
		{apply: []string{"UPDATE envoi SET proposition_id=NULL WHERE proposition_id IN " + purgedProposals}},
		detachStep(func(c *core.SealPurgeCounts) *int64 { return &c.DetachedSends }, "envoi", "message_id"),
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.Proposals }, "proposition", "id IN "+purgedProposals),
		deleteStep(nil, "journal_personne", "journal_id IN "+purgedJournals),
		{apply: []string{"UPDATE lecon SET journal_id=NULL WHERE journal_id IN " + purgedJournals}},
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.LogEntries }, "journal", "id IN "+purgedJournals),
		{apply: []string{"UPDATE note SET remplace_id=NULL WHERE id IN " + purgedNotes + " OR remplace_id IN " + purgedNotes}},
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.Notes }, "note", "id IN "+purgedNotes),
		{apply: []string{"UPDATE style_titulaire SET remplace_id=NULL WHERE id IN " + purgedStyles + " OR remplace_id IN " + purgedStyles}},
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.Styles }, "style_titulaire", "id IN "+purgedStyles),
	}
}

// Runs after messages and derived objects are cleared.
func purgeDerivedCaseSteps() []purgeStep {
	return []purgeStep{
		{apply: []string{"UPDATE message SET dossier_id=NULL WHERE dossier_id IN " + purgedCases}},
		{apply: []string{"UPDATE evenement SET dossier_id=NULL WHERE dossier_id IN " + purgedCases}},
		deleteStep(nil, "dossier_etat", "dossier_id IN "+purgedCases),
		deleteStep(nil, "dossier_personne", "dossier_id IN "+purgedCases),
		deleteStep(func(c *core.SealPurgeCounts) *int64 { return &c.Cases }, "dossier", "id IN "+purgedCases),
	}
}
