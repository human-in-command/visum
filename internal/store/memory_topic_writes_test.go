// Unit tests of the topic writes: the topic creation with its journal, the update that changes
// only what differs, the repository resolution by exact name then by comparison key, and the
// topic-repository link with its versions and the protection of a link the owner stated. In-memory
// databases only, closed at the end of each test.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"errors"
	"testing"
)

func TestTopicSetCreatesANewTopic(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	insertRow(t, db, "depot", Field{Name: "id", Value: int64(1)}, Field{Name: "nom", Value: "Fixture Repo"})

	result, err := db.TopicSet(ctx, TopicSetInput{
		Slug: "budget", Caption: strPtr("Budget"), Scope: strPtr("titulaire_seul"),
		Repo: strPtr("Fixture Repo"), Keywords: strPtr("budget, frais"),
		By: "assistant", Now: "2026-12-17T10:00:00Z"})
	if err != nil || !result.Created || result.ID == 0 || result.Slug != "budget" {
		t.Fatalf("create: %+v %v", result, err)
	}
	if len(result.Modified) != 0 {
		t.Errorf("a creation modifies nothing: %+v", result.Modified)
	}
	row := storeOne(t, db, "SELECT * FROM sujet WHERE id=?", result.ID)
	if row == nil {
		t.Fatal("the topic is there")
	}
	if row["libelle"] != "Budget" || row["perimetre"] != "titulaire_seul" || row["mots_cles"] != "budget, frais" {
		t.Errorf("the topic carries its columns: %+v", row)
	}
	if n := scalar(t, db, "SELECT depot_id FROM sujet WHERE id=?", result.ID); n != 1 {
		t.Errorf("the repository is linked: %d", n)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM historique WHERE table_nom='sujet' AND ligne_id=?", result.ID); n != 5 {
		t.Errorf("every column is journaled: %d", n)
	}
}

func TestTopicSetUpdatesOnlyWhatDiffers(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	insertRow(t, db, "sujet", Field{Name: "id", Value: int64(1)},
		Field{Name: "slug", Value: "budget"}, Field{Name: "libelle", Value: "Budget"},
		Field{Name: "mots_cles", Value: "budget"})

	result, err := db.TopicSet(ctx, TopicSetInput{
		Slug: "budget", Caption: strPtr("Budget"), Keywords: strPtr("budget, frais"),
		By: "assistant", Now: "2026-12-17T10:00:00Z"})
	if err != nil || result.Created || result.ID != 1 {
		t.Fatalf("update: %+v %v", result, err)
	}
	if len(result.Modified) != 1 || result.Modified[0] != "mots_cles" {
		t.Errorf("only the keywords changed: %+v", result.Modified)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM historique WHERE table_nom='sujet' AND ligne_id=1"); n != 1 {
		t.Errorf("one journal line: %d", n)
	}
}

func TestTopicSetWithoutOptionsChangesNothing(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	insertRow(t, db, "sujet", Field{Name: "id", Value: int64(1)},
		Field{Name: "slug", Value: "budget"}, Field{Name: "libelle", Value: "Budget"})

	result, err := db.TopicSet(ctx, TopicSetInput{Slug: "budget", By: "assistant", Now: "2026-12-17T10:00:00Z"})
	if err != nil || result.Created || result.ID != 1 || len(result.Modified) != 0 {
		t.Fatalf("a bare update changes nothing: %+v %v", result, err)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM historique WHERE table_nom='sujet'"); n != 0 {
		t.Errorf("nothing is journaled: %d", n)
	}
}

func TestTopicSetRefusesANewTopicWithoutCaption(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	if _, err := db.TopicSet(ctx, TopicSetInput{Slug: "budget", By: "assistant"}); !errors.Is(err, ErrTopicCaptionRequired) {
		t.Errorf("a new topic needs a caption: %v", err)
	}
	if _, err := db.TopicSet(ctx, TopicSetInput{Slug: "budget", Caption: strPtr(""), By: "assistant"}); !errors.Is(err, ErrTopicCaptionRequired) {
		t.Errorf("an empty caption is no caption: %v", err)
	}
}

func TestTopicSetResolvesTheRepoByExactName(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	insertRow(t, db, "depot", Field{Name: "id", Value: int64(1)}, Field{Name: "nom", Value: "Fixture Repo"})

	result, err := db.TopicSet(ctx, TopicSetInput{Slug: "budget", Caption: strPtr("Budget"), Repo: strPtr("Fixture Repo")})
	if err != nil || !result.Created {
		t.Fatalf("by exact name: %+v %v", result, err)
	}
	if _, err := db.TopicSet(ctx, TopicSetInput{Slug: "autre", Caption: strPtr("Autre"), Repo: strPtr("inconnu")}); !errors.Is(err, ErrRepoUnknown) {
		t.Errorf("an unknown repository: %v", err)
	}
}

func TestTopicRepoSetResolvesTheRepository(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	insertRow(t, db, "sujet", Field{Name: "id", Value: int64(1)},
		Field{Name: "slug", Value: "budget"}, Field{Name: "libelle", Value: "Budget"})
	insertRow(t, db, "depot", Field{Name: "id", Value: int64(1)}, Field{Name: "nom", Value: "Fixture Repo"})
	insertRow(t, db, "depot", Field{Name: "id", Value: int64(2)}, Field{Name: "nom", Value: "Ancien Depot"},
		Field{Name: "valide_au", Value: "2026-01-01T00:00:00Z"})

	byKey, err := db.TopicRepoSet(ctx, TopicRepoSetInput{
		TopicRef: "budget", RepoRef: "fixture/repo", By: "assistant", Now: "2026-12-17T10:00:00Z"})
	if err != nil || !byKey.Wrote || byKey.RepoName != "Fixture Repo" {
		t.Fatalf("by comparison key: %+v %v", byKey, err)
	}
	byID, err := db.TopicRepoSet(ctx, TopicRepoSetInput{
		TopicRef: "budget", RepoRef: "1", Rank: 2, By: "assistant", Now: "2026-12-17T11:00:00Z"})
	if err != nil || !byID.Wrote || byID.RepoName != "Fixture Repo" {
		t.Fatalf("by id: %+v %v", byID, err)
	}
	if _, err := db.TopicRepoSet(ctx, TopicRepoSetInput{
		TopicRef: "budget", RepoRef: "Ancien Depot"}); !errors.Is(err, ErrRepoNotFound) {
		t.Errorf("a closed depot is not a depot: %v", err)
	}
}

func TestTopicRepoSetWritesANewLink(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	insertRow(t, db, "sujet", Field{Name: "id", Value: int64(1)},
		Field{Name: "slug", Value: "budget"}, Field{Name: "libelle", Value: "Budget"})
	insertRow(t, db, "depot", Field{Name: "id", Value: int64(1)}, Field{Name: "nom", Value: "Fixture Repo"})

	result, err := db.TopicRepoSet(ctx, TopicRepoSetInput{
		TopicRef: "budget", RepoRef: "Fixture Repo", Rank: 2, Reason: strPtr("le principal"),
		By: "assistant", Now: "2026-12-17T10:00:00Z"})
	if err != nil || !result.Wrote || result.Conserved || result.Rank != 2 {
		t.Fatalf("write: %+v %v", result, err)
	}
	if result.TopicSlug != "budget" || result.RepoName != "Fixture Repo" {
		t.Errorf("the references are echoed: %+v", result)
	}
	link := storeOne(t, db, "SELECT * FROM sujet_depot WHERE valide_au IS NULL")
	if link == nil || link["rang"] != int64(2) || link["source"] != "suppose" {
		t.Fatalf("the link is there: %+v", link)
	}
	// Rank 2 leaves the topic's primary repository untouched.
	if n := scalar(t, db, "SELECT COUNT(*) FROM historique WHERE table_nom='sujet'"); n != 0 {
		t.Errorf("a rank above 1 touches no topic: %d", n)
	}
}

func TestTopicRepoSetRankOneMakesTheRepositoryPrimary(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	insertRow(t, db, "sujet", Field{Name: "id", Value: int64(1)},
		Field{Name: "slug", Value: "budget"}, Field{Name: "libelle", Value: "Budget"})
	insertRow(t, db, "depot", Field{Name: "id", Value: int64(1)}, Field{Name: "nom", Value: "Fixture Repo"})

	result, err := db.TopicRepoSet(ctx, TopicRepoSetInput{
		TopicRef: "1", RepoRef: "1", By: "assistant", Now: "2026-12-17T10:00:00Z"})
	if err != nil || !result.Wrote || result.Rank != 1 {
		t.Fatalf("write: %+v %v", result, err)
	}
	if n := scalar(t, db, "SELECT depot_id FROM sujet WHERE id=1"); n != 1 {
		t.Errorf("the topic points at its primary repository: %d", n)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM historique WHERE table_nom='sujet' AND champ='depot_id'"); n != 1 {
		t.Errorf("the change is journaled: %d", n)
	}
}

func TestTopicRepoSetVersionsAChangedLink(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	insertRow(t, db, "sujet", Field{Name: "id", Value: int64(1)},
		Field{Name: "slug", Value: "budget"}, Field{Name: "libelle", Value: "Budget"})
	insertRow(t, db, "depot", Field{Name: "id", Value: int64(1)}, Field{Name: "nom", Value: "Fixture Repo"})

	first, err := db.TopicRepoSet(ctx, TopicRepoSetInput{
		TopicRef: "budget", RepoRef: "Fixture Repo", Rank: 1, By: "assistant", Now: "2026-12-17T10:00:00Z"})
	if err != nil || !first.Wrote {
		t.Fatalf("first: %+v %v", first, err)
	}
	same, err := db.TopicRepoSet(ctx, TopicRepoSetInput{
		TopicRef: "budget", RepoRef: "Fixture Repo", Rank: 1, By: "assistant", Now: "2026-12-17T11:00:00Z"})
	if err != nil || same.Wrote || same.Conserved {
		t.Fatalf("the same link changes nothing: %+v %v", same, err)
	}
	second, err := db.TopicRepoSet(ctx, TopicRepoSetInput{
		TopicRef: "budget", RepoRef: "Fixture Repo", Rank: 2, By: "assistant", Now: "2026-12-17T12:00:00Z"})
	if err != nil || !second.Wrote || second.Rank != 2 {
		t.Fatalf("a new rank versions: %+v %v", second, err)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM sujet_depot WHERE valide_au IS NULL"); n != 1 {
		t.Errorf("one current version: %d", n)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM sujet_depot WHERE valide_au IS NOT NULL"); n != 1 {
		t.Errorf("one closed version: %d", n)
	}
}

func TestTopicRepoSetKeepsAStatedLink(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	insertRow(t, db, "sujet", Field{Name: "id", Value: int64(1)},
		Field{Name: "slug", Value: "budget"}, Field{Name: "libelle", Value: "Budget"})
	insertRow(t, db, "depot", Field{Name: "id", Value: int64(1)}, Field{Name: "nom", Value: "Fixture Repo"})
	insertRow(t, db, "parole", Field{Name: "id", Value: int64(1)}, Field{Name: "canal_fil", Value: int64(1)},
		Field{Name: "canal_msg", Value: int64(1)}, Field{Name: "statut_verif", Value: "verifiee"},
		Field{Name: "source", Value: "bridge"})

	_, err := db.TopicRepoSet(ctx, TopicRepoSetInput{
		TopicRef: "budget", RepoRef: "Fixture Repo", Rank: 1, Source: "dit_titulaire",
		ParoleID: 1, By: "titulaire", Now: "2026-12-17T10:00:00Z"})
	if err != nil {
		t.Fatalf("the stated link: %v", err)
	}
	kept, err := db.TopicRepoSet(ctx, TopicRepoSetInput{
		TopicRef: "budget", RepoRef: "Fixture Repo", Rank: 2, Source: "suppose", By: "assistant", Now: "2026-12-17T11:00:00Z"})
	if err != nil || !kept.Conserved || kept.Wrote || kept.Rank != 0 {
		t.Fatalf("a weaker source keeps the stated link: %+v %v", kept, err)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM sujet_depot"); n != 1 {
		t.Errorf("nothing is versioned: %d", n)
	}
	stronger, err := db.TopicRepoSet(ctx, TopicRepoSetInput{
		TopicRef: "budget", RepoRef: "Fixture Repo", Rank: 2, Source: "dit_titulaire",
		ParoleID: 1, By: "titulaire", Now: "2026-12-17T12:00:00Z"})
	if err != nil || !stronger.Wrote || stronger.Conserved {
		t.Fatalf("a stated source versions: %+v %v", stronger, err)
	}
}

func TestTopicRepoSetRefusesABelowOneRank(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	insertRow(t, db, "sujet", Field{Name: "id", Value: int64(1)},
		Field{Name: "slug", Value: "budget"}, Field{Name: "libelle", Value: "Budget"})
	insertRow(t, db, "depot", Field{Name: "id", Value: int64(1)}, Field{Name: "nom", Value: "Fixture Repo"})

	if _, err := db.TopicRepoSet(ctx, TopicRepoSetInput{
		TopicRef: "budget", RepoRef: "Fixture Repo", Rank: -1, By: "assistant"}); !errors.Is(err, ErrRankStartsAtOne) {
		t.Errorf("a rank below 1: %v", err)
	}
}

func TestTopicRepoSetRefusesWhatItDoesNotKnow(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	insertRow(t, db, "depot", Field{Name: "id", Value: int64(1)}, Field{Name: "nom", Value: "Fixture Repo"})

	if _, err := db.TopicRepoSet(ctx, TopicRepoSetInput{
		TopicRef: "inconnu", RepoRef: "Fixture Repo"}); !errors.Is(err, ErrTopicNotFound) {
		t.Errorf("an unknown topic: %v", err)
	}
	insertRow(t, db, "sujet", Field{Name: "id", Value: int64(1)},
		Field{Name: "slug", Value: "budget"}, Field{Name: "libelle", Value: "Budget"})
	if _, err := db.TopicRepoSet(ctx, TopicRepoSetInput{
		TopicRef: "budget", RepoRef: "inconnu"}); !errors.Is(err, ErrRepoNotFound) {
		t.Errorf("an unknown repository: %v", err)
	}
}
