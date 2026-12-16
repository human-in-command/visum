// Tests of the shared triage read and the welcome blocks on a seeded base: derived states,
// grouped and per-message views, explained states, welcome fields, onboarding measurement —
// and the `historique` row count unchanged after every read.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// seedTriageBase writes a small base: an owner and two correspondents, a one-to-one chat, a
// mail conversation and a group chat, one message of each interesting shape, a follow-up
// rule for the known correspondent, and a case waiting for the owner past its deadline.
func seedTriageBase(t *testing.T, db *DB) (ids map[string]int64) {
	t.Helper()
	ids = map[string]int64{}
	// People and channels, by explicit ids for readable assertions.
	execState(t, db, "INSERT INTO personne (id, slug, nom, est_titulaire) VALUES (1, 'fx-owner', 'Fixture Owner', 1)")
	execState(t, db, "INSERT INTO personne (id, slug, nom) VALUES (2, 'fx-claire', 'Fixture Claire')")
	execState(t, db, "INSERT INTO personne (id, slug, nom) VALUES (3, 'fx-daniel', 'Fixture Daniel')")
	execState(t, db, "INSERT INTO canal (id, systeme, type, ref_externe, titre) VALUES (1, 'm365', 'chat_1a1', 'fx-chat-1', 'Fixture Chat')")
	execState(t, db, "INSERT INTO canal (id, systeme, type, ref_externe, titre) VALUES (2, 'm365', 'conversation_mail', 'fx-mail-1', 'Fixture Mail')")
	execState(t, db, "INSERT INTO canal (id, systeme, type, ref_externe, titre) VALUES (3, 'm365', 'chat_groupe', 'fx-group-1', 'Fixture Group')")
	// The owner wrote first in the chat: Claire is a known person there.
	execState(t, db, "INSERT INTO message (id, canal_id, ref_message, auteur_personne_id, auteur_nom, de_titulaire, emetteur, recu_le, corps_texte, statut) VALUES (10, 1, 'fx-m10', 1, 'Fixture Owner', 1, 'titulaire', '2026-10-19T08:00:00Z', 'First draft is ready.', 'clos')")
	execState(t, db, "INSERT INTO message (id, canal_id, ref_message, auteur_personne_id, auteur_nom, auteur_mail, emetteur, recu_le, corps_texte, statut, urgence) VALUES (11, 1, 'fx-m11', 2, 'Fixture Claire', 'claire@fixture.example', 'autrui', '2026-10-20T08:00:00Z', 'Could you send the status?', 'a_repondre', 'aucune')")
	execState(t, db, "INSERT INTO message (id, canal_id, ref_message, auteur_personne_id, auteur_nom, auteur_mail, emetteur, recu_le, objet, corps_texte, statut, urgence) VALUES (12, 2, 'fx-m12', 2, 'Fixture Claire', 'claire@fixture.example', 'autrui', '2026-10-20T07:00:00Z', 'Fixture subject', 'The renewal draft is attached.', 'a_lire', 'aucune')")
	execState(t, db, "INSERT INTO message_destinataire (message_id, personne_id, nom, mail, role) VALUES (12, 1, 'Fixture Owner', 'owner@fixture.example', 'to')")
	execState(t, db, "INSERT INTO message (id, canal_id, ref_message, auteur_personne_id, auteur_nom, emetteur, recu_le, corps_texte, statut, urgence) VALUES (13, 3, 'fx-m13', 3, 'Fixture Daniel', 'autrui', '2026-10-20T06:00:00Z', 'Nightly load finished.', 'nouveau', 'aucune')")
	execState(t, db, "INSERT INTO message (id, canal_id, ref_message, auteur_personne_id, auteur_nom, emetteur, recu_le, corps_texte, statut, urgence) VALUES (14, 1, 'fx-m14', 2, 'Fixture Claire', 'autrui', '2026-10-20T05:00:00Z', 'Thanks, received.', 'envoye', 'aucune')")
	// Sender rule: Claire is followed.
	execState(t, db, "INSERT INTO follow_rule (id, axe, personne_id, niveau, valide_du) VALUES (1, 'sender', 2, 'follow', '2026-10-01T08:00:00Z')")
	// A case waiting for the owner, past its deadline.
	execState(t, db, "INSERT INTO dossier (id, titre, etat, echeance) VALUES (1, 'Fixture Case', 'attente_titulaire', '2026-10-19T10:00:00Z')")
	ids["chat"] = 1
	ids["mail"] = 2
	ids["group"] = 3
	return ids
}

// countHistorique is the historical row count, the read-only witness of these tests.
func countHistorique(t *testing.T, db *DB) int64 {
	t.Helper()
	var n int64
	err := db.readConn(context.Background(), func(c *sql.Conn) error {
		return c.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM historique").Scan(&n)
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestTriageListDerivedStates(t *testing.T) {
	db := openTestDB(t)
	seedTriageBase(t, db)
	before := countHistorique(t, db)
	pairs, err := db.TriageList(context.Background(), TriageOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := countHistorique(t, db); got != before {
		t.Fatalf("historique changed on a read: %d -> %d", before, got)
	}
	if len(pairs) != 3 {
		t.Fatalf("open pairs: %+v", pairs)
	}
	byID := map[int64]TriagePair{}
	for _, pair := range pairs {
		byID[pair.Message.ID] = pair
	}
	if byID[11].State.State != core.StateToHandle || byID[11].State.Cause != "follow" {
		t.Fatalf("known sender under a follow rule: %+v", byID[11].State)
	}
	if byID[12].State.State != core.StateToHandle || byID[12].State.Cause != "follow" {
		t.Fatalf("mail of the followed sender: %+v", byID[12].State)
	}
	if byID[13].State.State != core.StateInformational {
		t.Fatalf("unknown group sender is informational: %+v", byID[13].State)
	}
	counts := core.CountStates(triageStatesOf(pairs))
	if counts[core.StateToHandle] != 2 || counts[core.StateInformational] != 1 {
		t.Fatalf("counts: %+v", counts)
	}
}

func TestTriageWhyEntries(t *testing.T) {
	db := openTestDB(t)
	seedTriageBase(t, db)
	entries, err := db.TriageWhy(context.Background(), []int64{11, 10, 14, 999}, TriageOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 4 {
		t.Fatalf("entries: %+v", entries)
	}
	if !entries[0].Found || entries[0].State == nil || *entries[0].State != core.StateToHandle {
		t.Fatalf("open entry: %+v", entries[0])
	}
	if entries[1].State == nil || *entries[1].State != core.StateHandledByOwner || entries[1].Cause != "own_message" {
		t.Fatalf("own message: %+v", entries[1])
	}
	if entries[2].State == nil || *entries[2].State != core.StateHandledByOwner || entries[2].Cause != "sent" {
		t.Fatalf("sent message: %+v", entries[2])
	}
	if entries[3].Found || entries[3].Cause != "not_found" || entries[3].State != nil {
		t.Fatalf("missing message: %+v", entries[3])
	}
}

func TestToHandleConversationsAndMessages(t *testing.T) {
	db := openTestDB(t)
	seedTriageBase(t, db)
	before := countHistorique(t, db)
	opts := ToHandleOptions{
		NowISO: "2026-10-20T10:00:00Z", Location: time.UTC, Limit: 50,
	}
	result, err := db.ToHandleConversations(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if got := countHistorique(t, db); got != before {
		t.Fatalf("historique changed on a read: %d -> %d", before, got)
	}
	if result.Total != 2 || result.CasesWaiting != 1 {
		t.Fatalf("total/cases waiting: %+v", result)
	}
	if len(result.Sections[core.ConversationSectionToHandle]) != 2 {
		t.Fatalf("to-handle section: %+v", result.Sections)
	}
	if len(result.Sections[core.ConversationSectionToRead]) != 0 {
		t.Fatalf("to-read section: %+v", result.Sections)
	}
	if len(result.Cases) != 1 || result.Cases[0].CaseID != 1 {
		t.Fatalf("cases: %+v", result.Cases)
	}
	if result.Cases[0].WorkingDays == nil || *result.Cases[0].WorkingDays != -1 {
		t.Fatalf("case working days: %+v", result.Cases[0])
	}
	messages, err := db.ToHandleMessages(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if messages.Total != 2 || len(messages.Messages) != 2 || messages.Messages[0].Summary.ID != 12 || messages.Messages[1].Summary.ID != 11 {
		t.Fatalf("messages view: %+v", messages)
	}
	if messages.Messages[0].State != core.StateToHandle {
		t.Fatalf("message state: %+v", messages.Messages[0])
	}
	if len(messages.ToRead) != 0 {
		t.Fatalf("to-read messages: %+v", messages.ToRead)
	}
}

func TestWelcomeBlocksAndReadOnly(t *testing.T) {
	db := openTestDB(t)
	seedTriageBase(t, db)
	execState(t, db, "INSERT INTO reglage (cle, valeur) VALUES ('titulaire_nom', 'Fixture Owner')")
	execState(t, db, "INSERT INTO reveil (id, le, agent, motif, detail, notify_ok) VALUES (1, '2026-10-20T09:00:00Z', 'fx-agent', 'message_entrant', '1 new message', 1)")
	execState(t, db, "INSERT INTO style_titulaire (personne_id, source, valide_du) VALUES (2, 'observe', '2026-10-19T08:00:00Z')")
	before := countHistorique(t, db)
	opts := WelcomeOptions{NowISO: "2026-10-20T10:00:00Z", Location: time.UTC}
	result, err := db.Welcome(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if got := countHistorique(t, db); got != before {
		t.Fatalf("historique changed on welcome: %d -> %d", before, got)
	}
	if result.Owner != "Fixture Owner" {
		t.Fatalf("owner: %q", result.Owner)
	}
	if len(result.OpenWakeups) != 1 || len(result.FailedWakeups) != 0 {
		t.Fatalf("wakeups: %+v failed %+v", result.OpenWakeups, result.FailedWakeups)
	}
	if result.ToHandle.Total != 2 || result.ToHandle.ToRead != 0 || result.ToHandle.Informational != 1 {
		t.Fatalf("to-handle resume: %+v", result.ToHandle)
	}
	if result.StylesToValidate != 1 {
		t.Fatalf("styles to validate: %d", result.StylesToValidate)
	}
	if len(result.FollowRules) != 1 || result.FollowRules[0].Axis != "sender" {
		t.Fatalf("follow rules: %+v", result.FollowRules)
	}
	if result.Phase == nil || *result.Phase != "adoption" {
		t.Fatalf("phase: %+v", result.Phase)
	}
}

func TestWelcomeVirginOnboarding(t *testing.T) {
	db := openTestDB(t)
	block, err := db.OnboardingBlock(context.Background(), "2026-10-20T10:00:00Z", time.UTC, nil)
	if err != nil {
		t.Fatal(err)
	}
	if block == nil || !block.Virgin {
		t.Fatalf("virgin block expected: %+v", block)
	}
	if len(block.Lines) != 2 {
		t.Fatalf("virgin lines: %+v", block.Lines)
	}
}

func TestWelcomePendingSourceOnboarding(t *testing.T) {
	db := openTestDB(t)
	execState(t, db, "INSERT INTO espace (id, slug, nom, categorie) VALUES (1, 'fx-pro', 'Fixture Pro', 'pro')")
	execState(t, db, "INSERT INTO compte (id, slug, espace_id, provider, actif, cree_le) VALUES (1, 'fx-m365', 1, 'm365', 1, '2026-10-19T10:00:00Z')")
	block, err := db.OnboardingBlock(context.Background(), "2026-10-20T10:00:00Z", time.UTC, nil)
	if err != nil {
		t.Fatal(err)
	}
	if block == nil || block.Virgin || len(block.Sources) != 1 {
		t.Fatalf("pending source block: %+v", block)
	}
	if block.Sources[0].Account != "fx-m365" || block.Sources[0].Passes != 0 {
		t.Fatalf("pending source: %+v", block.Sources[0])
	}
}
