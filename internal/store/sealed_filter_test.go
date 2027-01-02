//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestSealedMessageConditionUsesAlias(t *testing.T) {
	got := sealedMessageCondition("m")
	for _, part := range []string{
		"COALESCE(m.auteur_personne_id,0) IN (" + sealedPersonIDsSQL + ")",
		"COALESCE(m.canal_id,0) IN (" + sealedChannelsQuery + ")",
	} {
		if !strings.Contains(got, part) {
			t.Errorf("condition lacks %q: %s", part, got)
		}
	}
	if strings.Contains(got, sealedChannelIDsSQL()) {
		t.Errorf("read condition must reuse %s instead of sealedChannelIDsSQL: %s", sealedChannelsTable, got)
	}
	stored := storedSealedMessageCondition("m")
	if !strings.Contains(stored, "COALESCE(m.canal_id,0) IN ("+sealedChannelIDsSQL()+")") {
		t.Errorf("stored condition must embed sealedChannelIDsSQL: %s", stored)
	}
	if strings.Contains(stored, sealedChannelsTable) || strings.Contains(stored, closedEventMessagesTable) {
		t.Errorf("stored condition must not reference temp tables: %s", stored)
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
		!strings.Contains(got, sealedMessageConditionOn("m", sealedChannelsQuery)) {
		t.Errorf("reads do not hide the messages of a closed event: %s", got)
	}
	for _, s := range purgeSelections(42) {
		if strings.Contains(s.sql, closedEventMessagesTable) || strings.Contains(s.sql, sealedChannelsTable) {
			t.Errorf("%s: a purge must not depend on read temp tables: %s", s.name, s.sql)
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

func TestOwnerMailsSQLByteIdentical(t *testing.T) {
	want := "WITH RECURSIVE owner_setting_addrs(addr, rest) AS (" +
		"SELECT '', COALESCE((SELECT valeur FROM main.reglage WHERE cle='adresses_titulaire'), '') || ',' " +
		"UNION ALL " +
		"SELECT trim(substr(rest, 1, instr(rest, ',') - 1)), substr(rest, instr(rest, ',') + 1) " +
		"FROM owner_setting_addrs WHERE instr(rest, ',') > 0) " +
		"SELECT lower(trim(oi.valeur)) FROM main.identite oi JOIN main.personne op ON op.id=oi.personne_id " +
		"WHERE op.est_titulaire=1 AND oi.type='mail' AND trim(COALESCE(oi.valeur,''))<>'' " +
		"UNION SELECT lower(trim(om.auteur_mail)) FROM main.message om " +
		"WHERE (om.de_titulaire=1 OR om.emetteur='titulaire') AND trim(COALESCE(om.auteur_mail,''))<>'' " +
		"UNION SELECT lower(trim(oc.identifiant)) FROM main.compte oc " +
		"WHERE instr(oc.identifiant,'@')>0 AND trim(COALESCE(oc.identifiant,''))<>'' " +
		"UNION SELECT lower(addr) FROM owner_setting_addrs WHERE addr<>''"
	if ownerMailsSQL != want {
		t.Errorf("ownerMailsSQL changed:\n got %q\nwant %q", ownerMailsSQL, want)
	}
	if strings.Contains(ownerKnownMailsSQL, "main.message") {
		t.Errorf("ownerKnownMailsSQL must not scan main.message: %s", ownerKnownMailsSQL)
	}
	if !strings.Contains(ownerKnownMailsSQL, ownerIdentityMailsSQL) ||
		!strings.Contains(ownerKnownMailsSQL, ownerAccountAndSettingMailsSQL) {
		t.Errorf("ownerKnownMailsSQL must compose the shared owner fragments: %s", ownerKnownMailsSQL)
	}
}

func TestClassifyAndResolveSealedCandidates(t *testing.T) {
	candidates := map[int64]*sealedCandidateState{
		1: {channelType: core.ChannelTypeChat1a1, hasSealed: true, unresolved: map[string]bool{"double@example.test": true}},
		2: {channelType: core.ChannelTypeMail, hasSealed: true},
		3: {channelType: core.ChannelTypeMail, hasSealed: true, unresolved: map[string]bool{"owner@example.test": true}},
		4: {channelType: core.ChannelTypeMail, hasSealed: true, unresolved: map[string]bool{"outsider@example.test": true}},
		5: {channelType: core.ChannelTypeMail, hasSealed: true, hasBlank: true, unresolved: map[string]bool{"owner@example.test": true}},
		6: {channelType: core.ChannelTypeGroupChat, hasSealed: true, hasOpen: true, unresolved: map[string]bool{"owner@example.test": true}},
		7: {channelType: core.ChannelNotes, hasSealed: true},
		8: {channelType: core.ChannelAgenda, hasSealed: true},
	}
	sealed, ambiguous, needed := classifySealedCandidates(candidates)
	slices.Sort(sealed)
	if !slices.Equal(sealed, []int64{1, 2}) {
		t.Fatalf("direct sealed channels = %v, want [1 2]", sealed)
	}
	ambiguousIDs := make([]int64, 0, len(ambiguous))
	for id := range ambiguous {
		ambiguousIDs = append(ambiguousIDs, id)
	}
	slices.Sort(ambiguousIDs)
	if !slices.Equal(ambiguousIDs, []int64{3, 4}) {
		t.Fatalf("ambiguous channels = %v, want [3 4]", ambiguousIDs)
	}
	if len(needed) != 2 || !needed["owner@example.test"] || !needed["outsider@example.test"] {
		t.Fatalf("needed addresses = %v, want owner@example.test and outsider@example.test", needed)
	}
	resolved := resolveAmbiguousSealedChannels(ambiguous, map[string]bool{"owner@example.test": true})
	slices.Sort(resolved)
	if !slices.Equal(resolved, []int64{3}) {
		t.Fatalf("resolved ambiguous channels = %v, want [3]", resolved)
	}
}
