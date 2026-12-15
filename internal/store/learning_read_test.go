// Unit tests of `learning signals`: the families over a seeded base (people, free topic, case,
// mandate candidate, rule signals), masking, the family filter and its refusal, the cap, the
// maintenance due flag, and the read-only guarantee.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"errors"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

const learningNow = "2026-11-25T10:00:00Z"

func seedLearningFixture(t *testing.T, db *DB) {
	t.Helper()
	insertRow(t, db, "personne",
		Field{Name: "id", Value: int64(1)}, Field{Name: "slug", Value: "owner-seed"},
		Field{Name: "nom", Value: "Owner Example"}, Field{Name: "nature", Value: "humain"},
		Field{Name: "est_titulaire", Value: int64(1)})
	seedPerson(t, db, 2, "acc-2", "Alex Example")
	seedPerson(t, db, 3, "acc-3", "Blair Sample")
	insertRow(t, db, "canal",
		Field{Name: "id", Value: int64(10)}, Field{Name: "systeme", Value: "demo"},
		Field{Name: "type", Value: "conversation_mail"}, Field{Name: "ref_externe", Value: "mail:10"},
		Field{Name: "titre", Value: "Mail Ten"})
	insertRow(t, db, "canal_membre",
		Field{Name: "id", Value: int64(1)}, Field{Name: "canal_id", Value: int64(10)},
		Field{Name: "personne_id", Value: int64(2)})
	// Five received messages from person 2 inside the window.
	for i := 0; i < 5; i++ {
		insertRow(t, db, "message",
			Field{Name: "id", Value: int64(20 + i)}, Field{Name: "canal_id", Value: int64(10)},
			Field{Name: "auteur_personne_id", Value: int64(2)}, Field{Name: "emetteur", Value: "autrui"},
			Field{Name: "recu_le", Value: "2026-11-20T09:00:00Z"}, Field{Name: "statut", Value: "a_lire"})
	}
	// One received message from person 3, and three pre-flights naming them on two days.
	insertRow(t, db, "message",
		Field{Name: "id", Value: int64(30)}, Field{Name: "canal_id", Value: int64(10)},
		Field{Name: "auteur_personne_id", Value: int64(3)}, Field{Name: "emetteur", Value: "autrui"},
		Field{Name: "recu_le", Value: "2026-11-20T09:00:00Z"}, Field{Name: "statut", Value: "a_lire"})
	preflightDays := []string{"2026-11-20T09:00:00Z", "2026-11-20T10:00:00Z", "2026-11-24T09:00:00Z"}
	for i, day := range preflightDays {
		insertRow(t, db, "preflight",
			Field{Name: "id", Value: int64(40 + i)}, Field{Name: "canal_id", Value: int64(10)},
			Field{Name: "destinataires", Value: `[{"personne_id":3}]`},
			Field{Name: "sujet_texte", Value: "Lacroix fixture"},
			Field{Name: "engagement", Value: "non"}, Field{Name: "action", Value: "message"},
			Field{Name: "expire_le", Value: "2026-12-25T09:00:00Z"}, Field{Name: "cree_le", Value: day})
	}
	insertRow(t, db, "confiance",
		Field{Name: "id", Value: int64(1)}, Field{Name: "personne_id", Value: int64(3)},
		Field{Name: "niveau", Value: "moyenne"}, Field{Name: "source", Value: "observe"},
		Field{Name: "valide_du", Value: "2026-11-01T08:00:00Z"})
	insertRow(t, db, "fait_personne",
		Field{Name: "id", Value: int64(1)}, Field{Name: "personne_id", Value: int64(3)},
		Field{Name: "attribut", Value: "style_ton"}, Field{Name: "valeur", Value: "plain"},
		Field{Name: "source", Value: "suppose"}, Field{Name: "valide_du", Value: "2026-11-01T08:00:00Z"},
		Field{Name: "cree_le", Value: "2026-11-01T08:00:00Z"})
	insertRow(t, db, "style_titulaire",
		Field{Name: "id", Value: int64(1)}, Field{Name: "statut", Value: "propose"},
		Field{Name: "source", Value: "observe"}, Field{Name: "valide_du", Value: "2026-10-01T08:00:00Z"},
		Field{Name: "personne_id", Value: int64(3)}, Field{Name: "tutoiement", Value: "tu"},
		Field{Name: "cree_le", Value: "2026-10-01T08:00:00Z"})
	seedCase(t, db, 5, "Fixture case", "ouvert", "2026-11-20T08:00:00Z")
	// Six proposals validated as-is by the owner, plus one correction the day before now.
	for i := 0; i < 6; i++ {
		propID := int64(100 + i)
		insertRow(t, db, "proposition",
			Field{Name: "id", Value: propID}, Field{Name: "canal_id", Value: int64(10)},
			Field{Name: "message_id", Value: int64(20)}, Field{Name: "cree_le", Value: "2026-11-20T09:00:00Z"})
		insertRow(t, db, "reponse_titulaire",
			Field{Name: "id", Value: int64(100 + i)}, Field{Name: "proposition_id", Value: propID},
			Field{Name: "reponse", Value: "valide_tel_quel"}, Field{Name: "cree_le", Value: "2026-11-20T10:00:00Z"})
	}
	insertRow(t, db, "proposition",
		Field{Name: "id", Value: int64(200)}, Field{Name: "canal_id", Value: int64(10)},
		Field{Name: "message_id", Value: int64(20)}, Field{Name: "cree_le", Value: "2026-11-24T08:00:00Z"})
	insertRow(t, db, "reponse_titulaire",
		Field{Name: "id", Value: int64(200)}, Field{Name: "proposition_id", Value: int64(200)},
		Field{Name: "reponse", Value: "corrige"}, Field{Name: "cree_le", Value: "2026-11-24T09:00:00Z"})
	// One inferred rule about person 2: unconfirmed, and old enough to check the written-follow-up age.
	insertRow(t, db, "rule",
		Field{Name: "id", Value: int64(1)}, Field{Name: "texte", Value: "Keep fixture answers short."},
		Field{Name: "moments", Value: `["writing"]`}, Field{Name: "source", Value: "deduit"},
		Field{Name: "cree_le", Value: "2026-11-01T08:00:00Z"})
	insertRow(t, db, "rule_target",
		Field{Name: "id", Value: int64(1)}, Field{Name: "rule_id", Value: int64(1)},
		Field{Name: "personne_id", Value: int64(2)})
	// The trust signal of person 2 is in cooldown; the last maintenance was yesterday.
	insertRow(t, db, "signal_apprentissage",
		Field{Name: "id", Value: int64(1)}, Field{Name: "cle", Value: "confiance:personne:2"},
		Field{Name: "famille", Value: "confiance"}, Field{Name: "etat", Value: "emis"},
		Field{Name: "jusqu_a", Value: "2026-12-05T10:00:00Z"},
		Field{Name: "emis_le", Value: "2026-11-24T10:00:00Z"})
	insertRow(t, db, "curseur",
		Field{Name: "id", Value: int64(1)}, Field{Name: "systeme", Value: "apprentissage"},
		Field{Name: "compte_id", Value: int64(0)}, Field{Name: "cle", Value: "dernier_entre" + "tien"},
		Field{Name: "valeur", Value: "2026-11-24T10:00:00Z"}, Field{Name: "maj_le", Value: "2026-11-24T10:00:00Z"})
}

func learningKeysOf(signals []core.LearningSignal) map[string]bool {
	keys := map[string]bool{}
	for _, signal := range signals {
		keys[signal.Key] = true
	}
	return keys
}

func TestLearningSignalsFamiliesMaskedAndDue(t *testing.T) {
	db := openTestDB(t)
	seedLearningFixture(t, db)
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	before := historiqueRows(t, db)
	ctx := context.Background()
	result, err := db.LearningSignals(ctx, LearningSignalOptions{NowISO: learningNow, Location: parisLoc(t), Translator: tr})
	if err != nil {
		t.Fatal(err)
	}
	if result.Due {
		t.Fatalf("maintained yesterday, not due: %+v", result)
	}
	if result.WindowDays != 30 || result.Cap != 5 || result.IntervalDays != 3 {
		t.Fatalf("the resolved defaults: %+v", result)
	}
	if result.LastMaintenanceLocal == nil || *result.LastMaintenanceLocal != "2026-11-24T11:00+01:00" {
		t.Fatalf("the last maintenance local: %+v", result.LastMaintenanceLocal)
	}
	// Active: fiche x2, style x2, sujet, dossier, mandat, rule x2 (unconfirmed + correction) = 9.
	if result.ActiveTotal != 9 || result.MaskedTotal != 1 {
		t.Fatalf("totals: active %d masked %d signals %v", result.ActiveTotal, result.MaskedTotal, learningKeysOf(result.Signals))
	}
	if len(result.Signals) != 5 {
		t.Fatalf("the cap selects five: %v", learningKeysOf(result.Signals))
	}
	if result.ByFamily["rule"] != 2 || result.ByFamily["fiche"] != 2 || result.ByFamily["mandat"] != 1 {
		t.Fatalf("by family: %v", result.ByFamily)
	}
	if _, hasTrust := result.ByFamily["confiance"]; hasTrust {
		t.Fatalf("the masked trust signal is not active: %v", result.ByFamily)
	}
	all, err := db.LearningSignals(ctx, LearningSignalOptions{
		NowISO: learningNow, Limit: ptrTo(0), IncludeMasked: true, Location: parisLoc(t), Translator: tr,
	})
	if err != nil {
		t.Fatal(err)
	}
	keys := learningKeysOf(all.Signals)
	for _, key := range []string{
		"confiance:personne:2", "fiche:personne:2", "style:personne:2",
		"fiche:personne:3", "style:personne:3", "sujet:lacroix-fixture",
		"dossier:5", "mandat:10:2:0", "rule:unconfirmed:1", "rule:correction:200",
	} {
		if !keys[key] {
			t.Fatalf("missing signal %s in %v", key, keys)
		}
	}
	if len(all.Signals) != 10 {
		t.Fatalf("masked included at the end, all selected: %d", len(all.Signals))
	}
	ruleOnly, err := db.LearningSignals(ctx, LearningSignalOptions{
		NowISO: learningNow, Family: "rule", Location: parisLoc(t), Translator: tr,
	})
	if err != nil || ruleOnly.ActiveTotal != 2 {
		t.Fatalf("the rule family only: %+v err %v", ruleOnly, err)
	}
	if _, err := db.LearningSignals(ctx, LearningSignalOptions{NowISO: learningNow, Family: "unknown-family", Translator: tr}); !errors.Is(err, ErrUnknownLearningFamily) {
		t.Fatalf("an unknown family: %v", err)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("learning signals writes nothing")
	}
}

func ptrTo(value int) *int { return &value }
