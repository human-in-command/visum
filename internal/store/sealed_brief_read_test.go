// Pure SQL-text tests of the brief, to-handle and preflight-open reads hiding derived text of sealed
// persons (#695, #352): every query carries the matching unsealed condition, with the alias its query
// gives the table. No database is opened.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"strings"
	"testing"
)

// TestBriefSQLCarriesUnsealedConditions checks each brief query hides the sealed rows of its store.
func TestBriefSQLCarriesUnsealedConditions(t *testing.T) {
	cases := []struct {
		name string
		sql  string
		want string
	}{
		{"day drafts", briefDayDraftsSQL(), unsealedProposalCondition("p")},
		{"uncertain sends", briefUncertainSendsSQL(), unsealedSendCondition("e")},
		{"unsent approvals", briefUnsentApprovalsSQL(), unsealedProposalCondition("p")},
		{"owner wait wake-ups", briefOwnerWaitWakeupsSQL(), unsealedWakeupCondition("reveil")},
		{"unreported sends", briefUnreportedSendsSQL(), unsealedSendCondition("e")},
		{"meeting person cases", briefPersonCasesSQL(), unsealedCaseCondition("d")},
		{"draft notes", draftNotesSQL(), unsealedProposalCondition("p")},
		{"auto reports", autoReportsSQL(), unsealedSendCondition("e")},
	}
	for _, tc := range cases {
		if !strings.Contains(tc.sql, tc.want) {
			t.Errorf("%s: SQL misses the unsealed condition:\n%s", tc.name, tc.sql)
		}
	}
}

// TestToHandleSQLCarriesUnsealedConditions checks each to-handle query hides the sealed rows of its
// store, follow-ups and closed-without-reply included.
func TestToHandleSQLCarriesUnsealedConditions(t *testing.T) {
	cases := []struct {
		name string
		sql  string
		want string
	}{
		{"waiting cases", waitingCasesSQL(), unsealedCaseCondition("dossier")},
		{"case deadlines", awaitingDeadlinesSQL, unsealedMessageCondition("m")},
		{"case deadline cases", awaitingDeadlinesSQL, unsealedCaseCondition("d")},
		{"suites", suitesSQL, unsealedJournalCondition("j")},
		{"suites messages", suitesSQL, unsealedMessageCondition("m")},
		{"closed without reply", noReplySQL(), unsealedMessageCondition("m")},
	}
	for _, tc := range cases {
		if !strings.Contains(tc.sql, tc.want) {
			t.Errorf("%s: SQL misses the unsealed condition:\n%s", tc.name, tc.sql)
		}
	}
}

// TestAwaitingLastSQLHidesSealed checks the awaiting-reply view reads unsealed messages only.
func TestAwaitingLastSQLHidesSealed(t *testing.T) {
	for _, want := range []string{unsealedMessageCondition("message"), unsealedMessageCondition("m")} {
		if !strings.Contains(awaitingLastSQL, want) {
			t.Errorf("awaiting reply SQL misses the unsealed condition %q:\n%s", want, awaitingLastSQL)
		}
	}
}

// TestPreflightOpenSQLCarriesUnsealedConditions checks the preflight-open context hides sealed-only
// cases and sealed styles.
func TestPreflightOpenSQLCarriesUnsealedConditions(t *testing.T) {
	casesSQL := preflightOpenCasesSQL("?,?")
	if !strings.Contains(casesSQL, unsealedCaseCondition("d")) {
		t.Errorf("open cases SQL misses the unsealed condition:\n%s", casesSQL)
	}
	styleSQL := preflightStyleLinesSQL()
	if !strings.Contains(styleSQL, unsealedStyleCondition("style_titulaire")) {
		t.Errorf("style lines SQL misses the unsealed condition:\n%s", styleSQL)
	}
}
