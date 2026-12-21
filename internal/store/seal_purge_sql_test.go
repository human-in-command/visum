package store

import (
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestPurgeSelectionNarrowsTheSealedDefinition(t *testing.T) {
	query := purgeSelectionSQL()
	if !strings.Contains(query, sealedMessageCondition("m")+" AND (") {
		t.Error("the selection must reuse the sealed definition and narrow it")
	}
	for name, got := range map[string]int{
		"messages": strings.Count(query, "?"), "titles": strings.Count(purgeTitleSelectionSQL(), "?"),
	} {
		if want := map[string]int{"messages": 2, "titles": 1}[name]; got != want {
			t.Errorf("%s selection takes %d parameters, want %d", name, got, want)
		}
	}
}

// Every statement of the purge is bounded by a selection, never a whole table, and binds what it says it binds.
func TestPurgeStepsStayInsideTheSelection(t *testing.T) {
	for _, step := range purgeSteps() {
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

// The rows that read `message` or `piece` go before those rows, and the full-text index is told before the message.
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
	message := position["DELETE FROM message"]
	for _, earlier := range []string{"fts", "DELETE FROM piece", "DELETE FROM message_statut",
		"DELETE FROM message_destinataire", "DELETE FROM message_reaction", "DELETE FROM reveil_message",
		"UPDATE journal SET message_id=NULL", "UPDATE envoi SET message_id=NULL"} {
		if at, ok := position[earlier]; !ok || at > message {
			t.Errorf("%q must run before the messages are deleted", earlier)
		}
	}
	for _, earlier := range []string{"DELETE FROM historique", "DELETE FROM lien", "DELETE FROM embedding_passage",
		"UPDATE note SET valide_au=?", "DELETE FROM piece_fichier"} {
		if at, ok := position[earlier]; !ok || at > position["DELETE FROM piece"] {
			t.Errorf("%q must run before the attachments are deleted", earlier)
		}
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
	all := core.SealPurgeCounts{Messages: 1, Attachments: 1, DownloadedAttachments: 1,
		RecordedAttachmentFiles: 1, UntrackedAttachments: 1, FullTextEntries: 1,
		SemanticEntries: 1, Recipients: 1, Reactions: 1, StatusEntries: 1, Links: 1, HistoryEntries: 1,
		ConversationTitles: 1, WakeupLinks: 1, RuleTargets: 1, WithdrawnRules: 1, ClosedNotes: 1,
		DetachedReplies: 1, DetachedLogEntries: 1, DetachedProposals: 1, DetachedPreflights: 1, DetachedSends: 1}
	if counts != all {
		t.Errorf("some counts are never taken: %+v", counts)
	}
}
