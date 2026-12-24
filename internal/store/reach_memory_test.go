// Pure tests of the cut of the owner's memory (#799): it comes after the conversation cut it reads, only when asked,
// its views read `main` and `temp` explicitly, and the sealing rules never read through a cut. No database is opened.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"regexp"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

// readTable finds the table after each FROM and JOIN of a statement, a parenthesis (a subquery) left out.
var readTable = regexp.MustCompile(`(?:FROM|JOIN)\s+([\w.]+)`)

// withName finds the name a statement gives to its own WITH table, which has no schema.
var withName = regexp.MustCompile(`\bWITH\s+(?:RECURSIVE\s+)?(\w+)`)

func TestReachCutsThePeopleForEveryCommandAndTheRestOfTheMemoryWhenAsked(t *testing.T) {
	r := &core.Reach{Channels: map[int64]bool{3: true}}
	without := strings.Join(reachStatements(r, false), "\n")
	with := strings.Join(reachStatements(r, true), "\n")
	if !strings.HasPrefix(with, without) {
		t.Error("the memory cut comes after the cut of the conversations and the people, which it reads")
	}
	for memory, tables := range map[bool][]string{
		false: {"personne", "personne_alias", "identite", "dossier"},
		true:  {"personne", "personne_alias", "identite", "dossier", "style_titulaire"},
	} {
		views := map[string]bool{}
		for _, v := range installedReachViews(memory) {
			if views[v.table] {
				t.Errorf("%s is shadowed twice", v.table)
			}
			views[v.table] = true
		}
		for _, table := range tables {
			if !views[table] {
				t.Errorf("memory=%v: %s names a person, a case or a conversation and must be cut", memory, table)
			}
		}
		// a card is cut element by element (#930)
		for _, table := range []string{"fait_personne", "confiance", "personne_sujet", "relation"} {
			if !views[table] {
				t.Errorf("memory=%v: %s is an element of a card and must be cut", memory, table)
			}
		}
	}
	if !strings.Contains(without, reachCaseFill) || strings.Contains(without, "style_titulaire") {
		t.Error("every command cuts the cases, and one over conversations leaves the styles")
	}
}

func TestPeopleInReachIncludeTheOrganisersOfItsMeetings(t *testing.T) {
	if !strings.Contains(reachPersonFill, "SELECT organisateur_id FROM temp.evenement ") {
		t.Errorf("the organiser of a meeting in reach is a person in reach: %s", reachPersonFill)
	}
}

func TestReachMemoryStatementsNameTheSchemaOfEveryTable(t *testing.T) {
	for _, stmt := range append(append(reachPeopleStatements(), reachMemoryStatements()...), reachRuleStatements()...) {
		local := map[string]bool{}
		for _, m := range withName.FindAllStringSubmatch(stmt, -1) {
			local[m[1]] = true
		}
		for _, m := range readTable.FindAllStringSubmatch(stmt, -1) {
			if local[m[1]] {
				continue
			}
			if !strings.HasPrefix(m[1], "main.") && !strings.HasPrefix(m[1], "temp.") {
				t.Errorf("%q is read without its schema: %s", m[1], stmt)
			}
		}
	}
}

func TestReachDropStatementsCoverTheMemoryCut(t *testing.T) {
	joined := strings.Join(reachDropStatements(), "\n") + "\n"
	for _, v := range installedReachViews(true) {
		if !strings.Contains(joined, "DROP VIEW IF EXISTS temp."+v.table+"\n") {
			t.Errorf("the view %s is not dropped before a new cut", v.table)
		}
	}
	for _, table := range []string{reachPersonTable, reachCaseTable, reachRuleTable, reachTargetTable} {
		if !strings.Contains(joined, "DROP TABLE IF EXISTS temp."+table+"\n") {
			t.Errorf("the table %s is not dropped before a new cut", table)
		}
	}
}

func TestSealingRulesReadTheWholeDatabase(t *testing.T) {
	for name, sql := range map[string]string{
		"persons": sealedPersonIDsSQL, "channels": sealedChannelIDsSQL(), "message": sealedMessageCondition("m"),
		"case": sealedCaseCondition("d"), "proposal": sealedProposalCondition("p"), "log": sealedJournalCondition("j"),
		"note": sealedNoteCondition("n"), "style": sealedStyleCondition("st"), "send": sealedSendCondition("e"),
		"preflight": sealedPreflightCondition("pf"),
	} {
		for _, m := range readTable.FindAllStringSubmatch(sql, -1) {
			if m[1] != "json_each" && !strings.HasPrefix(m[1], "main.") {
				t.Errorf("%s: %q is read through the reach of the call", name, m[1])
			}
		}
	}
}
