//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"regexp"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

var readTable = regexp.MustCompile(`(?:FROM|JOIN)\s+([\w.]+)`)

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
	joined := strings.Join(reachPersonFillStatements(), "\n")
	if !strings.Contains(joined, "SELECT t.organisateur_id FROM temp."+reachEventTable+
		" e CROSS JOIN main.evenement t ON t.id=e.id WHERE t.organisateur_id IS NOT NULL") {
		t.Errorf("the organiser of a meeting in reach is a person in reach: %s", joined)
	}
	for _, want := range []string{
		"SELECT 1 FROM temp." + reachChannelTable + " LIMIT 1",
		"main.message m WHERE m.auteur_personne_id=p.id AND +m.canal_id IN " + reachChannels + " AND " + authorUnsealed("m"),
		"main.message_destinataire t WHERE t.personne_id IS NOT NULL AND +t.personne_id NOT IN " + reachPeople +
			" AND " + participantUnsealed("t.personne_id") + " AND " + addressUnsealed("t.mail") + " AND " +
			messageInReach("t.message_id"),
		"main.message_reaction t WHERE t.personne_id IS NOT NULL AND +t.personne_id NOT IN " + reachPeople +
			" AND " + participantUnsealed("t.personne_id") + " AND " + messageInReach("t.message_id"),
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in reachPersonFillStatements:\n%s", want, joined)
		}
	}
}

func TestReachTopicsQueryReadsTheCutMessagesWithoutRecomputingSealedChannels(t *testing.T) {
	if !strings.Contains(reachTopicsQuery, "FROM temp.message m WHERE m.sujet_id=s.id") {
		t.Errorf("reachTopicsQuery must read temp.message: %s", reachTopicsQuery)
	}
	if !strings.Contains(reachTopicsQuery, "FROM main.message a WHERE a.sujet_id=s.id") ||
		!strings.Contains(reachTopicsQuery, "FROM main.sujet s") {
		t.Errorf("reachTopicsQuery must name main.message and main.sujet: %s", reachTopicsQuery)
	}
	if strings.Contains(reachTopicsQuery, sealedChannelIDsSQL()) ||
		strings.Contains(reachTopicsQuery, unsealedMessageCondition("m")) {
		t.Errorf("reachTopicsQuery must not recompute sealed channels: %s", reachTopicsQuery)
	}
}

func TestSealedTableStatementsIndexAddressesAndScanEachTableAtMostOnce(t *testing.T) {
	stmts := sealedTableStatements()
	joined := strings.Join(stmts, "\n")
	wantIndex := "CREATE INDEX temp." + reachSealedAddressTable + "_a ON " + reachSealedAddressTable + " (adresse, le)"
	if !strings.Contains(joined, wantIndex) {
		t.Errorf("missing covering index on sealed addresses: %s", joined)
	}
	if strings.Contains(joined, "FROM temp."+reachSealedAddressTable+" s CROSS JOIN main.") {
		t.Errorf("sealed addresses must not drive a cross join over main tables:\n%s", joined)
	}
	guard := "FROM (SELECT 1 FROM temp." + reachSealedAddressTable + " LIMIT 1) g CROSS JOIN "
	for _, want := range []string{
		guard + "main.canal_membre x CROSS JOIN temp." + reachSealedAddressTable +
			" s ON s.adresse=lower(x.mail) WHERE x.mail IS NOT NULL",
		guard + "main.message x CROSS JOIN temp." + reachSealedAddressTable +
			" s ON s.adresse=lower(x.auteur_mail) WHERE x.auteur_mail IS NOT NULL",
		guard + "main.message_destinataire d CROSS JOIN temp." + reachSealedAddressTable +
			" s ON s.adresse=lower(d.mail) CROSS JOIN main.message x ON x.id=d.message_id WHERE d.mail IS NOT NULL",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in sealedTableStatements:\n%s", want, joined)
		}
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
		"persons": sealedPersonIDsSQL, "channels": sealedChannelIDsSQL(), "channel": sealedChannelCondition("c"),
		"message": sealedMessageCondition("m"), "stored_message": storedSealedMessageCondition("m"),
		"case": sealedCaseCondition("d"), "proposal": sealedProposalCondition("p"), "log": sealedJournalCondition("j"),
		"note": sealedNoteCondition("n"), "style": sealedStyleCondition("st"), "send": sealedSendCondition("e"),
		"preflight": sealedPreflightCondition("pf"),
	} {
		for _, m := range readTable.FindAllStringSubmatch(sql, -1) {
			if m[1] != "json_each" && m[1] != "owner_setting_addrs" &&
				m[1] != closedEventMessagesTable && m[1] != sealedChannelsTable && !strings.HasPrefix(m[1], "main.") {
				t.Errorf("%s: %q is read through the reach of the call", name, m[1])
			}
		}
	}
}
