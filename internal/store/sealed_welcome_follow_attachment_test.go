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

func TestUndecidedGroupsLeaveOutSealedConversations(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedPerson(t, db, 41, "robin-alder", "Robin Alder")
	seedPerson(t, db, 42, "dana-birch", "Dana Birch")
	seedAccountChannel(t, db, 1, 41)
	seedAccountChannel(t, db, 2, 42)
	execState(t, db, "UPDATE message SET emetteur='autrui'")
	listed := func() []int64 {
		t.Helper()
		ids := []int64{}
		err := db.readConn(ctx, func(c *sql.Conn) error {
			groups, err := undecidedGroups(ctx, c, messagesTestNow)
			for _, group := range groups {
				ids = append(ids, group.ChannelID)
			}
			return err
		})
		if err != nil {
			t.Fatalf("undecided groups: %v", err)
		}
		slices.Sort(ids)
		return ids
	}
	if got := listed(); !slices.Equal(got, []int64{1, 2}) {
		t.Fatalf("before the seal: %v", got)
	}
	execState(t, db, "UPDATE personne SET scelle_le='2026-10-20T09:30:00Z' WHERE id=41")
	if got := listed(); !slices.Equal(got, []int64{2}) {
		t.Errorf("after the seal: %v", got)
	}
}

func TestFollowRefNamesKeepToTheReach(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedPerson(t, db, 41, "robin-alder", "Robin Alder")
	seedPerson(t, db, 42, "dana-birch", "Dana Birch")
	seedAccountChannel(t, db, 1, 41)
	seedAccountChannel(t, db, 2, 42)
	execState(t, db, "INSERT INTO sujet (id, slug, libelle) VALUES (1,'near','Near topic'), (2,'far','Far topic')")
	execState(t, db, "INSERT INTO sujet_espace (sujet_id, espace_id) VALUES (1,1), (2,2)")
	execState(t, db, "INSERT INTO groupe (id, slug, nom) VALUES (1,'near','Near group'), (2,'far','Far group')")
	execState(t, db, "INSERT INTO groupe_membre (groupe_id, personne_id, valide_du) VALUES "+
		"(1,41,'2026-01-01T08:00:00Z'), (2,42,'2026-01-01T08:00:00Z')")
	execState(t, db, "INSERT INTO follow_rule (id, axe, cible, niveau, valide_du) VALUES "+
		"(1,'topic','fixture','follow','2026-01-01T08:00:00Z')")
	for clause, id := range []int64{1, 2} {
		execState(t, db, "INSERT INTO follow_condition (rule_id, clause, fact, sujet_id) VALUES (1,?,?,?)",
			clause, string(core.FactTopic), id)
		execState(t, db, "INSERT INTO follow_condition (rule_id, clause, fact, groupe_id) VALUES (1,?,?,?)",
			clause, string(core.FactGroup), id)
	}
	check := func(when string, farShown bool) {
		t.Helper()
		name, err := db.FollowRefNames(ctx)
		if err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		farTopic, farGroup := "", ""
		if farShown {
			farTopic, farGroup = "Far topic (#2)", "Far group (#2)"
		}
		for _, want := range []struct {
			fact core.FollowFact
			id   int64
			name string
		}{
			{core.FactTopic, 1, "Near topic (#1)"}, {core.FactGroup, 1, "Near group (#1)"},
			{core.FactTopic, 2, farTopic}, {core.FactGroup, 2, farGroup},
		} {
			if got := name(want.fact, want.id); got != want.name {
				t.Errorf("%s: %s %d is named %q, want %q", when, want.fact, want.id, got, want.name)
			}
		}
	}
	check("without a reach", true)
	cutToSpace(t, db, 1)
	check("with a reach", false)
}

func TestAttachmentOfASealedMessageIsNotFound(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	fx := seedMessagesFixture(t, db)
	sealed := scalar(t, db, "SELECT id FROM piece WHERE message_id="+strconv.FormatInt(fx.chatMsg, 10))
	shown := scalar(t, db, "SELECT id FROM piece WHERE message_id="+strconv.FormatInt(fx.mailMsg, 10))
	before, err := db.AttachmentOf(ctx, sealed)
	if err != nil {
		t.Fatalf("before the seal: %v", err)
	}
	sealFixtureAuthor(t, db, fx)
	_, lineErr := db.AttachmentOf(ctx, sealed)
	_, messageErr := db.AttachmentMessage(ctx, before)
	want := ErrAttachmentNotFound.Error() + ": #" + strconv.FormatInt(sealed, 10)
	for name, err := range map[string]error{"line": lineErr, "message": messageErr} {
		if !errors.Is(err, ErrAttachmentNotFound) || errors.Is(err, ErrMessageNotFound) || err.Error() != want {
			t.Errorf("%s: %v", name, err)
		}
	}
	line, err := db.AttachmentOf(ctx, shown)
	if err != nil || line.MessageID != fx.mailMsg {
		t.Fatalf("a shown attachment: %+v err=%v", line, err)
	}
	if row, err := db.AttachmentMessage(ctx, line); err != nil || row.ID != fx.mailMsg || row.AttachmentID != shown {
		t.Errorf("its message: %+v err=%v", row, err)
	}
}
