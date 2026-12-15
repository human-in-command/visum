// Unit tests of the governance reads (ported from the `services_regles` read cases): the
// matrix at an instant, the explained mode resolution with its entity finders, the approval
// listing, the mandate listing with computed expiry and review flags, and the switch and
// phase states. Every read checks that `historique` did not move.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func govRef(text string) *string { return &text }

func seedGovPerson(t *testing.T, db *DB, id int64, slug, name string, owner bool) {
	t.Helper()
	own := int64(0)
	if owner {
		own = 1
	}
	insertRow(t, db, "personne",
		Field{Name: "id", Value: id}, Field{Name: "slug", Value: slug},
		Field{Name: "nom", Value: name}, Field{Name: "est_titulaire", Value: own})
}

func seedGovChannel(t *testing.T, db *DB, id int64, channelType, ref, title string) {
	t.Helper()
	insertRow(t, db, "canal",
		Field{Name: "id", Value: id}, Field{Name: "systeme", Value: "demo"},
		Field{Name: "type", Value: channelType}, Field{Name: "ref_externe", Value: ref},
		Field{Name: "titre", Value: title})
}

func seedGovernanceBase(t *testing.T, db *DB) {
	t.Helper()
	seedGovPerson(t, db, 1, "owner", "The Owner", true)
	seedGovPerson(t, db, 2, "example-one", "Example One", false)
	seedGovPerson(t, db, 3, "example-two", "Example Two", false)
	seedGovPerson(t, db, 4, "example-other", "Example One", false)
	insertRow(t, db, "sujet",
		Field{Name: "id", Value: int64(1)}, Field{Name: "slug", Value: "intro-topic"},
		Field{Name: "libelle", Value: "Intro Topic"})
	insertRow(t, db, "groupe",
		Field{Name: "id", Value: int64(1)}, Field{Name: "slug", Value: "clients"}, Field{Name: "nom", Value: "Clients"})
	insertRow(t, db, "groupe_membre",
		Field{Name: "groupe_id", Value: int64(1)}, Field{Name: "personne_id", Value: int64(2)},
		Field{Name: "valide_du", Value: "2026-01-01T08:00:00Z"})
	seedGovChannel(t, db, 1, "chat_1a1", "conv-ref-1", "Example one to one")
	seedGovChannel(t, db, 2, "conversation_mail", "mail-ref-1", "Mail thread")
	insertRow(t, db, "canal_membre",
		Field{Name: "canal_id", Value: int64(1)}, Field{Name: "personne_id", Value: int64(2)})
	insertRow(t, db, "canal_membre",
		Field{Name: "canal_id", Value: int64(1)}, Field{Name: "personne_id", Value: int64(1)})
	insertRow(t, db, "mandat",
		Field{Name: "id", Value: int64(1)}, Field{Name: "titre", Value: "Intro answers"},
		Field{Name: "origine", Value: "titulaire"}, Field{Name: "etat", Value: "actif"},
		Field{Name: "actif_du", Value: "2025-12-01T08:00:00Z"}, Field{Name: "engagement", Value: int64(1)},
		Field{Name: "supervision", Value: "selon_phase"})
	insertRow(t, db, "mandat",
		Field{Name: "id", Value: int64(2)}, Field{Name: "titre", Value: "Old answers"},
		Field{Name: "origine", Value: "titulaire"}, Field{Name: "etat", Value: "actif"},
		Field{Name: "actif_du", Value: "2025-12-01T08:00:00Z"},
		Field{Name: "expire_le", Value: "2026-01-01T08:00:00Z"}, Field{Name: "engagement", Value: int64(0)},
		Field{Name: "supervision", Value: "selon_phase"})
	insertRow(t, db, "mandat",
		Field{Name: "id", Value: int64(3)}, Field{Name: "titre", Value: "Soon answers"},
		Field{Name: "origine", Value: "assistant"}, Field{Name: "etat", Value: "propose"},
		Field{Name: "supervision", Value: "selon_phase"})
	insertRow(t, db, "mandat_etat",
		Field{Name: "mandat_id", Value: int64(1)}, Field{Name: "etat", Value: "actif"},
		Field{Name: "le", Value: "2026-01-01T08:00:00Z"}, Field{Name: "par", Value: "assistant"})
	rule := func(id int64, mandate *int64, send, mark string, extra ...Field) {
		t.Helper()
		fields := []Field{
			Field{Name: "id", Value: id}, Field{Name: "envoi", Value: send}, Field{Name: "marque", Value: mark},
		}
		if mandate != nil {
			fields = append(fields, Field{Name: "mandat_id", Value: *mandate})
		}
		fields = append(fields, extra...)
		insertRow(t, db, "regle_mode", fields...)
	}
	one, two, three := int64(1), int64(2), int64(3)
	rule(1, nil, "jamais", "marquee",
		Field{Name: "defaut_systeme", Value: int64(1)}, Field{Name: "canal_type", Value: "conversation_mail"})
	rule(2, &one, "auto", "marquee",
		Field{Name: "personne_id", Value: int64(2)}, Field{Name: "sujet_id", Value: int64(1)})
	rule(3, &two, "jamais", "ninja", Field{Name: "personne_id", Value: int64(3)})
	rule(4, &three, "auto", "ninja", Field{Name: "personne_id", Value: int64(2)})
	rule(5, nil, "proposition", "ninja", Field{Name: "groupe_id", Value: int64(1)})
	rule(6, &one, "auto", "ninja", Field{Name: "personne_id", Value: int64(3)})
}

const govNow = "2026-02-01T08:00:00Z"

func TestModeMatrixExcludesExpiredAndProposed(t *testing.T) {
	db := openTestDB(t)
	seedGovernanceBase(t, db)
	before := historiqueRows(t, db)
	result, err := db.ModeMatrix(context.Background(), ModeMatrixOptions{Now: govNow})
	if err != nil {
		t.Fatalf("matrix: %v", err)
	}
	ids := []int64{}
	for _, line := range result.Lines {
		ids = append(ids, line.ID)
	}
	if len(ids) != 4 || ids[0] != 1 || ids[1] != 2 || ids[2] != 5 || ids[3] != 6 {
		t.Fatalf("system, active-mandate and group lines only: %v", ids)
	}
	if result.Total != 4 || result.DefaultIfNoRule.Send != "proposition" || result.DefaultIfNoRule.Mark != "marquee" {
		t.Fatalf("total and coded default: %+v", result)
	}
	group := result.Lines[2]
	if group.Group == nil || *group.Group != "clients" || len(group.GroupMembers) != 1 || group.GroupMembers[0] != "Example One" {
		t.Fatalf("the group line carries its members: %+v", group)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("the matrix writes nothing")
	}
}

func TestModeShowResolutions(t *testing.T) {
	db := openTestDB(t)
	seedGovernanceBase(t, db)
	ctx := context.Background()
	before := historiqueRows(t, db)

	auto, err := db.ModeShow(ctx, ModeShowOptions{Channel: govRef("conv-ref-1"), Person: govRef("example-one"), Topic: govRef("intro-topic"), Now: govNow})
	if err != nil {
		t.Fatalf("show: %v", err)
	}
	if auto.Mode.Send != "auto" || auto.Mode.RuleID == nil || *auto.Mode.RuleID != 2 {
		t.Fatalf("the topic mandate rule resolves auto: %+v", auto.Mode)
	}
	if auto.Person == nil || *auto.Person != "Example One" || auto.Topic == nil || *auto.Topic != "intro-topic" {
		t.Fatalf("the resolved names answer: %+v", auto)
	}
	if !strings.Contains(strings.Join(auto.Mode.Explanation, "\n"), "sent alone only to answer") {
		t.Fatalf("the auto conditions are explained: %v", auto.Mode.Explanation)
	}

	noTopic, err := db.ModeShow(ctx, ModeShowOptions{Person: govRef("example-two"), Now: govNow})
	if err != nil {
		t.Fatalf("show without topic: %v", err)
	}
	if noTopic.Mode.Send != "proposition" || noTopic.Mode.OnOwnerAgreement == "" {
		t.Fatalf("an auto without a topic becomes a proposal on agreement: %+v", noTopic.Mode)
	}

	mail, err := db.ModeShow(ctx, ModeShowOptions{ChannelType: govRef("conversation_mail"), Person: govRef("example-one"), Topic: govRef("intro-topic"), Now: govNow})
	if err != nil {
		t.Fatalf("show mail: %v", err)
	}
	if mail.Mode.Send != "auto" || mail.Mode.Mark != "ninja" || mail.Mode.MarkedText != nil {
		t.Fatalf("mail drops the coded never and forces the plain mark: %+v", mail.Mode)
	}

	if _, err := db.ModeShow(ctx, ModeShowOptions{Person: govRef("Example One"), Now: govNow}); !errors.Is(err, ErrGovernanceEntityAmbiguous) {
		t.Fatalf("a name two people carry is ambiguous: %v", err)
	}
	if _, err := db.ModeShow(ctx, ModeShowOptions{Channel: govRef("no-such-thing"), Now: govNow}); !errors.Is(err, ErrGovernanceEntityNotFound) {
		t.Fatalf("an unknown channel is refused: %v", err)
	}
	if _, err := db.ModeShow(ctx, ModeShowOptions{ChannelType: govRef("pigeon"), Now: govNow}); !errors.Is(err, ErrInvalidChannelType) {
		t.Fatalf("an unknown channel type is refused: %v", err)
	}
	warned := ""
	_, err = db.ModeShow(ctx, ModeShowOptions{Now: govNow, Warn: func(s string) { warned = s }})
	if err != nil || warned == "" {
		t.Fatalf("no context still resolves, with a warning: err=%v warn=%q", err, warned)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("mode show writes nothing")
	}
}

func TestApprovalListFiltersAndCutoff(t *testing.T) {
	db := openTestDB(t)
	seed := []struct {
		id             int64
		fil, msg       int64
		auteur, statut string
		source         string
	}{
		{1, 10, 42, "titulaire", "verifiee", "bridge"},
		{2, 11, 43, "titulaire (notes)", "non_verifiee", "declaree"},
		{3, 12, 44, "", "introuvable", "bridge"},
	}
	for _, row := range seed {
		fields := []Field{
			Field{Name: "id", Value: row.id}, Field{Name: "canal_fil", Value: row.fil},
			Field{Name: "canal_msg", Value: row.msg}, Field{Name: "statut_verif", Value: row.statut},
			Field{Name: "source", Value: row.source},
		}
		if row.auteur != "" {
			fields = append(fields, Field{Name: "auteur", Value: row.auteur})
		}
		insertRow(t, db, "parole", fields...)
	}
	ctx := context.Background()
	before := historiqueRows(t, db)
	all, err := db.ApprovalList(ctx, ApprovalListOptions{})
	if err != nil || len(all.Approvals) != 3 || all.Approvals[0].ID != 3 {
		t.Fatalf("newest first: %+v err=%v", all, err)
	}
	if all.Approvals[1].Author == nil || *all.Approvals[1].Author != "owner (notes chat)" {
		t.Fatalf("the notes author label renders in English: %+v", all.Approvals[1])
	}
	if all.Approvals[2].Author == nil || *all.Approvals[2].Author != "owner" {
		t.Fatalf("the owner label renders in English: %+v", all.Approvals[2])
	}
	verified, err := db.ApprovalList(ctx, ApprovalListOptions{Status: "verifiee"})
	if err != nil || len(verified.Approvals) != 1 || verified.Approvals[0].ID != 1 {
		t.Fatalf("the verified filter: %+v err=%v", verified, err)
	}
	if _, err := db.ApprovalList(ctx, ApprovalListOptions{Status: "maybe"}); !errors.Is(err, ErrInvalidApprovalStatus) {
		t.Fatalf("an unknown status is refused: %v", err)
	}
	one := 1
	warned := ""
	cut, err := db.ApprovalList(ctx, ApprovalListOptions{Limit: &one, Warn: func(s string) { warned = s }})
	if err != nil || cut.Total != 3 || !cut.Truncated || warned != "showing 1 of 3, use --limit N (--limit 0: all)" {
		t.Fatalf("the cutoff answers and warns: %+v warn=%q err=%v", cut, warned, err)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("the approval list writes nothing")
	}
}

func TestMandateListComputedExpiryAndReview(t *testing.T) {
	db := openTestDB(t)
	seedGovernanceBase(t, db)
	ctx := context.Background()
	before := historiqueRows(t, db)
	warned := ""
	result, err := db.MandateList(ctx, MandateListOptions{Now: govNow, Location: parisLoc(t), Warn: func(s string) { warned = s }})
	if err != nil {
		t.Fatalf("mandates: %v", err)
	}
	if len(result.Mandates) != 2 || result.Mandates[0].ID != 1 || result.Mandates[1].ID != 3 {
		t.Fatalf("active and proposed only, the expired one hidden: %+v", result.Mandates)
	}
	first := result.Mandates[0]
	if !first.ToReview || first.LastReview == nil || *first.LastReview != "2026-01-01T08:00:00Z" {
		t.Fatalf("the January review is due on February 1st: %+v", first)
	}
	if len(first.Lines) != 2 {
		t.Fatalf("its two lines ride along: %+v", first.Lines)
	}
	if len(result.ToReview) != 1 || result.ToReview[0] != 1 || !strings.Contains(warned, "not reviewed for 30 days") {
		t.Fatalf("the due list and its warning: %v %q", result.ToReview, warned)
	}
	all, err := db.MandateList(ctx, MandateListOptions{All: true, Now: govNow})
	if err != nil || len(all.Mandates) != 3 {
		t.Fatalf("all histories: %+v err=%v", all.Mandates, err)
	}
	expired := all.Mandates[1]
	if expired.State != "expire" || !expired.ComputedExpiry {
		t.Fatalf("the lapsed mandate reads computed-expired in full history: %+v", expired)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("the mandate list writes nothing, not even the expiry")
	}
}

func TestAutoStateAndPhaseShow(t *testing.T) {
	db := openTestDB(t)
	seedGovernanceBase(t, db)
	ctx := context.Background()
	before := historiqueRows(t, db)
	state, err := db.AutoState(ctx, AutoStateOptions{Now: govNow})
	if err != nil {
		t.Fatalf("auto state: %v", err)
	}
	if state.Suspended || state.Phase != "adoption" || state.ActiveMandates != 1 || state.ActiveAutoLines != 2 {
		t.Fatalf("one live mandate, its two auto lines: %+v", state)
	}
	phase, err := db.PhaseShow(ctx)
	if err != nil {
		t.Fatalf("phase: %v", err)
	}
	if !phase.Reports.AfterEach || !phase.Reports.Daily || phase.Reports.Weekly {
		t.Fatalf("adoption reports each and daily: %+v", phase.Reports)
	}
	if !phase.IncomingMessageWakeup.Active || !phase.IncomingMessageWakeup.Setting {
		t.Fatalf("the incoming wake-up stands in adoption: %+v", phase.IncomingMessageWakeup)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("auto state and phase write nothing")
	}
}
