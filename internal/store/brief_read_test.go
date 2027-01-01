//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func seedBriefFixture(t *testing.T, db *DB) {
	t.Helper()
	seedAgendaFixture(t, db)
	insertRow(t, db, "passe",
		Field{Name: "debut", Value: "2026-12-11T06:55:00Z"}, Field{Name: "fin", Value: "2026-12-11T07:05:00Z"},
		Field{Name: "connecteur", Value: "demo-fixture"}, Field{Name: "mode", Value: "reel"})
	insertRow(t, db, "canal",
		Field{Name: "id", Value: int64(20)}, Field{Name: "systeme", Value: "demo"},
		Field{Name: "type", Value: "chat_1a1"}, Field{Name: "ref_externe", Value: "chat:20"},
		Field{Name: "titre", Value: "Kim chat"}, Field{Name: "espace_id", Value: int64(1)})
	insertRow(t, db, "message",
		Field{Name: "id", Value: int64(100)}, Field{Name: "canal_id", Value: int64(20)},
		Field{Name: "auteur_personne_id", Value: int64(4)}, Field{Name: "auteur_nom", Value: "Kim Client"},
		Field{Name: "recu_le", Value: "2026-12-10T15:00:00Z"}, Field{Name: "objet", Value: "Numbers"},
		Field{Name: "corps_texte", Value: "Weekly numbers look ready for the review."},
		Field{Name: "statut", Value: "a_repondre"})
	insertRow(t, db, "proposition",
		Field{Name: "id", Value: int64(60)},
		Field{Name: "destinataires", Value: "team@example.test"}, Field{Name: "action", Value: "propose"})
}

func TestBriefDay(t *testing.T) {
	db := openTestDB(t)
	seedBriefFixture(t, db)
	loc := parisLoc(t)
	ctx := context.Background()
	before := historiqueRows(t, db)
	day, err := db.BriefDay(ctx, agendaFixtureNow, loc, nil)
	if err != nil {
		t.Fatal(err)
	}
	if day.View != "today" || len(day.LastCollected) != 1 || day.LastCollected[0].Connector != "demo-fixture" {
		t.Fatalf("day header: %+v", day)
	}
	if len(day.Agenda) != 4 {
		t.Fatalf("today's meetings, cancelled included: %+v", day.Agenda)
	}
	sawInvitation := false
	for _, line := range day.Urgencies {
		if strings.HasPrefix(line, "invitation without an answer: Budget review") {
			sawInvitation = true
		}
	}
	if !sawInvitation {
		t.Fatalf("the unanswered invitation is an urgency: %v", day.Urgencies)
	}
	if len(day.Drafts) != 1 || day.Drafts[0].Proposal != 60 {
		t.Fatalf("the open draft: %+v", day.Drafts)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("a brief day writes nothing")
	}
}

func TestBriefMeeting(t *testing.T) {
	db := openTestDB(t)
	seedBriefFixture(t, db)
	loc := parisLoc(t)
	ctx := context.Background()
	before := historiqueRows(t, db)
	meeting, err := db.BriefMeeting(ctx, "ref-e2", agendaFixtureNow, loc, nil)
	if err != nil {
		t.Fatal(err)
	}
	if meeting.View != "meeting" || meeting.Event.ID != 2 {
		t.Fatalf("meeting header: %+v", meeting.Event)
	}
	if len(meeting.Attendees) != 2 {
		t.Fatalf("organizer and client, owner out: %+v", meeting.Attendees)
	}
	if len(meeting.People) != 1 || meeting.People[0].ID != 4 {
		t.Fatalf("the person with exchanges: %+v", meeting.People)
	}
	if len(meeting.People[0].Exchanges) != 1 {
		t.Fatalf("one exchange kept: %+v", meeting.People[0].Exchanges)
	}
	excerpt := meeting.People[0].Exchanges[0].Excerpt
	if len(excerpt) < 5 || excerpt[:5] != "Weekl" {
		t.Fatalf("excerpt: %q", excerpt)
	}
	if _, err := db.BriefMeeting(ctx, "missing-ref", agendaFixtureNow, loc, nil); err == nil {
		t.Fatal("an absent meeting is refused")
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("a brief meeting writes nothing")
	}
}

func TestBriefLastCollectedSkipsSupersededChatOnlyPass(t *testing.T) {
	loc := parisLoc(t)
	oldPass := "2026-12-01T08:00:00Z"
	recentPass := "2026-12-11T09:00:00Z"
	mailOld := "2026-12-05T10:00:00Z"
	mailRecent := "2026-12-11T10:00:00Z"
	passes := []core.CollectionPass{
		{Connector: "whatsapp", FinishedAt: &oldPass},
		{Connector: "whatsapp:teams", FinishedAt: &recentPass},
		{Connector: "m365", FinishedAt: &mailOld},
		{Connector: "m365:teams", FinishedAt: &mailRecent},
	}
	got := briefLastCollected(passes, loc)
	if len(got) != 3 {
		t.Fatalf("expected 3 passes (whatsapp dropped), got %+v", got)
	}
	if got[0].Connector != "whatsapp:teams" || got[1].Connector != "m365" || got[2].Connector != "m365:teams" {
		t.Fatalf("unexpected connectors: %+v", got)
	}
}
