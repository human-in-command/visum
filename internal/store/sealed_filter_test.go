//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestSealedMessageConditionUsesAlias(t *testing.T) {
	got := sealedMessageCondition("m")
	for _, part := range []string{
		"COALESCE(m.auteur_personne_id,0) IN (" + sealedPersonIDsSQL + ")",
		"COALESCE(m.canal_id,0) IN (" + sealedChannelIDsSQL() + ")",
	} {
		if !strings.Contains(got, part) {
			t.Errorf("condition lacks %q: %s", part, got)
		}
	}
	if other := sealedMessageCondition("message"); !strings.Contains(other, "COALESCE(message.canal_id,0)") {
		t.Errorf("table name not used as alias: %s", other)
	}
	if got := unsealedMessageCondition("m"); got != "NOT "+sealedMessageCondition("m") {
		t.Errorf("unsealed is not the negation: %s", got)
	}
	// the fragments are concatenated into queries: a parameter or a format verb would shift theirs
	if strings.ContainsAny(got, "?%") {
		t.Errorf("condition holds a parameter or a verb: %s", got)
	}
}

func TestClosedEventMessagesAreHiddenButNeverPurged(t *testing.T) {
	clause := "COALESCE(m.id,0) IN (SELECT id FROM " + closedEventMessagesTable + ")"
	if got := sealedMessageCondition("m"); !strings.Contains(got, clause) ||
		!strings.Contains(got, storedSealedMessageCondition("m")) {
		t.Errorf("reads do not hide the messages of a closed event: %s", got)
	}
	for _, s := range purgeSelections(42) {
		if strings.Contains(s.sql, closedEventMessagesTable) {
			t.Errorf("%s: a purge deletes on the reading of a name: %s", s.name, s.sql)
		}
	}
}

func TestOwnerMailsSQL(t *testing.T) {
	for _, fragment := range []string{
		"main.identite",
		"main.personne",
		"main.message",
		"main.compte",
		"main.reglage",
		"WITH RECURSIVE",
		"op.est_titulaire=1",
		"om.de_titulaire=1 OR om.emetteur='titulaire'",
		"instr(oc.identifiant,'@')>0",
		"cle='adresses_titulaire'",
	} {
		if !strings.Contains(ownerMailsSQL, fragment) {
			t.Errorf("ownerMailsSQL lacks %q: %s", fragment, ownerMailsSQL)
		}
	}
	if strings.ContainsAny(ownerMailsSQL, "?%") {
		t.Errorf("ownerMailsSQL holds a parameter or a verb: %s", ownerMailsSQL)
	}
}

func TestDropsSealedMessage(t *testing.T) {
	owner := sealedParticipant{Owner: true}
	sealed := sealedParticipant{Sealed: true}
	open := sealedParticipant{}
	chat, group, mail := core.ChannelTypeChat1a1, core.ChannelTypeGroupChat, core.ChannelTypeMail
	cases := []struct {
		name         string
		authorSealed bool
		channelType  string
		participants []sealedParticipant
		drop         bool
	}{
		{"sealed author in a group", true, group, []sealedParticipant{owner, sealed, open}, true},
		{"owner message in a sealed one-to-one", false, chat, []sealedParticipant{owner, sealed}, true},
		{"one-to-one with an unresolved double", false, chat, []sealedParticipant{sealed, open}, true},
		{"mail thread with sealed persons only", false, mail, []sealedParticipant{owner, sealed, sealed}, true},
		{"mail thread with an unsealed recipient", false, mail, []sealedParticipant{sealed, open}, false},
		{"other author in a group with a sealed member", false, group, []sealedParticipant{sealed, open}, false},
		{"group of the owner and a sealed person", false, group, []sealedParticipant{owner, sealed}, true},
		{"owner alone", false, chat, []sealedParticipant{owner}, false},
		{"nobody sealed", false, chat, []sealedParticipant{owner, open}, false},
		{"notes chat", false, core.ChannelNotes, []sealedParticipant{sealed}, false},
		{"calendar", false, core.ChannelAgenda, []sealedParticipant{sealed}, false},
	}
	for _, c := range cases {
		if got := dropsSealedMessage(c.authorSealed, c.channelType, c.participants); got != c.drop {
			t.Errorf("%s: drop=%v, want %v", c.name, got, c.drop)
		}
	}
}
