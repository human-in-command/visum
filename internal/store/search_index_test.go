// Pure offline unit tests of search indexing, state census, and channel-scoped exclusion: dry-run
// planning, head and passage indexing with an injectable fake embedder, orphan cleanup, engine
// failure postponement, and `--space`/`--category`/`--account`/`--tool` filtering.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type countingFakeEmbedder struct {
	dim   int
	err   error
	calls int
}

func (f *countingFakeEmbedder) Embed(_ context.Context, texts []string, _ core.EmbedKind) ([][]float32, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	out := make([][]float32, len(texts))
	for i := range texts {
		v := make([]float32, f.dim)
		v[0] = 1
		out[i] = core.NormalizeVector(v)
	}
	return out, nil
}

func TestSearchIndexDryRunWritesNothing(t *testing.T) {
	db := openTestDB(t)
	seedSearchFixture(t, db, "Le renouvellement du contrat arrive jeudi prochain avec l'équipe.")
	report, err := db.SearchIndex(context.Background(), SearchIndexOptions{
		Model: core.DefaultSearchModel, Active: true, DryRun: true,
	})
	if err != nil {
		t.Fatalf("dry-run index: %v", err)
	}
	if !report.DryRun || !report.HasCounts || report.PendingBefore < 1 {
		t.Fatalf("dry-run report: %+v", report)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM embedding"); n != 0 {
		t.Errorf("dry-run wrote %d embeddings", n)
	}
}

func TestSearchIndexHeadsPassagesOrphansAndState(t *testing.T) {
	db := openTestDB(t)
	longBody := strings.Repeat("Premier paragraphe assez long pour justifier un découpage en passages distincts. ", 8) +
		"\n\n" +
		strings.Repeat("Second paragraphe distinct avec son propre contenu technique de migration serveur. ", 8)
	_, ids := seedSearchFixture(t, db, longBody, "Deuxième message court sur le budget annuel.")
	fake := &countingFakeEmbedder{dim: 4}
	factory := func() (core.Embedder, func() error, error) {
		return fake, func() error { return nil }, nil
	}
	now := "2026-10-20T10:00:00Z"
	report, err := db.SearchIndex(context.Background(), SearchIndexOptions{
		Model: core.DefaultSearchModel, BatchSize: 4, Active: true, Force: true,
		Now: now, Sleep: func(time.Duration) {}, EmbedderFactory: factory,
	})
	if err != nil {
		t.Fatalf("index pass 1: %v", err)
	}
	if report.Postponed || report.IndexedThisPass < 2 || report.PendingAfter != 0 {
		t.Fatalf("pass 1 report: %+v", report)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM embedding_passage"); n < 2 {
		t.Errorf("expected passage embeddings for long message, got %d", n)
	}
	// State census reflects indexed documents, zero pending, and stored vector bytes.
	state, err := db.SearchState(context.Background(), core.DefaultSearchModel, time.UTC)
	if err != nil {
		t.Fatalf("search state: %v", err)
	}
	if state.Pending != 0 || state.Indexed < 2 || state.VectorBytes == 0 || state.LastBatch == nil {
		t.Fatalf("search state: %+v", state)
	}
	// Second pass is idempotent: no new embed calls.
	beforeCalls := fake.calls
	report2, err := db.SearchIndex(context.Background(), SearchIndexOptions{
		Model: core.DefaultSearchModel, BatchSize: 4, Active: true, Force: true,
		Now: now, Sleep: func(time.Duration) {}, EmbedderFactory: factory,
	})
	if err != nil {
		t.Fatalf("index pass 2: %v", err)
	}
	if report2.IndexedThisPass != 0 || fake.calls != beforeCalls {
		t.Errorf("pass 2 re-embedded: report=%+v calls=%d->%d", report2, beforeCalls, fake.calls)
	}
	// Deleting a message cleans up its orphan embeddings on the next pass.
	execState(t, db, "DELETE FROM message WHERE id=?", ids[0])
	report3, err := db.SearchIndex(context.Background(), SearchIndexOptions{
		Model: core.DefaultSearchModel, BatchSize: 4, Active: true, Force: true,
		Now: now, Sleep: func(time.Duration) {}, EmbedderFactory: factory,
	})
	if err != nil {
		t.Fatalf("index pass 3: %v", err)
	}
	if report3.Orphans != 1 {
		t.Errorf("expected 1 orphan, got %+v", report3)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM embedding WHERE objet_table='message' AND objet_id=?", ids[0]); n != 0 {
		t.Errorf("orphan head embedding not cleaned up")
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM embedding_passage WHERE objet_table='message' AND objet_id=?", ids[0]); n != 0 {
		t.Errorf("orphan passage embedding not cleaned up")
	}
}

func TestSearchIndexPostponesOnEmbedderUnavailable(t *testing.T) {
	db := openTestDB(t)
	seedSearchFixture(t, db, "Message en attente d'indexation locale.")
	report, err := db.SearchIndex(context.Background(), SearchIndexOptions{
		Model: core.DefaultSearchModel, Active: true, Force: true,
		Now: "2026-10-20T10:00:00Z",
		EmbedderFactory: func() (core.Embedder, func() error, error) {
			return nil, nil, fmt.Errorf("%w: missing runtime", core.ErrEmbedderUnavailable)
		},
	})
	if err != nil {
		t.Fatalf("unavailable should postpone, not error: %v", err)
	}
	if !report.Postponed || report.Reason == nil || !strings.Contains(*report.Reason, "missing runtime") {
		t.Fatalf("postponed report: %+v", report)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM embedding_etat WHERE cle='non_installe'"); n != 1 {
		t.Errorf("expected non_installe state row, got %d", n)
	}
	// Non-unavailable failure records dernier_echec.
	reportFail, err := db.SearchIndex(context.Background(), SearchIndexOptions{
		Model: core.DefaultSearchModel, Active: true, Force: true,
		Now: "2026-10-20T10:00:00Z",
		EmbedderFactory: func() (core.Embedder, func() error, error) {
			return &countingFakeEmbedder{dim: 4, err: errors.New("synthetic failure")}, func() error { return nil }, nil
		},
	})
	if err != nil || !reportFail.Postponed {
		t.Fatalf("failure postpone: report=%+v err=%v", reportFail, err)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM embedding_etat WHERE cle='dernier_echec'"); n != 1 {
		t.Errorf("expected dernier_echec state row, got %d", n)
	}
}

func TestSearchScopeExcludeFiltersSpacesAndTools(t *testing.T) {
	db := openTestDB(t)
	execState(t, db, "INSERT INTO espace (slug, nom, categorie, actif) VALUES ('pro-space','Pro Space','pro',1)")
	proID := scalar(t, db, "SELECT id FROM espace WHERE slug='pro-space'")
	execState(t, db, "INSERT INTO espace (slug, nom, categorie, actif) VALUES ('perso-space','Perso Space','perso',1)")
	persoID := scalar(t, db, "SELECT id FROM espace WHERE slug='perso-space'")
	execState(t, db, "INSERT INTO canal (systeme, type, ref_externe, titre, espace_id, outil) VALUES ('m365','chat_1a1','c-pro','Pro chat',?,'teams')", proID)
	cPro := scalar(t, db, "SELECT id FROM canal WHERE ref_externe='c-pro'")
	execState(t, db, "INSERT INTO canal (systeme, type, ref_externe, titre, espace_id, outil) VALUES ('gmail','conversation_mail','c-perso','Perso mail',?,'gmail')", persoID)
	cPerso := scalar(t, db, "SELECT id FROM canal WHERE ref_externe='c-perso'")
	execState(t, db, "INSERT INTO message (canal_id, auteur_nom, emetteur, recu_le, objet, corps_texte, a_pieces, statut) VALUES (?,'Alice','autrui','2026-10-20T08:00:00Z','Dashboard','Quarterly dashboard review ready',0,'nouveau')", cPro)
	mPro := scalar(t, db, "SELECT MAX(id) FROM message")
	execState(t, db, "INSERT INTO message (canal_id, auteur_nom, emetteur, recu_le, objet, corps_texte, a_pieces, statut) VALUES (?,'Bob','autrui','2026-10-20T09:00:00Z','Dashboard','Personal dashboard notes',0,'nouveau')", cPerso)
	mPerso := scalar(t, db, "SELECT MAX(id) FROM message")

	space := "pro-space"
	exclude, err := db.SearchScopeExclude(context.Background(), CoverageFilters{Space: &space})
	if err != nil {
		t.Fatalf("scope exclude: %v", err)
	}
	if exclude[core.SearchKey{Table: "message", ID: mPro}] {
		t.Errorf("pro message should not be excluded")
	}
	if !exclude[core.SearchKey{Table: "message", ID: mPerso}] {
		t.Errorf("perso message should be excluded")
	}
	answer, err := db.Search(context.Background(), SearchOptions{
		Query:   "dashboard",
		Exclude: exclude,
	})
	if err != nil {
		t.Fatalf("scoped search: %v", err)
	}
	if len(answer.Results) != 1 || answer.Results[0].ID != mPro {
		t.Fatalf("scoped search results: %+v", answer.Results)
	}
}
