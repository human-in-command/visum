//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestReachShadowsEveryConversationTable(t *testing.T) {
	shadowed := map[string]bool{}
	for _, table := range ReachShadowedTables() {
		if shadowed[table] {
			t.Errorf("%s is shadowed twice", table)
		}
		shadowed[table] = true
	}
	for _, table := range []string{"espace", "compte", "canal", "message", "message_statut", "piece", "piece_fichier",
		"evenement", "reveil", "reveil_message", "proposition", "preflight", "envoi", "passe",
		"message_mail", "message_claim", "collection_gap", "collection_gap_wakeup", "journal", "journal_personne"} {
		if !shadowed[table] {
			t.Errorf("%s carries a conversation and must be cut", table)
		}
	}
	for _, table := range []string{"personne", "note", "dossier", "historique", "client_key", "client_key_reach"} {
		if shadowed[table] {
			t.Errorf("%s is not partitioned by space and must stay uncut", table)
		}
	}
}

var fromTable = regexp.MustCompile(`FROM\s+([\w.]+)`)

func TestReachInstallStatementsReadMainAndTheResolvedIDs(t *testing.T) {
	r := &core.Reach{
		Spaces: map[int64]bool{2: true}, Accounts: map[int64]bool{7: true},
		Channels: map[int64]bool{30: true, 4: true}, Events: map[int64]bool{},
	}
	stmts := reachInstallStatements(r)
	joined := strings.Join(stmts, "\n")
	for _, want := range []string{
		"CREATE TEMP TABLE visum_reach_canal (id INTEGER PRIMARY KEY)",
		"INSERT INTO temp.visum_reach_canal (id) VALUES (4),(30)",
		"INSERT INTO temp.visum_reach_espace (id) VALUES (2)",
		"INSERT INTO temp.visum_reach_compte (id) VALUES (7)",
		"CREATE TEMP VIEW message AS SELECT t.* FROM main.message AS t WHERE +t.canal_id IN (SELECT id FROM temp.visum_reach_canal)",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "INSERT INTO temp.visum_reach_evenement") {
		t.Error("an empty set inserts nothing")
	}
	views := 0
	for _, stmt := range stmts {
		if !strings.HasPrefix(stmt, "CREATE TEMP VIEW ") {
			continue
		}
		views++
		for _, m := range fromTable.FindAllStringSubmatch(stmt, -1) {
			if !strings.HasPrefix(m[1], "main.") && !strings.HasPrefix(m[1], "temp.") {
				t.Errorf("a view reads %q without its schema: %s", m[1], stmt)
			}
		}
	}
	if views != len(reachViews) {
		t.Errorf("%d views for %d shadowed tables", views, len(reachViews))
	}
}

func TestIDInsertsGoByFiveHundred(t *testing.T) {
	ids := make([]int64, 1201)
	for i := range ids {
		ids[i] = int64(i + 1)
	}
	stmts := idInserts("visum_reach_canal", ids)
	if len(stmts) != 3 || strings.Count(stmts[0], "),(") != 499 ||
		!strings.Contains(stmts[2], "VALUES (1001),(1002)") || !strings.HasSuffix(stmts[2], ",(1201)") {
		t.Errorf("batches: %d, last %q", len(stmts), stmts[len(stmts)-1])
	}
	if got := idInserts("visum_reach_canal", nil); len(got) != 0 {
		t.Errorf("no id, no statement: %v", got)
	}
}

func TestTempViewCopy(t *testing.T) {
	got, ok := tempViewCopy("CREATE VIEW v_index AS\n  SELECT p.id FROM personne p")
	if !ok || got != "CREATE TEMP VIEW v_index AS\n  SELECT p.id FROM personne p" {
		t.Errorf("copy: %q %v", got, ok)
	}
	if _, ok := tempViewCopy("CREATE TABLE x (id)"); ok {
		t.Error("only a view is copied")
	}
}

func TestWritesNameTheTableItselfWithoutAReach(t *testing.T) {
	open := &DB{}
	if got := open.writeTarget("reveil"); got != "reveil" {
		t.Errorf("without a reach a write is unchanged: %q", got)
	}
	if open.Reach() != nil {
		t.Error("a depot starts unrestricted")
	}
	cut := &DB{reach: &core.Reach{}}
	if got := cut.writeTarget("reveil"); got != "main.reveil" {
		t.Errorf("under a reach a checked write names main: %q", got)
	}
	if _, ok := reachInsertParents["message"]; ok {
		t.Error("a new message is never inserted under a reach")
	}
}

func TestInsertTargetOfARow(t *testing.T) {
	open, cut := &DB{}, &DB{reach: &core.Reach{}}
	for _, c := range []struct {
		depot       *DB
		table, want string
	}{
		{open, "canal", "main.canal"},
		{open, "message", "message"},
		{cut, "message", "message"},
		{cut, "compte", "compte"},
	} {
		got, err := c.depot.reachInsertTargetOnConn(context.Background(), nil, c.table, nil)
		if err != nil || got != c.want {
			t.Errorf("%s: target %q (%v), want %q", c.table, got, err, c.want)
		}
	}
}

func TestReachReadsChangeNothingWithoutAReach(t *testing.T) {
	open := &DB{}
	if got := open.messageFTS(); got != "message_fts" {
		t.Errorf("FTS without a reach: %q", got)
	}
	if got := open.messageCJKFTS(); got != "message_cjk_fts" {
		t.Errorf("CJK FTS without a reach: %q", got)
	}
	if got := open.reachEmbeddingExclusionSQL([]string{"message"}); got != "" {
		t.Errorf("vectors without a reach: %q", got)
	}
	welcome := WelcomeResult{Rules: []RuleLine{{}}, RulesToSort: 2, StylesToValidate: 3,
		Mandates: []WelcomeMandate{{ID: 1}}, FollowRules: []FollowLine{{ID: 1}}, Paces: []PaceLine{{ID: 1}}}
	if got := open.reachWelcome(welcome); len(got.Rules) != 1 || got.RulesToSort != 2 || len(got.Mandates) != 1 ||
		len(got.FollowRules) != 1 || len(got.Paces) != 1 || got.StylesToValidate != 3 {
		t.Errorf("welcome without a reach changed: %+v", got)
	}
	extras := &CheckpointExtras{ProposedMandates: []ProposedMandate{{ID: 1}}, Paces: []PaceLine{{ID: 1}},
		WeeklyReview: &WeeklyReviewBlock{SignalCount: 1}}
	if got := open.reachCheckpointExtras(extras); len(got.ProposedMandates) != 1 || len(got.Paces) != 1 ||
		got.WeeklyReview == nil {
		t.Errorf("checkpoint without a reach changed: %+v", got)
	}
	if got := open.reachStateSnapshot(StateSnapshot{ActiveMandates: []StateMandate{{}}}); len(got.ActiveMandates) != 1 {
		t.Errorf("state without a reach changed: %+v", got)
	}
}

func TestReachDropsTheOwnerListings(t *testing.T) {
	cut := &DB{reach: &core.Reach{}}
	learning := core.LearningProactiveBlock{Due: true, SignalCount: 4, IntervalDays: 3, See: "see",
		ByFamily: map[string]int{"rule": 4}, Signals: []core.LearningSignal{{Key: "rule:unconfirmed:900"}}}
	got := cut.reachWelcome(WelcomeResult{Rules: []RuleLine{{}}, RulesToSort: 2, StylesToValidate: 3,
		Mandates: []WelcomeMandate{{ID: 1}}, FollowRules: []FollowLine{{ID: 1}}, Paces: []PaceLine{{ID: 1}},
		Learning: learning, KeyPeopleCount: 5})
	if got.RulesToSort+got.StylesToValidate+len(got.Mandates)+len(got.FollowRules)+len(got.Paces) != 0 {
		t.Errorf("rule listings left in welcome: %+v", got)
	}
	if len(got.Rules) != 1 {
		t.Error("the rules, read cut to the reach, stay (#940)")
	}
	if got.Learning.Due || got.Learning.SignalCount != 0 || len(got.Learning.Signals) != 0 ||
		len(got.Learning.ByFamily) != 0 || got.Learning.IntervalDays != 3 || got.Learning.See != "see" {
		t.Errorf("learning block: %+v", got.Learning)
	}
	if got.KeyPeopleCount != 5 {
		t.Error("what is not a rule listing is kept")
	}
	extras := cut.reachCheckpointExtras(&CheckpointExtras{ProposedMandates: []ProposedMandate{{ID: 1}},
		Paces: []PaceLine{{ID: 1}}, WeeklyReview: &WeeklyReviewBlock{SignalCount: 1}, Label: "noon"})
	if len(extras.ProposedMandates)+len(extras.Paces) != 0 || extras.WeeklyReview != nil || extras.Label != "noon" {
		t.Errorf("checkpoint: %+v", extras)
	}
	if cut.reachCheckpointExtras(nil) != nil {
		t.Error("no checkpoint stays none")
	}
	if snap := cut.reachStateSnapshot(StateSnapshot{ActiveMandates: []StateMandate{{}}}); len(snap.ActiveMandates) != 0 {
		t.Errorf("state mandates: %+v", snap.ActiveMandates)
	}
}

func TestReachCutsTheReadsAroundTheMessageView(t *testing.T) {
	cut := &DB{reach: &core.Reach{}}
	if got := cut.messageFTS(); got != "message_fts JOIN message reach_m ON reach_m.id=message_fts.rowid" {
		t.Errorf("FTS under a reach: %q", got)
	}
	if got := cut.messageCJKFTS(); got != "message_cjk_fts JOIN message reach_m ON reach_m.id=message_cjk_fts.rowid" {
		t.Errorf("CJK FTS under a reach: %q", got)
	}
	got := cut.reachEmbeddingExclusionSQL([]string{"message", "personne", "proposition"})
	want := " AND NOT ((objet_table='message' AND objet_id NOT IN (SELECT id FROM message)) OR " +
		"(objet_table='proposition' AND objet_id NOT IN (SELECT id FROM proposition)))"
	if got != want {
		t.Errorf("vectors under a reach:\n got %s\nwant %s", got, want)
	}
	if got := cut.reachEmbeddingExclusionSQL([]string{"personne", "sujet"}); got != "" {
		t.Errorf("no cut table asked: %q", got)
	}
}

func TestReuseSealedChannelsReplacesOneReachStatement(t *testing.T) {
	r := &core.Reach{
		Spaces: map[int64]bool{2: true}, Accounts: map[int64]bool{7: true},
		Channels: map[int64]bool{4: true}, Events: map[int64]bool{},
	}
	want := reachSealedChannelInsert("SELECT id FROM " + sealedChannelsTable)
	for _, memory := range []bool{false, true} {
		before := reachStatements(r, memory)
		after := append([]string(nil), before...)
		reuseSealedChannels(after)
		changed := 0
		for i := range before {
			if before[i] != after[i] {
				changed++
				if after[i] != want {
					t.Errorf("memory=%v: replaced statement = %q, want %q", memory, after[i], want)
				}
			}
			if strings.Contains(after[i], sealedChannelIDsSQL()) {
				t.Errorf("memory=%v: statement %d still embeds sealedChannelIDsSQL", memory, i)
			}
		}
		if changed != 1 {
			t.Errorf("memory=%v: changed %d statements, want 1", memory, changed)
		}
	}
}
