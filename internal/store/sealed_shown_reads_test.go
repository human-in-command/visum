//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func seedAccountChannel(t *testing.T, db *DB, id int64, authors ...int64) {
	t.Helper()
	ref := strconv.FormatInt(id, 10)
	execState(t, db, "INSERT OR IGNORE INTO espace (id, slug, nom) VALUES (?,?,?)", id, "space-"+ref, "Space "+ref)
	execState(t, db, "INSERT OR IGNORE INTO compte (id, slug, espace_id, provider) VALUES (?,?,?,?)", id, "account-"+ref, id, "demo")
	execState(t, db, "INSERT INTO canal (id, systeme, type, ref_externe, titre, compte_id) VALUES (?,?,?,?,?,?)",
		id, "demo", "chat_groupe", "group-"+ref, "Group "+ref, id)
	for _, author := range authors {
		execState(t, db, "INSERT INTO message (canal_id, auteur_personne_id, recu_le, corps_texte) VALUES (?,?,?,?)",
			id, author, "2026-10-20T08:00:00Z", "A fixture line.")
	}
}

func cutToSpace(t *testing.T, db *DB, space int64) {
	t.Helper()
	first, second := int64(1), int64(2)
	reach := core.ResolveReach([]core.ReachEntry{{SpaceID: space}},
		[]core.ReachAccount{{ID: first, SpaceID: first, Slug: "account-1"}, {ID: second, SpaceID: second, Slug: "account-2"}},
		[]core.ReachChannel{{ID: first, AccountID: &first}, {ID: second, AccountID: &second}}, nil)
	if err := db.SetReach(context.Background(), reach, true); err != nil {
		t.Fatalf("set the reach: %v", err)
	}
}

func sealFixtureAuthor(t *testing.T, db *DB, fx messagesFixture) {
	t.Helper()
	seedPerson(t, db, 33, "omar-fixture", "Omar Essai")
	execState(t, db, "UPDATE message SET auteur_personne_id=33, auteur_nom='Omar Essai' WHERE id IN (?,?)", fx.mailMsg, fx.mailSecond)
	execState(t, db, "UPDATE personne SET scelle_le='2026-10-20T09:30:00Z' WHERE id=?", fx.authorID)
}

func TestPersonDuplicatesReadOnlyTheElementsShown(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	tr := fusionTestTranslator(t)
	seedPerson(t, db, 1, "robin-alder", "Robin Alder")
	seedPerson(t, db, 2, "dana-birch", "Robin Alder")
	execState(t, db, "UPDATE personne SET nature='machine' WHERE id=2")
	seedAccountChannel(t, db, 1, 1, 2)
	seedAccountChannel(t, db, 2, 1, 2)
	for _, person := range []int64{1, 2} {
		execState(t, db, "INSERT INTO personne_alias (personne_id, alias, alias_normalise) VALUES (?,?,?)", person, "Shared Nick", "shared nick")
		execState(t, db, "INSERT INTO identite (personne_id, systeme, type, valeur, valide_du, compte_id) VALUES (?,?,?,?,?,?)",
			person, "demo", "mail", "shared@example.test", "2026-10-16T08:00:00Z", 2)
	}
	whole, err := db.PersonDuplicates(ctx, 30, tr)
	if err != nil || len(whole.Candidates) != 1 {
		t.Fatalf("without a reach: %+v err=%v", whole, err)
	}
	want := []string{"nom_identique: robin alder", "alias_partage: shared nick", "identite_partagee: mail shared@example.test"}
	if got := whole.Candidates[0]; !slices.Equal(got.Reasons, want) || got.SameNature || got.B.Nature != "machine" {
		t.Errorf("without a reach every element counts: %+v", got)
	}
	cutToSpace(t, db, 1)
	cut, err := db.PersonDuplicates(ctx, 30, tr)
	if err != nil || len(cut.Candidates) != 1 {
		t.Fatalf("with a reach: %+v err=%v", cut, err)
	}
	if got := cut.Candidates[0]; !slices.Equal(got.Reasons, want[:1]) || !got.SameNature || got.B.Nature != "humain" {
		t.Errorf("with a reach only the shown elements count: %+v", got)
	}
	var hints map[int64][]MergeHint
	err = db.readConn(ctx, func(c *sql.Conn) error {
		var err error
		hints, err = db.mergeHintsOnConn(ctx, c, tr)
		return err
	})
	if err != nil || len(hints[1]) != 1 || hints[1][0].Reason != tr.T("msg.fusion.suggest_name") {
		t.Errorf("the hint of a wake-up reads the same elements: %+v err=%v", hints, err)
	}
}

func TestPersonIdentitiesCountOnlyTheIdentitiesShown(t *testing.T) {
	for space, want := range map[int64]int{1: 1, 2: 0} {
		db := openTestDB(t)
		seedIdentities(t, db)
		seedAccountChannel(t, db, 1, 1)
		seedAccountChannel(t, db, 2, 1)
		cutToSpace(t, db, space)
		got, err := db.PersonIdentities(context.Background(), "", false, parisLoc(t))
		if err != nil {
			t.Fatalf("space %d: %v", space, err)
		}
		if got.ToConfirm != want || len(got.Identities) != want || (got.Note != nil) != (want > 0) {
			t.Errorf("space %d: %+v, want %d to confirm", space, got, want)
		}
	}
}

func TestExchangeChannelResolvesOnlyUnsealedConversations(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	fx := seedMessagesFixture(t, db)
	refs := []string{strconv.FormatInt(fx.chatID, 10), "Fixture chat", "chat-fixture-1"}
	for _, ref := range refs {
		if _, ids, err := db.ResolveExchangeChannel(ctx, ref); err != nil || !slices.Equal(ids, []int64{fx.chatID}) {
			t.Errorf("%s before the seal: %v err=%v", ref, ids, err)
		}
	}
	sealFixtureAuthor(t, db, fx)
	for _, ref := range refs {
		if _, ids, err := db.ResolveExchangeChannel(ctx, ref); !errors.Is(err, ErrChannelNotFound) {
			t.Errorf("%s after the seal: %v err=%v", ref, ids, err)
		}
	}
	if _, ids, err := db.ResolveExchangeChannel(ctx, "Fixture mail"); err != nil || !slices.Equal(ids, []int64{fx.mailID}) {
		t.Errorf("a shared conversation still resolves: %v err=%v", ids, err)
	}
}

func TestQuotedCutLeavesASealedSourceUnnamed(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	fx := seedMessagesFixture(t, db)
	sealFixtureAuthor(t, db, fx)
	shown, err := db.MessageShow(ctx, fx.mailMsg, MessageShowOptions{Location: parisLoc(t), Now: messagesTestNow})
	if err != nil {
		t.Fatalf("show: %v", err)
	}
	about, err := db.ContextMessage(ctx, fx.mailMsg, contextOpts(t))
	if err != nil {
		t.Fatalf("context: %v", err)
	}
	for name, got := range map[string]struct {
		body string
		cut  *MessageQuoteCut
	}{"show": {shown.BodyText, shown.QuotedCut}, "context": {about.Message.BodyText, about.Message.QuotedCut}} {
		if got.body != "Here is the signed copy." {
			t.Errorf("%s: the quoted text stays cut: %q", name, got.body)
		}
		if got.cut == nil || got.cut.WordsRemoved == 0 || got.cut.SourceID != 0 {
			t.Errorf("%s: the cut stands and names no source: %+v", name, got.cut)
		}
	}
}

func TestSealedOnlyCasesLeaveTheContextAndTheInventory(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	fx := seedMessagesFixture(t, db)
	sealFixtureAuthor(t, db, fx)
	execState(t, db, "INSERT INTO dossier (id, titre, etat, ouvert_le) VALUES (1,'Sealed file','ouvert','2026-10-20T08:00:00Z'), "+
		"(2,'Shared file','ouvert','2026-10-20T08:00:00Z')")
	execState(t, db, "INSERT INTO dossier_personne (dossier_id, personne_id) VALUES (1,31),(2,31),(2,33)")
	about, err := db.ContextPerson(ctx, "31", contextOpts(t))
	if err != nil {
		t.Fatalf("context: %v", err)
	}
	if len(about.OpenCases) != 1 || about.OpenCases[0].ID != 2 {
		t.Errorf("the open cases: %+v", about.OpenCases)
	}
	every := 0
	inventory, err := db.PersonInventory(ctx, InventoryOptions{MinMessages: &every, Location: parisLoc(t)})
	if err != nil {
		t.Fatalf("inventory: %v", err)
	}
	at := slices.IndexFunc(inventory.Lines, func(line core.InventoryLine) bool { return line.ID == 31 })
	if at < 0 {
		t.Fatalf("the person is listed: %+v", inventory.Lines)
	}
	if topics := inventory.Lines[at].Topics; !slices.Equal(topics, []string{"case: Shared file"}) {
		t.Errorf("the topics: %v", topics)
	}
}

func TestCollectionStateLeavesOutSealedConversations(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	fx := seedMessagesFixture(t, db)
	execState(t, db, "UPDATE canal SET chaud_jusqu_a='2026-10-20T11:00:00Z' WHERE id IN (?,?)", fx.chatID, fx.mailID)
	for _, message := range []int64{fx.chatMsg, fx.mailMsg} {
		execState(t, db, "INSERT INTO reveil (le, agent, motif) VALUES (?,?,?)", "2026-10-20T08:01:00Z", "fixture-agent", core.WakeupIncoming)
		execState(t, db, "INSERT INTO reveil_message (reveil_id, message_id) VALUES ((SELECT MAX(id) FROM reveil),?)", message)
	}
	check := func(when string, wantChannels []int64, wantWakeups int64) {
		t.Helper()
		hot, err := db.HotChannels(ctx, messagesTestNow)
		if err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		ids := make([]int64, len(hot))
		for i, channel := range hot {
			ids[i] = channel.ID
		}
		slices.Sort(ids)
		if !slices.Equal(ids, wantChannels) {
			t.Errorf("%s: hot channels %v, want %v", when, ids, wantChannels)
		}
		if n, err := db.OpenWakeupCount(ctx); err != nil || n != wantWakeups {
			t.Errorf("%s: %d open wake-ups, want %d, err=%v", when, n, wantWakeups, err)
		}
	}
	check("before the seal", []int64{fx.chatID, fx.mailID}, 2)
	sealFixtureAuthor(t, db, fx)
	check("after the seal", []int64{fx.mailID}, 1)
}
