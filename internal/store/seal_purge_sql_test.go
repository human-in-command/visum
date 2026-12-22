// Pure SQL-text tests for person seal --purge (#668, #695): parameter counts, materialized selections,
// foreign-key / self-reference ordering, and count coverage. No database.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestPurgeSelectionsAndDrops(t *testing.T) {
	specs := purgeSelections(42)
	if len(specs) != len(purgeDropSQL) {
		t.Fatalf("%d selections vs %d drops", len(specs), len(purgeDropSQL))
	}
	created := map[string]int{}
	for i, s := range specs {
		if !strings.HasPrefix(s.sql, "CREATE TEMP TABLE seal_purge") {
			t.Errorf("%s: does not create temp.seal_purge* table: %s", s.name, s.sql)
		}
		if got, want := strings.Count(s.sql, "?"), len(s.args); got != want {
			t.Errorf("%s: %d SQL parameters, want %d", s.name, got, want)
		}
		table := strings.Fields(strings.TrimPrefix(s.sql, "CREATE TEMP TABLE "))[0]
		created[table] = i
	}
	for _, drop := range purgeDropSQL {
		table := strings.TrimPrefix(drop, "DROP TABLE temp.")
		if _, ok := created[table]; !ok {
			t.Errorf("drop %q has no matching selection", drop)
		}
	}
	if !strings.Contains(purgeSelectionSQL(), sealedMessageCondition("m")+" AND (") {
		t.Error("message selection must reuse sealedMessageCondition")
	}
	if !strings.Contains(purgeChannelSelectionSQL(), sealedChannelIDsSQL()) {
		t.Error("channel selection must reuse sealedChannelIDsSQL")
	}
	if strings.Contains(purgeChannelSelectionSQL(), core.ChannelMail) {
		t.Error("channel selection must cover all sealed conversation types, not only mail")
	}
	if !strings.Contains(purgeCaseSelectionSQL(), sealedOnlyCaseIDsSQL()) {
		t.Error("case selection must reuse sealedOnlyCaseIDsSQL")
	}
	if created["seal_purge"] >= created["seal_purge_case"] ||
		created["seal_purge_case"] >= created["seal_purge_journal"] ||
		created["seal_purge_case"] >= created["seal_purge_note"] ||
		created["seal_purge_proposal"] >= created["seal_purge_note"] ||
		created["seal_purge_journal"] >= created["seal_purge_note"] ||
		created["seal_purge_channel"] >= created["seal_purge_proposal"] ||
		created["seal_purge_channel"] >= created["seal_purge_preflight"] ||
		created["seal_purge_channel"] >= created["seal_purge_style"] {
		t.Errorf("selection dependency order violated: %+v", created)
	}
}

func TestDerivedLinkAndNoteSelectionsCoverDerivedStores(t *testing.T) {
	linkWhere := derivedLinkObjectCondition()
	for _, want := range []string{
		"objet_table='message' AND objet_id IN " + purgedMessages,
		"objet_table='piece' AND objet_id IN " + purgedPieces,
		"objet_table='dossier' AND objet_id IN " + purgedCases,
		"objet_table='proposition' AND objet_id IN " + purgedProposals,
		"objet_table='journal' AND objet_id IN " + purgedJournals,
		"objet_table='note' AND objet_id IN " + purgedNotes,
		"objet_table='preflight' AND objet_id IN " + purgedPreflights,
		"objet_table='style_titulaire' AND objet_id IN " + purgedStyles,
	} {
		if !strings.Contains(linkWhere, want) {
			t.Errorf("derivedLinkObjectCondition lacks %q: %s", want, linkWhere)
		}
	}
	noteSQL := purgeNoteSelectionSQL()
	for _, want := range []string{
		"objet_table='proposition' AND objet_id IN " + purgedProposals,
		"objet_table='journal' AND objet_id IN " + purgedJournals,
	} {
		if !strings.Contains(noteSQL, want) {
			t.Errorf("purgeNoteSelectionSQL lacks %q: %s", want, noteSQL)
		}
	}
}

// Every statement of the purge is bounded by a selection, never a whole table, and binds what it says it binds.
func TestPurgeStepsStayInsideTheSelection(t *testing.T) {
	for _, step := range purgeSteps() {
		if step.count != nil && strings.Count(step.countSQL, "?") != 0 {
			t.Errorf("countSQL must bind 0 parameters: %s", step.countSQL)
		}
		for _, statement := range step.apply {
			if !strings.Contains(statement, "temp.seal_purge") && !strings.HasSuffix(statement, "VALUES ('optimize')") {
				t.Errorf("unbounded statement: %s", statement)
			}
			want := 0
			if step.takesNow {
				want = 1
			}
			if got := strings.Count(statement, "?"); got != want {
				t.Errorf("%d parameters, want %d: %s", got, want, statement)
			}
		}
	}
}

// Child rows, history rows, and self-references are cleared before parent deletions so PRAGMA foreign_keys=ON holds.
func TestPurgeStepsOrder(t *testing.T) {
	position := map[string]int{}
	index := 0
	for _, step := range purgeSteps() {
		for _, statement := range step.apply {
			position[strings.Split(statement, " WHERE ")[0]] = index
			if strings.Contains(statement, "'delete'") {
				position["fts"] = index
			}
			index++
		}
	}
	mustPrecede := func(earlier, later string) {
		t.Helper()
		a, okA := position[earlier]
		b, okB := position[later]
		if !okA || !okB || a >= b {
			t.Errorf("%q (pos %d, ok=%v) must run before %q (pos %d, ok=%v)", earlier, a, okA, later, b, okB)
		}
	}

	// History goes while child IDs (reponse_titulaire, dossier_etat) are still readable.
	for _, parent := range []string{
		"DELETE FROM reponse_titulaire", "DELETE FROM dossier_etat", "DELETE FROM proposition",
		"DELETE FROM preflight", "DELETE FROM journal", "DELETE FROM note",
		"DELETE FROM style_titulaire", "DELETE FROM dossier", "DELETE FROM reveil",
		"DELETE FROM piece", "DELETE FROM message",
	} {
		mustPrecede("DELETE FROM historique", parent)
	}

	// Rules withdrawn before rule_target deleted; rule_target before message and dossier.
	mustPrecede("UPDATE rule SET retiree_le=?", "DELETE FROM rule_target")
	mustPrecede("DELETE FROM rule_target", "DELETE FROM message")
	mustPrecede("DELETE FROM rule_target", "DELETE FROM dossier")

	// Attachments, messages, wake-ups.
	mustPrecede("DELETE FROM piece_fichier", "DELETE FROM piece")
	mustPrecede("DELETE FROM piece", "DELETE FROM message")
	mustPrecede("DELETE FROM reveil_message", "DELETE FROM reveil")
	mustPrecede("DELETE FROM reveil_message", "DELETE FROM message")

	// Derived stores before parents and before message/dossier.
	mustPrecede("DELETE FROM qualification_differee", "DELETE FROM preflight")
	mustPrecede("DELETE FROM preflight", "DELETE FROM message")
	mustPrecede("DELETE FROM reponse_titulaire", "DELETE FROM proposition")
	mustPrecede("DELETE FROM rule_shown", "DELETE FROM proposition")
	mustPrecede("UPDATE envoi SET proposition_id=NULL", "DELETE FROM proposition")
	mustPrecede("DELETE FROM proposition", "DELETE FROM message")
	mustPrecede("DELETE FROM journal_personne", "DELETE FROM journal")
	mustPrecede("UPDATE lecon SET journal_id=NULL", "DELETE FROM journal")
	mustPrecede("DELETE FROM journal", "DELETE FROM message")
	mustPrecede("DELETE FROM journal", "DELETE FROM dossier")

	// Self-referential FKs cleared before deleting note and style_titulaire.
	mustPrecede("UPDATE note SET remplace_id=NULL", "DELETE FROM note")
	mustPrecede("DELETE FROM note", "DELETE FROM message")
	mustPrecede("DELETE FROM note", "DELETE FROM dossier")
	mustPrecede("UPDATE style_titulaire SET remplace_id=NULL", "DELETE FROM style_titulaire")

	// Message children & FTS before message; message & case children before dossier.
	for _, earlier := range []string{
		"fts", "DELETE FROM message_statut", "DELETE FROM message_destinataire",
		"DELETE FROM message_reaction", "DELETE FROM message_claim", "UPDATE envoi SET message_id=NULL",
		"UPDATE message SET repond_a_id=NULL",
	} {
		mustPrecede(earlier, "DELETE FROM message")
	}
	for _, earlier := range []string{
		"DELETE FROM lien", "DELETE FROM embedding", "DELETE FROM embedding_passage", "DELETE FROM embedding_objet",
		"DELETE FROM message", "UPDATE message SET dossier_id=NULL", "UPDATE evenement SET dossier_id=NULL",
		"DELETE FROM dossier_etat", "DELETE FROM dossier_personne",
	} {
		mustPrecede(earlier, "DELETE FROM dossier")
	}
}

// The claim on a purged message goes with it, and so does its journal line, keyed by the message id.
func TestPurgeCoversTheMessageClaim(t *testing.T) {
	want := "table_nom='message_claim' AND ligne_id IN " + purgedMessages
	if !strings.Contains(derivedHistoryCondition(), want) {
		t.Errorf("derivedHistoryCondition lacks %q", want)
	}
}

func TestPurgedFilePathsSQL(t *testing.T) {
	query := purgedFilePathsSQL()
	if !strings.Contains(query, "FROM piece_fichier") || !strings.Contains(query, "temp.seal_purge") {
		t.Errorf("purged file paths query must stay inside the purge selection: %s", query)
	}
	if got := strings.Count(query, "?"); got != 0 {
		t.Errorf("purged file paths query takes %d parameters, want 0", got)
	}
}

// Every count of the answer is fed by one step, so none is announced without being carried out.
func TestPurgeStepsFeedEveryCount(t *testing.T) {
	var counts core.SealPurgeCounts
	for _, step := range purgeSteps() {
		if step.count != nil {
			*step.count(&counts) = 1
		}
	}
	all := core.SealPurgeCounts{
		Messages: 1, Attachments: 1, DownloadedAttachments: 1,
		RecordedAttachmentFiles: 1, UntrackedAttachments: 1, FullTextEntries: 1,
		SemanticEntries: 1, Recipients: 1, Reactions: 1, StatusEntries: 1, Links: 1, HistoryEntries: 1,
		ConversationTitles: 1, WakeupLinks: 1, Wakeups: 1, BlankedWakeups: 1,
		RuleTargets: 1, WithdrawnRules: 1, Notes: 1, Proposals: 1, ProposalAnswers: 1,
		Preflights: 1, DeferredQualifications: 1, LogEntries: 1, Styles: 1, Cases: 1,
		DetachedReplies: 1, DetachedSends: 1,
	}
	if counts != all {
		t.Errorf("some counts are never taken: %+v", counts)
	}
}
