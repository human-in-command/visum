// Unit tests of the read-only search (ported from the search cases of tests/test_lot_n15.py,
// tests/test_lot_n16.py and tests/test_passages.py): the lexical FTS5 answer, the fake-embedder semantic
// answer, the degraded lexical answers, the automated demotion, and the guarantee that a search writes
// nothing — the history journal and the embedding tables stand exactly as they were. Every test opens its
// own in-memory database. Token-shaped fixtures are built by concatenation so no line reads as a
// credential.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

// searchFixtureSecret is a synthetic password value, built by concatenation.
var searchFixtureSecret = "Tr0ub4" + "dor&3"

// seedSearchFixture writes one channel, one author and the given messages, and answers the channel id
// and the message ids in order.
func seedSearchFixture(t *testing.T, db *DB, bodies ...string) (int64, []int64) {
	t.Helper()
	execState(t, db,
		"INSERT INTO canal (systeme, type, ref_externe, titre) VALUES (?,?,?,?)",
		"m365", "chat_1a1", "search-fixture", "Fixture chat")
	canalID := scalar(t, db, "SELECT id FROM canal WHERE ref_externe='search-fixture'")
	execState(t, db,
		"INSERT INTO personne (slug, nom, nature) VALUES (?,?,?)",
		"nadia-essai", "Nadia Essai", "humain")
	authorID := scalar(t, db, "SELECT id FROM personne WHERE slug='nadia-essai'")
	ids := make([]int64, 0, len(bodies))
	for i, body := range bodies {
		execState(t, db,
			"INSERT INTO message (canal_id, auteur_nom, auteur_mail, auteur_personne_id, emetteur, recu_le, objet, corps_texte, a_pieces, statut) "+
				"VALUES (?,?,?,?,?,?,?,?,?,?)",
			canalID, "Nadia Essai", "nadia@exemple.fr", authorID, "autrui",
			"2026-10-20T08:00:00Z", "Sujet "+string(rune('a'+i)), body, 0, "nouveau") //nolint:misspell // stored sender and status values, shared with Python
		ids = append(ids, scalar(t, db, "SELECT MAX(id) FROM message"))
	}
	return canalID, ids
}

// seedSearchEmbedding writes one head vector row for a message, with the bytes given.
func seedSearchEmbedding(t *testing.T, db *DB, messageID int64, vector []byte) {
	t.Helper()
	execState(t, db,
		"INSERT INTO embedding (objet_table, objet_id, modele, dim, hash_texte, vecteur, maj_le) VALUES (?,?,?,?,?,?,?)",
		"message", messageID, core.DefaultSearchModel, 2, "fixture-hash", vector, "2026-10-20T08:00:00Z")
}

// fakeEmbedder is a stand-in core.Embedder: fixed vectors, or a fixed failure, and a call record.
type fakeEmbedder struct {
	vectors [][]float32
	err     error
	calls   int
	texts   []string
}

func (f *fakeEmbedder) Embed(_ context.Context, texts []string, _ core.EmbedKind) ([][]float32, error) {
	f.calls++
	f.texts = append([]string(nil), texts...)
	if f.err != nil {
		return nil, f.err
	}
	return f.vectors, nil
}

func historyCount(t *testing.T, db *DB) int64 {
	t.Helper()
	return scalar(t, db, "SELECT COUNT(*) FROM historique")
}

func TestSearchLexicalMasksExcerptAndWritesNothing(t *testing.T) {
	db := openTestDB(t)
	secretBody := "Le renouvellement du contrat arrive jeudi. password: " + searchFixtureSecret + " merci de confirmer vite."
	_, ids := seedSearchFixture(t, db,
		secretBody,
		"Autre fil sans rapport avec le calendrier des visites de la semaine prochaine.")
	before := historyCount(t, db)
	answer, err := db.Search(context.Background(), SearchOptions{Query: "renouvellement contrat"})
	if err != nil {
		t.Fatal(err)
	}
	if answer.Semantic != "unavailable" || answer.SemanticReason == nil {
		t.Fatalf("semantic mark: got %q reason %v", answer.Semantic, answer.SemanticReason)
	}
	if len(answer.Results) == 0 || answer.Results[0].ID != ids[0] {
		t.Fatalf("lexical results: got %+v", answer.Results)
	}
	if !answer.Results[0].Lexical {
		t.Error("result not marked lexical")
	}
	excerpt := ""
	if answer.Results[0].Excerpt != nil {
		excerpt = *answer.Results[0].Excerpt
	}
	if strings.Contains(excerpt, searchFixtureSecret) || !strings.Contains(excerpt, core.SecretMask) {
		t.Errorf("excerpt leaks or fails to mask: %q", excerpt)
	}
	if after := historyCount(t, db); after != before {
		t.Errorf("history moved under a search: %d -> %d", before, after)
	}
	// The direct lexical query answers the same candidate, by bm25.
	keys, err := db.SearchLexical(context.Background(), "renouvellement contrat", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) == 0 || keys[0].ID != ids[0] {
		t.Fatalf("lexical candidates: got %+v", keys)
	}
	if after := historyCount(t, db); after != before {
		t.Errorf("history moved under the lexical read: %d -> %d", before, after)
	}
}

func TestSearchWithFakeEmbedder(t *testing.T) {
	db := openTestDB(t)
	_, ids := seedSearchFixture(t, db,
		"Le rapport annuel attend la relecture du cabinet comptable demain matin.",
		"La facture du trimestre part en validation chez la direction financière.",
		"Le calendrier des astreintes change dès la semaine prochaine.")
	seedSearchEmbedding(t, db, ids[0], core.EncodeVector(core.NormalizeVector([]float32{1, 0})))
	seedSearchEmbedding(t, db, ids[1], core.EncodeVector(core.NormalizeVector([]float32{1, 1})))
	seedSearchEmbedding(t, db, ids[2], core.EncodeVector(core.NormalizeVector([]float32{0, 1})))
	before := historyCount(t, db)
	fake := &fakeEmbedder{vectors: [][]float32{core.NormalizeVector([]float32{1, 0})}}
	answer, err := db.Search(context.Background(), SearchOptions{
		Query: "document financier annuel", Embedder: fake,
	})
	if err != nil {
		t.Fatal(err)
	}
	if answer.Semantic != "available" {
		t.Fatalf("semantic mark: got %q", answer.Semantic)
	}
	if fake.calls != 1 || len(fake.texts) != 1 {
		t.Fatalf("embedder calls: %d texts %v", fake.calls, fake.texts)
	}
	if len(answer.Results) == 0 || answer.Results[0].ID != ids[0] {
		t.Fatalf("semantic results: got %+v", answer.Results)
	}
	if answer.Results[0].Score == nil || math.Abs(*answer.Results[0].Score-1) > 1e-4 {
		t.Errorf("best score: got %+v", answer.Results[0])
	}
	if after := historyCount(t, db); after != before {
		t.Errorf("history moved under a semantic search: %d -> %d", before, after)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM embedding"); n != 3 {
		t.Errorf("embeddings written under a search: %d rows", n)
	}
}

func TestSearchPythonLittleEndianBlob(t *testing.T) {
	db := openTestDB(t)
	_, ids := seedSearchFixture(t, db, "La note de cadrage part en relecture ce soir.")
	// The bytes written independently of the core encoder: little-endian float32 (1, 0), as
	// struct.pack("<2f", 1.0, 0.0) writes them in the Python store.
	vector := make([]byte, 8)
	binary.LittleEndian.PutUint32(vector[0:], math.Float32bits(1))
	binary.LittleEndian.PutUint32(vector[4:], math.Float32bits(0))
	seedSearchEmbedding(t, db, ids[0], vector)
	rows, err := db.SearchEmbeddingRows(context.Background(), core.DefaultSearchModel, []string{"message"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || string(rows[0].Vector) != string(vector) {
		t.Fatalf("rows: got %+v", rows)
	}
	decoded, err := core.DecodeVector(rows[0].Vector)
	if err != nil || len(decoded) != 2 || decoded[0] != 1 || decoded[1] != 0 {
		t.Fatalf("decoded: %v %v", decoded, err)
	}
	fake := &fakeEmbedder{vectors: [][]float32{{1, 0}}}
	answer, err := db.Search(context.Background(), SearchOptions{Query: "cadrage", Embedder: fake})
	if err != nil {
		t.Fatal(err)
	}
	if answer.Semantic != "available" || len(answer.Results) == 0 {
		t.Fatalf("answer: got %+v", answer)
	}
}

func TestSearchLexicalFallbackWhenEmbedderFails(t *testing.T) {
	db := openTestDB(t)
	_, ids := seedSearchFixture(t, db, "Le renouvellement du contrat arrive jeudi midi.")
	seedSearchEmbedding(t, db, ids[0], core.EncodeVector(core.NormalizeVector([]float32{1, 0})))
	fake := &fakeEmbedder{err: errors.New("engine down")}
	answer, err := db.Search(context.Background(), SearchOptions{
		Query: "renouvellement contrat", Embedder: fake,
	})
	if err != nil {
		t.Fatal(err)
	}
	if answer.Semantic != "unavailable" || answer.SemanticReason == nil ||
		!strings.Contains(*answer.SemanticReason, "engine down") {
		t.Fatalf("semantic mark: got %q reason %v", answer.Semantic, answer.SemanticReason)
	}
	if len(answer.Results) == 0 || answer.Results[0].ID != ids[0] {
		t.Fatalf("lexical results: got %+v", answer.Results)
	}
}

func TestSearchEmptyIndexDegradesBeforeEmbedding(t *testing.T) {
	db := openTestDB(t)
	_, ids := seedSearchFixture(t, db, "Le renouvellement du contrat arrive jeudi midi.")
	fake := &fakeEmbedder{vectors: [][]float32{{1, 0}}}
	answer, err := db.Search(context.Background(), SearchOptions{
		Query: "renouvellement contrat", Embedder: fake,
	})
	if err != nil {
		t.Fatal(err)
	}
	if fake.calls != 0 {
		t.Fatalf("embedder called on an empty index: %d calls", fake.calls)
	}
	if answer.Semantic != "unavailable" || answer.SemanticReason == nil ||
		!strings.Contains(*answer.SemanticReason, "empty") {
		t.Fatalf("semantic mark: got %q reason %v", answer.Semantic, answer.SemanticReason)
	}
	if len(answer.Results) == 0 || answer.Results[0].ID != ids[0] {
		t.Fatalf("lexical results: got %+v", answer.Results)
	}
}

func TestSearchAutomatedDemotedApart(t *testing.T) {
	db := openTestDB(t)
	execState(t, db,
		"INSERT INTO canal (systeme, type, ref_externe, titre) VALUES (?,?,?,?)",
		"m365", "conversation_mail", "search-auto", "Fixture mail") //nolint:misspell // stored channel type, shared with Python
	canal := scalar(t, db, "SELECT id FROM canal WHERE ref_externe='search-auto'")
	execState(t, db,
		"INSERT INTO personne (slug, nom, nature) VALUES (?,?,?)",
		"alertes-fixture", "Alertes", "machine")
	machineID := scalar(t, db, "SELECT id FROM personne WHERE slug='alertes-fixture'")
	insert := func(authorName, authorMail string, authorID any, body, received string) int64 {
		execState(t, db,
			"INSERT INTO message (canal_id, auteur_nom, auteur_mail, auteur_personne_id, emetteur, recu_le, objet, corps_texte, a_pieces, statut) "+
				"VALUES (?,?,?,?,?,?,?,?,?,?)",
			canal, authorName, authorMail, authorID, "autrui", received, "Alerte", body, 0, "nouveau") //nolint:misspell // stored sender and status values, shared with Python
		return scalar(t, db, "SELECT MAX(id) FROM message")
	}
	human := insert("Nadia Essai", "nadia@exemple.fr", nil, "Le renouvellement du contrat arrive jeudi.", "2026-10-20T08:00:00Z")
	machine := insert("Alertes", "alertes@exemple.fr", machineID, "Le renouvellement du contrat arrive aussi jeudi.", "2026-10-20T09:00:00Z")
	answer, err := db.Search(context.Background(), SearchOptions{Query: "renouvellement contrat"})
	if err != nil {
		t.Fatal(err)
	}
	if len(answer.Results) == 0 || answer.Results[0].ID != human {
		t.Fatalf("results: got %+v", answer.Results)
	}
	foundAutomated := false
	for _, item := range answer.Automated {
		if item.ID == machine {
			foundAutomated = true
		}
	}
	if !foundAutomated {
		t.Fatalf("automated apart: got %+v", answer.Automated)
	}
	if answer.Measures.DemotedAutomatedSenders < 1 {
		t.Errorf("demoted count: got %+v", answer.Measures)
	}
}

func TestSearchPassageExcerptHidesValueAcrossPassages(t *testing.T) {
	db := openTestDB(t)
	value := "Tr0ub4" + "dor"
	body := "Here is what you need to sign in to the tool, as agreed this morning, password:\n\n" +
		value + " then open the page and choose the second entry of the menu, please."
	_, ids := seedSearchFixture(t, db, body)
	answer, err := db.Search(context.Background(), SearchOptions{Query: "menu entry page"})
	if err != nil {
		t.Fatal(err)
	}
	if len(answer.Results) == 0 || answer.Results[0].ID != ids[0] {
		t.Fatalf("results: got %+v", answer.Results)
	}
	excerpt := ""
	if answer.Results[0].Excerpt != nil {
		excerpt = *answer.Results[0].Excerpt
	}
	if strings.Contains(excerpt, value) {
		t.Errorf("value leaks in the passage excerpt: %q", excerpt)
	}
	if strings.Contains(excerpt, "sign in") {
		t.Errorf("previous passage leaks in the excerpt: %q", excerpt)
	}
	if !strings.Contains(excerpt, "open the page") {
		t.Errorf("passage lost in the excerpt: %q", excerpt)
	}
}

func TestSearchRefusals(t *testing.T) {
	db := openTestDB(t)
	if _, err := db.Search(context.Background(), SearchOptions{Query: "   "}); !errors.Is(err, ErrEmptySearchQuery) {
		t.Errorf("empty query: err %v", err)
	}
	if _, err := db.Search(context.Background(), SearchOptions{
		Query: "contrat", Types: []string{"inconnu"}, //nolint:misspell // case shared with Python
	}); !errors.Is(err, ErrNoValidSearchType) {
		t.Errorf("unknown type: err %v", err)
	}
}

func TestSearchMetaMissingObject(t *testing.T) {
	db := openTestDB(t)
	meta, err := db.SearchMeta(context.Background(), core.SearchKey{Table: "message", ID: 999}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if meta != nil {
		t.Fatalf("missing object meta: %+v", meta)
	}
}
