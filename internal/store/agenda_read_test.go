// Unit tests of the local agenda reads: list with its conflicts and filters, conflicts rendered,
// pending invitations with attendees and linked blocks, event lookup, and the read-only guarantee.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"errors"
	"testing"
)

const agendaFixtureNow = "2026-12-11T08:00:00Z"

func seedAgendaEvent(t *testing.T, db *DB, id int64, fields ...Field) {
	t.Helper()
	base := []Field{
		{Name: "id", Value: id}, {Name: "vu_le", Value: agendaFixtureNow},
		{Name: "canal_id", Value: int64(10)}, {Name: "compte_id", Value: int64(1)},
		{Name: "espace_id", Value: int64(1)},
	}
	insertRow(t, db, "evenement", append(base, fields...)...)
}

// seedAgendaFixture builds one space, one account, the agenda channel, three people, five events
// (two overlapping, one linked block, one all-day free, one cancelled), one participant and one
// owner-stated decision.
func seedAgendaFixture(t *testing.T, db *DB) {
	t.Helper()
	insertRow(t, db, "espace",
		Field{Name: "id", Value: int64(1)}, Field{Name: "slug", Value: "work-fixture"},
		Field{Name: "nom", Value: "Work Fixture"}, Field{Name: "categorie", Value: "pro"})
	insertRow(t, db, "compte",
		Field{Name: "id", Value: int64(1)}, Field{Name: "slug", Value: "acc-main"},
		Field{Name: "espace_id", Value: int64(1)}, Field{Name: "provider", Value: "demo-provider"},
		Field{Name: "identifiant", Value: "main@example.test"})
	insertRow(t, db, "canal",
		Field{Name: "id", Value: int64(10)}, Field{Name: "systeme", Value: "demo"},
		Field{Name: "type", Value: "agenda"}, Field{Name: "ref_externe", Value: "agenda-main"},
		Field{Name: "titre", Value: "Main Calendar"}, Field{Name: "compte_id", Value: int64(1)},
		Field{Name: "espace_id", Value: int64(1)}, Field{Name: "outil", Value: "demo-tool"})
	seedPerson(t, db, 2, "acc-2", "Rae Organizer")
	seedPerson(t, db, 3, "acc-3", "Kim Client")
	insertRow(t, db, "personne",
		Field{Name: "id", Value: int64(4)}, Field{Name: "slug", Value: "acc-4"},
		Field{Name: "nom", Value: "Kim Client"}, Field{Name: "categorie", Value: "client"})
	seedAgendaEvent(t, db, 1,
		Field{Name: "ref_evenement", Value: "ref-e1"}, Field{Name: "sujet", Value: "Morning sync"},
		Field{Name: "debut", Value: "2026-12-11T09:00:00Z"}, Field{Name: "fin", Value: "2026-12-11T10:00:00Z"},
		Field{Name: "organisateur_id", Value: int64(2)}, Field{Name: "reponse_titulaire", Value: "accepted"})
	seedAgendaEvent(t, db, 2,
		Field{Name: "ref_evenement", Value: "ref-e2"}, Field{Name: "sujet", Value: "Budget review"},
		Field{Name: "debut", Value: "2026-12-11T09:30:00Z"}, Field{Name: "fin", Value: "2026-12-11T10:30:00Z"},
		Field{Name: "organisateur_nom", Value: "Sam Sender"}, Field{Name: "reponse_titulaire", Value: "notResponded"})
	seedAgendaEvent(t, db, 3,
		Field{Name: "ref_evenement", Value: "ref-e3"}, Field{Name: "sujet", Value: "Focus day"},
		Field{Name: "debut", Value: "2026-12-12T00:00:00Z"}, Field{Name: "fin", Value: "2026-12-13T00:00:00Z"},
		Field{Name: "toute_journee", Value: int64(1)}, Field{Name: "montre_comme", Value: "free"})
	seedAgendaEvent(t, db, 4,
		Field{Name: "ref_evenement", Value: "ref-e4"}, Field{Name: "sujet", Value: "Called off"},
		Field{Name: "debut", Value: "2026-12-11T12:00:00Z"}, Field{Name: "fin", Value: "2026-12-11T13:00:00Z"},
		Field{Name: "annule", Value: int64(1)})
	seedAgendaEvent(t, db, 5,
		Field{Name: "ref_evenement", Value: "ref-e5"}, Field{Name: "sujet", Value: "[Block] Budget hold"},
		Field{Name: "debut", Value: "2026-12-11T09:15:00Z"}, Field{Name: "fin", Value: "2026-12-11T09:45:00Z"},
		Field{Name: "bloc", Value: int64(1)}, Field{Name: "est_organisateur", Value: int64(1)})
	insertRow(t, db, "agenda_lien",
		Field{Name: "bloc_evenement_id", Value: int64(5)}, Field{Name: "invitation_evenement_id", Value: int64(2)},
		Field{Name: "statut", Value: "propose"})
	insertRow(t, db, "evenement_participant",
		Field{Name: "evenement_id", Value: int64(2)}, Field{Name: "personne_id", Value: int64(4)},
		Field{Name: "nom", Value: "Kim Client"}, Field{Name: "role", Value: "requis"})
	insertRow(t, db, "parole",
		Field{Name: "id", Value: int64(50)}, Field{Name: "canal_fil", Value: int64(10)},
		Field{Name: "canal_msg", Value: int64(1)}, Field{Name: "statut_verif", Value: "non_verifiee"})
	insertRow(t, db, "reunion_decision",
		Field{Name: "cle", Value: "evt:ref-e2"}, Field{Name: "evenement_id", Value: int64(2)},
		Field{Name: "decision", Value: "je_decline"}, Field{Name: "source", Value: "dit_titulaire"},
		Field{Name: "parole_id", Value: int64(50)}, Field{Name: "valide_du", Value: "2026-12-01T08:00:00Z"})
}

func TestAgendaListConflictsAndFilters(t *testing.T) {
	db := openTestDB(t)
	seedAgendaFixture(t, db)
	loc := parisLoc(t)
	ctx := context.Background()
	before := historiqueRows(t, db)
	days := 2
	result, err := db.AgendaList(ctx, AgendaListOptions{NowISO: agendaFixtureNow, Location: loc, Days: &days})
	if err != nil {
		t.Fatal(err)
	}
	if result.Total != 4 || result.Conflicts != 2 {
		t.Fatalf("cancelled excluded, free all-day inert: %+v", result)
	}
	var second *AgendaEventLine
	for i := range result.Events {
		if result.Events[i].ID == 2 {
			second = &result.Events[i]
		}
	}
	if second == nil || second.Decision == nil || second.Decision.Decision != "je_decline" {
		t.Fatalf("the standing decision rides along: %+v", second)
	}
	conflictsWith := map[int64]bool{}
	for _, id := range second.ConflictsWith {
		conflictsWith[id] = true
	}
	if !conflictsWith[1] || conflictsWith[5] {
		t.Fatalf("the linked block is no conflict: %v", second.ConflictsWith)
	}
	if second.Space == nil || *second.Space != "work-fixture" || second.Tool == nil || *second.Tool != "demo-tool" {
		t.Fatalf("enrichment: %+v", second)
	}
	unanswered, err := db.AgendaList(ctx, AgendaListOptions{
		NowISO: agendaFixtureNow, Location: loc, Days: &days, UnansweredOnly: true,
	})
	if err != nil || unanswered.Total != 1 || unanswered.Events[0].ID != 2 {
		t.Fatalf("no-reply cut: %+v (%v)", unanswered, err)
	}
	onlyConflicts, err := db.AgendaList(ctx, AgendaListOptions{
		NowISO: agendaFixtureNow, Location: loc, Days: &days, ConflictsOnly: true, Tool: "demo-tool",
	})
	if err != nil || onlyConflicts.Total != 3 {
		t.Fatalf("conflicts-only cut: %+v (%v)", onlyConflicts, err)
	}
	if _, err := db.AgendaList(ctx, AgendaListOptions{NowISO: agendaFixtureNow, Location: loc,
		FromDate: strPointer("2026-12-12"), ToDate: strPointer("2026-12-11")}); err == nil {
		t.Fatal("a reversed range is refused")
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("an agenda list writes nothing")
	}
}

func strPointer(s string) *string { return &s }

func TestAgendaConflictsPendingAndBlocks(t *testing.T) {
	db := openTestDB(t)
	seedAgendaFixture(t, db)
	insertRow(t, db, "agenda_lien",
		Field{Name: "bloc_evenement_id", Value: int64(5)}, Field{Name: "invitation_evenement_id", Value: int64(1)},
		Field{Name: "statut", Value: "propose"})
	// an unlinked block overlapping a fresh invitation.
	seedAgendaEvent(t, db, 6,
		Field{Name: "ref_evenement", Value: "ref-e6"}, Field{Name: "sujet", Value: "[Block] Hold"},
		Field{Name: "debut", Value: "2026-12-11T16:00:00Z"}, Field{Name: "fin", Value: "2026-12-11T17:00:00Z"},
		Field{Name: "bloc", Value: int64(1)})
	seedAgendaEvent(t, db, 7,
		Field{Name: "ref_evenement", Value: "ref-e7"}, Field{Name: "sujet", Value: "Late invite"},
		Field{Name: "debut", Value: "2026-12-11T16:30:00Z"}, Field{Name: "fin", Value: "2026-12-11T17:30:00Z"},
		Field{Name: "organisateur_nom", Value: "Sam Sender"}, Field{Name: "reponse_titulaire", Value: "notResponded"})
	loc := parisLoc(t)
	ctx := context.Background()
	before := historiqueRows(t, db)
	conflicts, err := db.AgendaConflicts(ctx, agendaFixtureNow, 2, loc)
	if err != nil {
		t.Fatal(err)
	}
	if conflicts.Total != 2 || conflicts.WithoutOwnerDecision != 1 {
		t.Fatalf("conflicts: %+v", conflicts)
	}
	pending, err := db.AgendaPending(ctx, agendaFixtureNow, loc)
	if err != nil {
		t.Fatal(err)
	}
	if pending.Total != 2 {
		t.Fatalf("two invitations wait: %+v", pending)
	}
	first := pending.Invitations[0]
	if first.ID != 2 || len(first.ImportantAttendees) != 1 {
		t.Fatalf("the client attendee counts: %+v", first.ImportantAttendees)
	}
	if len(first.LinkedBlocks) != 1 || first.LinkedBlocks[0].ID != 5 {
		t.Fatalf("the linked block shows: %+v", first.LinkedBlocks)
	}
	sawFirst := false
	for _, ref := range first.ConflictsWith {
		if ref.ID == 1 {
			sawFirst = true
		}
		if ref.ID == 5 {
			t.Fatal("the linked block is not a detailed conflict")
		}
	}
	if !sawFirst {
		t.Fatalf("the morning overlap is detailed: %+v", first.ConflictsWith)
	}
	blocks, err := db.AgendaBlocks(ctx, agendaFixtureNow, false, loc)
	if err != nil {
		t.Fatal(err)
	}
	if blocks.Total != 2 || blocks.WithoutOfficialInvitation != 1 {
		t.Fatalf("blocks: %+v", blocks)
	}
	if blocks.Blocks[0].ID != 5 || !blocks.Blocks[0].ToProposeRemoval || len(blocks.Blocks[0].Links) != 2 {
		t.Fatalf("the linked block: %+v", blocks.Blocks[0])
	}
	if blocks.Blocks[1].ID != 6 || len(blocks.Blocks[1].CandidateInvitations) != 1 ||
		blocks.Blocks[1].CandidateInvitations[0].ID != 7 {
		t.Fatalf("the unlinked block and its candidate: %+v", blocks.Blocks[1])
	}
	morning, err := db.AgendaMorningPoint(ctx, agendaFixtureNow, loc)
	if err != nil {
		t.Fatal(err)
	}
	if morning.Conflicts.Total != 2 || morning.UnansweredInvitations.Total != 2 {
		t.Fatalf("morning point: %+v", morning)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("agenda reads write nothing")
	}
}

func TestAgendaEventByRefAndDecisions(t *testing.T) {
	db := openTestDB(t)
	seedAgendaFixture(t, db)
	seedAgendaEvent(t, db, 20,
		Field{Name: "ref_evenement", Value: "ref-e20"}, Field{Name: "ical_uid", Value: "shared-uid"},
		Field{Name: "debut", Value: "2026-12-20T09:00:00Z"}, Field{Name: "fin", Value: "2026-12-20T10:00:00Z"})
	seedAgendaEvent(t, db, 21,
		Field{Name: "ref_evenement", Value: "ref-e21"}, Field{Name: "ical_uid", Value: "shared-uid"},
		Field{Name: "debut", Value: "2026-12-27T09:00:00Z"}, Field{Name: "fin", Value: "2026-12-27T10:00:00Z"})
	insertRow(t, db, "reunion_decision",
		Field{Name: "cle", Value: "evt:ref-e2"}, Field{Name: "evenement_id", Value: int64(2)},
		Field{Name: "decision", Value: "a_decider"}, Field{Name: "source", Value: "assistant"},
		Field{Name: "valide_du", Value: "2026-11-01T08:00:00Z"}, Field{Name: "valide_au", Value: "2026-12-01T08:00:00Z"})
	ctx := context.Background()
	loc := parisLoc(t)
	before := historiqueRows(t, db)
	for _, ref := range []string{"2", "ref-e2"} {
		ev, err := db.AgendaEventByRef(ctx, ref)
		if err != nil || ev.ID != 2 {
			t.Fatalf("by %q: %+v (%v)", ref, ev, err)
		}
	}
	if _, err := db.AgendaEventByRef(ctx, "shared-uid"); !errors.Is(err, ErrAmbiguousEvent) {
		t.Fatalf("a series is refused by name: %v", err)
	}
	if _, err := db.AgendaEventByRef(ctx, "missing-ref"); !errors.Is(err, ErrEventNotFound) {
		t.Fatalf("an absent event: %v", err)
	}
	standing, err := db.AgendaDecisionsList(ctx, AgendaDecisionsOptions{
		EventRef: strPointer("ref-e2"), Location: loc,
	})
	if err != nil || standing.Total != 1 || !standing.Decisions[0].InProgress {
		t.Fatalf("standing decisions for one event: %+v (%v)", standing, err)
	}
	history, err := db.AgendaDecisionsList(ctx, AgendaDecisionsOptions{History: true, Location: loc})
	if err != nil || history.Total != 2 {
		t.Fatalf("history on demand: %+v (%v)", history, err)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("agenda reads write nothing")
	}
}
