// Unit tests of the style reads: the listing filters and cutoff, the full card with its chain,
// approval and history, the resolution (validated, proposed only, none, mismatches), the groups to
// validate, refusals, and the read-only guarantee.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func seedStyleFixture(t *testing.T, db *DB) {
	t.Helper()
	seedPerson(t, db, 1, "acc-1", "Alex Example")
	seedPerson(t, db, 2, "acc-2", "Blair Sample")
	insertRow(t, db, "groupe",
		Field{Name: "id", Value: int64(7)}, Field{Name: "slug", Value: "fixture-group"},
		Field{Name: "nom", Value: "Fixture Group"})
	insertRow(t, db, "groupe_membre",
		Field{Name: "id", Value: int64(1)}, Field{Name: "groupe_id", Value: int64(7)},
		Field{Name: "personne_id", Value: int64(1)}, Field{Name: "valide_du", Value: "2026-10-01T08:00:00Z"})
	insertRow(t, db, "sujet",
		Field{Name: "id", Value: int64(3)}, Field{Name: "slug", Value: "fixture-topic"},
		Field{Name: "libelle", Value: "Fixture Topic"})
	insertRow(t, db, "canal",
		Field{Name: "id", Value: int64(10)}, Field{Name: "systeme", Value: "demo"},
		Field{Name: "type", Value: "chat_1a1"}, Field{Name: "ref_externe", Value: "chat:10"},
		Field{Name: "titre", Value: "Chat Ten"})
	insertRow(t, db, "parole",
		Field{Name: "id", Value: int64(1)}, Field{Name: "canal_fil", Value: int64(0)},
		Field{Name: "canal_msg", Value: int64(42)}, Field{Name: "auteur", Value: "titulaire"},
		Field{Name: "dite_le", Value: "2026-11-01T09:00:00Z"}, Field{Name: "statut_verif", Value: "verifiee"},
		Field{Name: "source", Value: "notes"}, Field{Name: "citation", Value: "short answers"})
	insertStyle := func(id int64, status string, extra ...Field) {
		// A validated line must cite the owner's word (schema check): source stated by the
		// owner, approval row 1 above. Extra fields win over these defaults on the same column.
		source := "observe"
		fields := []Field{
			{Name: "id", Value: id}, {Name: "statut", Value: status},
			{Name: "source", Value: source}, {Name: "valide_du", Value: "2026-10-01T08:00:00Z"},
			{Name: "tutoiement", Value: "tu"}, {Name: "registre", Value: "familier"},
			{Name: "longueur", Value: "courte"}, {Name: "emojis", Value: "inconnu"},
			{Name: "confiance", Value: "haute"},
		}
		if status == "valide" {
			fields[2] = Field{Name: "source", Value: "dit_titulaire"}
			fields = append(fields, Field{Name: "parole_id", Value: int64(1)})
		}
		for _, candidate := range extra {
			replaced := false
			for i := range fields {
				if fields[i].Name == candidate.Name {
					fields[i] = candidate
					replaced = true
				}
			}
			if !replaced {
				fields = append(fields, candidate)
			}
		}
		insertRow(t, db, "style_titulaire", fields...)
	}
	// 1: older validated line for person 1, replaced by 5 and closed when 5 took over (the
	// perimetre index only holds open lines). 2: proposed for person 1.
	insertStyle(1, "valide", Field{Name: "personne_id", Value: int64(1)},
		Field{Name: "valide_au", Value: "2026-11-02T08:00:00Z"})
	insertStyle(2, "propose", Field{Name: "personne_id", Value: int64(1)},
		Field{Name: "registre", Value: "formel"}, Field{Name: "exemples", Value: `["a short example"]`})
	// 3: closed validated line for person 1 with a topic. 4: general (everyone) validated line.
	insertStyle(3, "valide", Field{Name: "personne_id", Value: int64(1)}, Field{Name: "sujet_id", Value: int64(3)},
		Field{Name: "valide_au", Value: "2026-11-01T08:00:00Z"})
	insertStyle(4, "valide", Field{Name: "canal_type", Value: "chat_1a1"})
	// 5: current validated line for person 1, replacing 1, with the owner's word.
	insertStyle(5, "valide", Field{Name: "personne_id", Value: int64(1)},
		Field{Name: "remplace_id", Value: int64(1)}, Field{Name: "parole_id", Value: int64(1)},
		Field{Name: "longueur", Value: "detaillee"})
	// 6: proposed line for person 2 on the topic; 7: a refused line, never resolved.
	insertStyle(6, "propose", Field{Name: "personne_id", Value: int64(2)}, Field{Name: "sujet_id", Value: int64(3)})
	insertStyle(7, "refuse", Field{Name: "personne_id", Value: int64(1)})
	insertRow(t, db, "historique",
		Field{Name: "table_nom", Value: "style_titulaire"}, Field{Name: "ligne_id", Value: int64(5)},
		Field{Name: "champ", Value: "statut"}, Field{Name: "avant", Value: "propose"},
		Field{Name: "apres", Value: "valide"}, Field{Name: "par", Value: "code"},
		Field{Name: "le", Value: "2026-11-02T08:00:00Z"})
}

func TestStyleListFiltersAndCutoff(t *testing.T) {
	db := openTestDB(t)
	seedStyleFixture(t, db)
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	before := historiqueRows(t, db)
	ctx := context.Background()
	active, _, err := db.StyleList(ctx, StyleListOptions{Translator: tr})
	if err != nil {
		t.Fatal(err)
	}
	if active.Count != 5 || active.Total != 5 || active.Truncated {
		t.Fatalf("current lines by default (closed excluded): %+v", active)
	}
	if active.Lines[0].ID != 7 {
		t.Fatalf("newest id first: %+v", active.Lines[0])
	}
	byID := map[int64]StyleLineView{}
	for _, line := range active.Lines {
		byID[line.ID] = line
	}
	if byID[5].Person == nil || *byID[5].Person != "acc-1" {
		t.Fatalf("the person slug shows: %+v", byID[5])
	}
	if byID[5].Topic == nil || *byID[5].Topic != "(all)" {
		t.Fatalf("no topic reads all: %+v", byID[5])
	}
	if byID[2].Status != "propose" || len(byID[2].Examples) != 1 {
		t.Fatalf("the proposed line with its example: %+v", byID[2])
	}
	all, _, err := db.StyleList(ctx, StyleListOptions{All: true, Translator: tr})
	if err != nil || all.Count != 7 {
		t.Fatalf("closed included on demand: %+v err %v", all, err)
	}
	proposed, _, err := db.StyleList(ctx, StyleListOptions{Status: "propose", Translator: tr})
	if err != nil || len(proposed.Lines) != 2 {
		t.Fatalf("by status: %+v err %v", proposed, err)
	}
	byPerson, _, err := db.StyleList(ctx, StyleListOptions{PersonRef: "acc-1", Translator: tr})
	if err != nil || len(byPerson.Lines) != 3 {
		t.Fatalf("by person (closed excluded): %+v err %v", byPerson, err)
	}
	byTopic, _, err := db.StyleList(ctx, StyleListOptions{TopicRef: "fixture-topic", Translator: tr})
	if err != nil || len(byTopic.Lines) != 1 || byTopic.Lines[0].ID != 6 {
		t.Fatalf("by topic slug: %+v err %v", byTopic, err)
	}
	one := 2
	warned := ""
	cut, _, err := db.StyleList(ctx, StyleListOptions{Limit: &one, Translator: tr, Warn: func(msg string) { warned = msg }})
	if err != nil || len(cut.Lines) != 2 || cut.Total != 5 || !cut.Truncated || warned == "" {
		t.Fatalf("cut list: %+v warned=%q err=%v", cut, warned, err)
	}
	if _, _, err := db.StyleList(ctx, StyleListOptions{Status: "maybe", Translator: tr}); !errors.Is(err, ErrInvalidStyleStatus) {
		t.Fatalf("a bad status: %v", err)
	}
	if _, _, err := db.StyleList(ctx, StyleListOptions{PersonRef: "nobody-fixture", Translator: tr}); !errors.Is(err, ErrPersonNotFound) {
		t.Fatalf("an unknown person: %v", err)
	}
	if _, _, err := db.StyleList(ctx, StyleListOptions{TopicRef: "no-such-topic", Translator: tr}); !errors.Is(err, ErrTopicNotFound) {
		t.Fatalf("an unknown topic: %v", err)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("a style list writes nothing")
	}
}

func TestStyleShowChainApprovalAndHistory(t *testing.T) {
	db := openTestDB(t)
	seedStyleFixture(t, db)
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	before := historiqueRows(t, db)
	ctx := context.Background()
	show, err := db.StyleShow(ctx, 5, tr)
	if err != nil {
		t.Fatal(err)
	}
	if show.ID != 5 || show.Length != "detaillee" || !show.InProgress {
		t.Fatalf("the card: %+v", show)
	}
	if len(show.ReplacesChain) != 1 || show.ReplacesChain[0].ID != 1 {
		t.Fatalf("the chain reaches the replaced line: %+v", show.ReplacesChain)
	}
	if show.Approval == nil || show.Approval.Source == nil || *show.Approval.Source != "notes" {
		t.Fatalf("the approval row: %+v", show.Approval)
	}
	if len(show.History) != 1 || show.History[0].Field != "statut" {
		t.Fatalf("the history: %+v", show.History)
	}
	if _, err := db.StyleShow(ctx, 999, tr); !errors.Is(err, ErrStyleNotFound) {
		t.Fatalf("a missing style: %v", err)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("a style show writes nothing")
	}
}

func TestStyleResolveValidatedProposedAndNone(t *testing.T) {
	db := openTestDB(t)
	seedStyleFixture(t, db)
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	before := historiqueRows(t, db)
	ctx := context.Background()
	got, _, err := db.StyleResolve(ctx, StyleResolveOptions{
		PersonRef: "acc-1", ChannelRef: "10", TopicRef: "fixture-topic", Translator: tr,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Validation != "valide" || got.Warning != nil {
		t.Fatalf("validated style, no warning: %+v", got)
	}
	if got.Context.Person == nil || *got.Context.Person != "acc-1" ||
		got.Context.Channel == nil || *got.Context.Channel != "Chat Ten" ||
		got.Context.Topic == nil || *got.Context.Topic != "fixture-topic" {
		t.Fatalf("the context: %+v", got.Context)
	}
	// Person 2 has only a proposed line on this topic (and no validated line matches there:
	// the general validated line is scoped to chat_1a1 without a channel here... it matches by
	// type only when a channel type is given, so resolve by channel type to see the proposed path
	// on a channel type with no validated line).
	proposedDB := openTestDB(t)
	seedPerson(t, proposedDB, 2, "acc-2", "Blair Sample")
	insertRow(t, proposedDB, "style_titulaire",
		Field{Name: "id", Value: int64(1)}, Field{Name: "statut", Value: "propose"},
		Field{Name: "source", Value: "observe"}, Field{Name: "valide_du", Value: "2026-10-01T08:00:00Z"},
		Field{Name: "personne_id", Value: int64(2)}, Field{Name: "tutoiement", Value: "vous"})
	proposed, _, err := proposedDB.StyleResolve(ctx, StyleResolveOptions{PersonRef: "acc-2", Translator: tr})
	if err != nil {
		t.Fatal(err)
	}
	if proposed.Validation != "non_validee" || proposed.Warning == nil || !strings.Contains(*proposed.Warning, "NOT validated") {
		t.Fatalf("a proposed style is never presented as validated: %+v", proposed)
	}
	none, _, err := proposedDB.StyleResolve(ctx, StyleResolveOptions{PersonRef: "acc-2", ChannelType: "agenda", Translator: tr})
	if err != nil {
		t.Fatal(err)
	}
	// The proposed person line has no channel constraint, so it still matches on agenda; use a
	// fresh person with no line at all for the none path.
	seedPerson(t, proposedDB, 3, "acc-3", "Case Example")
	none, _, err = proposedDB.StyleResolve(ctx, StyleResolveOptions{PersonRef: "acc-3", Translator: tr})
	if err != nil {
		t.Fatal(err)
	}
	if none.Validation != "aucun" || none.Warning == nil {
		t.Fatalf("no style at all: %+v", none)
	}
	_ = none
	if _, _, err := db.StyleResolve(ctx, StyleResolveOptions{PersonRef: "acc-1", ChannelRef: "Chat Ten", ChannelType: "agenda", Translator: tr}); !errors.Is(err, ErrStyleChannelTypeMismatch) {
		t.Fatalf("a channel type mismatch: %v", err)
	}
	if _, _, err := db.StyleResolve(ctx, StyleResolveOptions{PersonRef: "acc-1", ChannelRef: "999", Translator: tr}); !errors.Is(err, ErrStyleChannelNotFound) {
		t.Fatalf("an unknown channel id: %v", err)
	}
	if _, _, err := db.StyleResolve(ctx, StyleResolveOptions{PersonRef: "acc-1", ChannelRef: "No Such Channel", Translator: tr}); !errors.Is(err, ErrStyleChannelNotFound) {
		t.Fatalf("an unknown channel title: %v", err)
	}
	insertRow(t, db, "canal",
		Field{Name: "id", Value: int64(11)}, Field{Name: "systeme", Value: "demo"},
		Field{Name: "type", Value: "chat_1a1"}, Field{Name: "ref_externe", Value: "chat:11"},
		Field{Name: "titre", Value: "Chat Ten"})
	if _, _, err := db.StyleResolve(ctx, StyleResolveOptions{PersonRef: "acc-1", ChannelRef: "Chat Ten", Translator: tr}); !errors.Is(err, ErrStyleChannelAmbiguous) {
		t.Fatalf("an ambiguous channel title: %v", err)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("a style resolve writes nothing")
	}
}

func TestStyleToValidateGroupsAndLimit(t *testing.T) {
	db := openTestDB(t)
	seedStyleFixture(t, db)
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	before := historiqueRows(t, db)
	ctx := context.Background()
	result, err := db.StyleToValidate(ctx, nil, tr)
	if err != nil {
		t.Fatal(err)
	}
	// Proposed lines: 2 (person 1) and 6 (person 2 on the topic) — two groups.
	if result.Count != 2 || len(result.ToValidate) != 2 {
		t.Fatalf("one entry per contact/topic: %+v", result)
	}
	first := result.ToValidate[0]
	if len(first.IDs) != 1 || first.IDs[0] != 2 {
		t.Fatalf("the ids of the first group: %+v", first)
	}
	if !strings.Contains(first.Text, "#2") || !strings.Contains(first.Text, "a short example") {
		t.Fatalf("the text to put to the owner: %s", first.Text)
	}
	one := 1
	limited, err := db.StyleToValidate(ctx, &one, tr)
	if err != nil || limited.Count != 1 {
		t.Fatalf("the limit cuts the groups: %+v err %v", limited, err)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("a style to-validate writes nothing")
	}
}
