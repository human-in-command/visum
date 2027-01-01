// Derived text of sealed persons must stay hidden from these reads (#695, #352).
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"strings"
	"testing"
)

func TestBriefSQLCarriesUnsealedConditions(t *testing.T) {
	cases := []struct {
		name string
		sql  string
		want string
	}{
		{"day drafts", briefDayDraftsSQL(), unsealedProposalCondition("p")},
		{"sent today", briefSentSQL(), unsealedSendCondition("e")},
		{"uncertain sends", briefUncertainSendsSQL(), unsealedSendCondition("e")},
		{"unsent approvals", briefUnsentApprovalsSQL(), unsealedProposalCondition("p")},
		{"owner wait wake-ups", briefOwnerWaitWakeupsSQL(), unsealedWakeupCondition("reveil")},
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

func TestAwaitingLastSQLHidesSealed(t *testing.T) {
	for _, want := range []string{unsealedMessageCondition("message"), unsealedMessageCondition("m")} {
		if !strings.Contains(awaitingLastSQL, want) {
			t.Errorf("awaiting reply SQL misses the unsealed condition %q:\n%s", want, awaitingLastSQL)
		}
	}
}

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
