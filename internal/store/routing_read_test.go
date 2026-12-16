// Unit tests of the routing reads: repo list and show, coverage, the local route with a person, an
// external router answering and failing over, and the read-only guarantee.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"errors"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func seedRoutingFixture(t *testing.T, db *DB) {
	t.Helper()
	insertRow(t, db, "depot",
		Field{Name: "id", Value: int64(1)}, Field{Name: "nom", Value: "repo-fixture-one"},
		Field{Name: "chemin", Value: "/srv/fixture-one"}, Field{Name: "statut_routage", Value: "qualifie"},
		Field{Name: "valide_du", Value: "2026-01-01T08:00:00Z"})
	insertRow(t, db, "depot",
		Field{Name: "id", Value: int64(2)}, Field{Name: "nom", Value: "repo-fixture-two"},
		Field{Name: "statut_routage", Value: "a_qualifier"}, Field{Name: "valide_du", Value: "2026-01-01T08:00:00Z"})
	insertRow(t, db, "depot_poste",
		Field{Name: "depot_id", Value: int64(1)}, Field{Name: "poste", Value: "box-one"},
		Field{Name: "ordre", Value: int64(1)}, Field{Name: "chemin", Value: "/srv/fixture-one"},
		Field{Name: "source", Value: "observe"}, Field{Name: "valide_du", Value: "2026-01-01T08:00:00Z"})
	insertRow(t, db, "depot_agent",
		Field{Name: "depot_id", Value: int64(1)}, Field{Name: "adresse", Value: "agent@box-one"},
		Field{Name: "source", Value: "referentiel"}, Field{Name: "valide_du", Value: "2026-01-01T08:00:00Z"})
	insertRow(t, db, "sujet",
		Field{Name: "id", Value: int64(7)}, Field{Name: "slug", Value: "fixture-topic"},
		Field{Name: "libelle", Value: "Fixture Topic"})
	insertRow(t, db, "sujet",
		Field{Name: "id", Value: int64(8)}, Field{Name: "slug", Value: "orphan-topic"},
		Field{Name: "libelle", Value: "Orphan Topic"})
	insertRow(t, db, "sujet_depot",
		Field{Name: "sujet_id", Value: int64(7)}, Field{Name: "depot_id", Value: int64(1)},
		Field{Name: "rang", Value: int64(1)}, Field{Name: "source", Value: "referentiel"},
		Field{Name: "valide_du", Value: "2026-01-01T08:00:00Z"})
	seedPerson(t, db, 5, "acc-5", "Pat Sample")
	insertRow(t, db, "personne_sujet",
		Field{Name: "personne_id", Value: int64(5)}, Field{Name: "sujet_id", Value: int64(7)},
		Field{Name: "valide_du", Value: "2026-01-01T08:00:00Z"})
}

func TestRepoListShowAndCoverage(t *testing.T) {
	db := openTestDB(t)
	seedRoutingFixture(t, db)
	ctx := context.Background()
	before := historiqueRows(t, db)
	list, err := db.RepoList(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Repos) != 2 || list.Qualified != 1 || list.ToQualify != 1 {
		t.Fatalf("repo list: %+v", list)
	}
	if list.Repos[0].Name != "repo-fixture-one" || len(list.Repos[0].Machines) != 1 ||
		list.Repos[0].Machines[0] != "1:box-one" || len(list.Repos[0].Agents) != 1 {
		t.Fatalf("qualified repo line: %+v", list.Repos[0])
	}
	if len(list.Repos[1].Missing) != 2 {
		t.Fatalf("the bare repo lacks machine and agent: %+v", list.Repos[1])
	}
	filtered, err := db.RepoList(ctx, "qualifie") //nolint:misspell // stored routing status, shared with Python
	if err != nil || len(filtered.Repos) != 1 {
		t.Fatalf("status filter: %+v (%v)", filtered, err)
	}
	show, err := db.RepoShow(ctx, "Repo Fixture One")
	if err != nil {
		t.Fatal(err)
	}
	if show.Repo.ID != 1 || len(show.Topics) != 1 || show.Topics[0].Slug != "fixture-topic" {
		t.Fatalf("repo show by folded name: %+v", show)
	}
	if _, err := db.RepoShow(ctx, "no-such-repo"); !errors.Is(err, ErrRepoNotFound) {
		t.Fatalf("an absent repo: %v", err)
	}
	coverage, err := db.RoutingCoverage(ctx, "base", nil)
	if err != nil {
		t.Fatal(err)
	}
	if coverage.Topics.Total != 2 || coverage.Topics.WithRepo != 1 || len(coverage.Topics.WithoutRepo) != 1 {
		t.Fatalf("topic coverage: %+v", coverage.Topics)
	}
	if coverage.Repos.Total != 2 || coverage.Repos.Qualified != 1 ||
		len(coverage.Repos.WithoutMachine) != 1 || len(coverage.Repos.WithoutAgent) != 1 ||
		len(coverage.Repos.WithoutTopic) != 1 {
		t.Fatalf("repo coverage: %+v", coverage.Repos)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("routing reads write nothing")
	}
}

type fakeExternalRouter struct {
	outcome core.ExternalOutcome
	err     error
}

func (f fakeExternalRouter) WhoHandles(_ context.Context, _ core.RoutingRequest) (core.ExternalOutcome, error) {
	return f.outcome, f.err
}

func (f fakeExternalRouter) Projects(_ context.Context) ([]core.ExternalProject, bool, error) {
	return nil, false, nil
}

func TestRouteLocalExternalAndFallback(t *testing.T) {
	db := openTestDB(t)
	seedRoutingFixture(t, db)
	ctx := context.Background()
	before := historiqueRows(t, db)
	local, err := db.Route(ctx, RouteOptions{PersonRef: "acc-5"})
	if err != nil {
		t.Fatal(err)
	}
	if local.Router != "base" || len(local.Candidates) != 1 || !local.Candidates[0].Qualified {
		t.Fatalf("the person topic routes locally: %+v", local.Candidates)
	}
	if local.Candidates[0].Score != 20 {
		t.Fatalf("a person topic scores 20: %d", local.Candidates[0].Score)
	}
	if len(local.Unqualified) != 0 {
		t.Fatalf("nothing unqualified: %+v", local.Unqualified)
	}
	text := "orphan-topic"
	orphan, err := db.Route(ctx, RouteOptions{Text: &text})
	if err != nil {
		t.Fatal(err)
	}
	if len(orphan.Candidates) != 0 || len(orphan.Unqualified) != 1 ||
		orphan.Unqualified[0].Type != "aucun_candidat" { //nolint:misspell // stored unqualified type, shared with Python
		t.Fatalf("no candidate is said plainly: %+v", orphan)
	}
	if _, err := db.Route(ctx, RouteOptions{}); err == nil {
		t.Fatal("route needs an input")
	}
	externalPath := "/srv/fixture-one"
	external := fakeExternalRouter{outcome: core.ExternalOutcome{
		RouterName: "outer-tool", Queries: []string{"orphan-topic"},
		Candidates: []core.RoutingCandidate{{
			Repo: "repo-fixture-one", Score: 6, Path: &externalPath, Qualified: false,
			Reason: "outer-tool: handles", Reasons: []string{"outer-tool: handles"},
		}},
	}}
	routed, err := db.Route(ctx, RouteOptions{Text: &text, Router: external, RouterName: "outer-tool"})
	if err != nil {
		t.Fatal(err)
	}
	if routed.Router != "outer-tool" || !routed.Candidates[0].Qualified || routed.Candidates[0].BaseRepo == nil {
		t.Fatalf("the local agent completes the external candidate: %+v", routed.Candidates)
	}
	failing := fakeExternalRouter{err: errors.New("outer tool down")}
	fellBack, err := db.Route(ctx, RouteOptions{PersonRef: "acc-5", Router: failing, RouterName: "outer-tool"})
	if err != nil {
		t.Fatal(err)
	}
	if fellBack.Router != "base" || fellBack.FallbackFrom == nil || *fellBack.FallbackFrom != "outer-tool" {
		t.Fatalf("the base takes over, named: %+v", fellBack)
	}
	if _, err := db.Route(ctx, RouteOptions{PersonRef: "acc-5", Router: failing, RouterName: "outer-tool", NoFallback: true}); err == nil {
		t.Fatal("with no fallback the failure surfaces")
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("route writes nothing")
	}
}
