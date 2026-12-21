// Pure unit tests of the sealed-derived-text exclusions of the memory, link, case, person
// and channel reads (#695): every WHERE builder and SQL constant of the lot carries the
// matching unsealed condition, so text derived from sealed persons never reaches a read.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"strings"
	"testing"
	"time"
)

func TestNoteListCondsExcludeSealed(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts NoteListOptions
	}{
		{"plain", NoteListOptions{}},
		{"all", NoteListOptions{All: true}},
		{"scoped", NoteListOptions{On: "person:7"}},
		{"scoped all", NoteListOptions{On: "case:3", All: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conds, _, err := noteListConds(tc.opts)
			if err != nil {
				t.Fatalf("noteListConds: %v", err)
			}
			joined := strings.Join(conds, " AND ")
			if !strings.Contains(joined, unsealedNoteCondition("note")) {
				t.Fatalf("note list WHERE misses the sealed exclusion: %s", joined)
			}
		})
	}
}

func TestJournalReadCondsExcludeSealed(t *testing.T) {
	person, entryType := int64(5), "suivi"
	for _, tc := range []struct {
		name             string
		personID, caseID *int64
		entryType        string
	}{
		{"no filter", nil, nil, ""},
		{"person", &person, nil, ""},
		{"case", nil, &person, ""},
		{"type", nil, nil, entryType},
		{"all", &person, &person, entryType},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conds, _ := journalReadConds(tc.personID, tc.caseID, tc.entryType)
			joined := strings.Join(conds, " AND ")
			if !strings.Contains(joined, unsealedJournalCondition("j")) {
				t.Fatalf("journal read WHERE misses the sealed exclusion: %s", joined)
			}
		})
	}
}

func TestCaseListWhereExcludesSealedOnly(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state string
		all   bool
	}{
		{"open", "", false},
		{"all", "", true},
		{"state", "clos", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			where, _ := caseListWhere(tc.state, tc.all)
			if !strings.Contains(where, unsealedCaseCondition("dossier")) {
				t.Fatalf("case list WHERE misses the sealed-only exclusion: %s", where)
			}
		})
	}
}

func TestLinkUnsealedObjectSQLExcludesSealedObjects(t *testing.T) {
	for _, fragment := range []string{
		"objet_table='personne' AND objet_id IN (" + sealedPersonIDsSQL + ")",
		"objet_table='canal' AND objet_id IN (" + sealedChannelIDsSQL() + ")",
		"objet_table='message' AND EXISTS (SELECT 1 FROM message lm WHERE lm.id=objet_id AND " + sealedMessageCondition("lm") + ")",
		"objet_table='proposition' AND EXISTS (SELECT 1 FROM proposition lp WHERE lp.id=objet_id AND " + sealedProposalCondition("lp") + ")",
		"objet_table='journal' AND EXISTS (SELECT 1 FROM journal lj WHERE lj.id=objet_id AND " + sealedJournalCondition("lj") + ")",
		"objet_table='dossier' AND objet_id IN (" + sealedOnlyCaseIDsSQL() + ")",
		"objet_table='piece' AND EXISTS (SELECT 1 FROM piece lpi JOIN message lpm ON lpm.id=lpi.message_id WHERE lpi.id=objet_id AND " + sealedMessageCondition("lpm") + ")",
	} {
		if !strings.Contains(linkUnsealedObjectSQL, fragment) {
			t.Fatalf("link filter misses a sealed-object exclusion (%s): %s", fragment, linkUnsealedObjectSQL)
		}
	}
}

func TestChannelListCondsExcludeSealed(t *testing.T) {
	channelType, search := "chat_1a1", "project"
	for _, tc := range []struct {
		name    string
		channel *string
		search  *string
	}{
		{"plain", nil, nil},
		{"type", &channelType, nil},
		{"search", nil, &search},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conds, _ := channelListConds(tc.channel, tc.search)
			joined := strings.Join(conds, " AND ")
			if !strings.Contains(joined, unsealedChannelCondition("c")) {
				t.Fatalf("channel list WHERE misses the sealed exclusion: %s", joined)
			}
		})
	}
	if !strings.Contains(channelMessageCountSQL, unsealedMessageCondition("m")) {
		t.Fatalf("channel message count misses the sealed exclusion: %s", channelMessageCountSQL)
	}
	if !strings.Contains(channelLastMessageSQL, unsealedMessageCondition("m")) {
		t.Fatalf("channel last message misses the sealed exclusion: %s", channelLastMessageSQL)
	}
}

// TestSealedConditionsBindNoParameter guards the lot's premise: the reused fragments add no
// placeholder, so wiring them cannot shift the parameter order of a host query.
func TestSealedConditionsBindNoParameter(t *testing.T) {
	for _, fragment := range []string{
		unsealedNoteCondition("note"), unsealedJournalCondition("j"), unsealedCaseCondition("dossier"),
		unsealedChannelCondition("c"), unsealedWakeupCondition("reveil"), unsealedSendCondition("envoi"),
		unsealedProposalCondition("pr"), linkUnsealedObjectSQL,
	} {
		if strings.Contains(fragment, "?") {
			t.Fatalf("sealed fragment binds a parameter: %s", fragment)
		}
	}
}

// TestNoteListCondsStillParseScope keeps the scope error path of the builder under test.
func TestNoteListCondsStillParseScope(t *testing.T) {
	if _, _, err := noteListConds(NoteListOptions{On: "not-a-scope"}); err == nil {
		t.Fatal("an invalid scope must fail the note list")
	}
	if _, _, err := noteListConds(NoteListOptions{On: "person:1", Location: time.UTC}); err != nil {
		t.Fatalf("a valid scope must pass: %v", err)
	}
}
