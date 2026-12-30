package core

import (
	"testing"
)

func TestRoutingQueries(t *testing.T) {
	free := "  some   free text  "
	if got := RoutingQueries(RoutingRequest{FreeText: &free}); len(got) != 1 || got[0] != "some free text" {
		t.Fatalf("free text first, collapsed: %v", got)
	}
	got := RoutingQueries(RoutingRequest{Person: &RoutingPersonRef{Topics: []PersonTopic{
		{Slug: "a", Label: "River"}, {Slug: "b", Label: ""}, {Slug: "c", Label: "Gamma"}, {Slug: "d", Label: "Delta"},
	}}})
	if len(got) != 3 || got[1] != "b" {
		t.Fatalf("person topics, at most three: %v", got)
	}
	subject := "Asunto?"
	got = RoutingQueries(RoutingRequest{Message: &RoutingMessageRef{Subject: &subject}})
	if len(got) != 1 || got[0] != "Asunto?" {
		t.Fatalf("message subject: %v", got)
	}
	if got := RoutingQueries(RoutingRequest{}); len(got) != 0 {
		t.Fatalf("nothing to ask: %v", got)
	}
}

func TestParseWhoHandlesAndProjects(t *testing.T) {
	matches, err := ParseWhoHandles(`{"results": [
		{"display_name": "repo-a", "repository_id": 7, "title": "A", "match_kind": "handles", "score": 9,
		 "machines": [{"machine": "box", "online": true}, "laptop"]},
		{"name": "repo-b", "kind": "weird", "score": "high"},
		{"score": 1}
	]}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 2 || matches[0].Name != "repo-a" || matches[0].Score != 9 {
		t.Fatalf("matches: %+v", matches)
	}
	if len(matches[0].Machines) != 2 || matches[0].Machines[0].Online == nil || !*matches[0].Machines[0].Online {
		t.Fatalf("machines: %+v", matches[0].Machines)
	}
	if matches[1].MatchKind != RoutingMatchHandles || matches[1].Score != 0 {
		t.Fatalf("an unknown kind falls back to handles, a bad score to 0: %+v", matches[1])
	}
	if _, err := ParseWhoHandles(""); err == nil {
		t.Fatal("empty output is refused")
	}
	if _, err := ParseWhoHandles(`{"nope": []}`); err == nil {
		t.Fatal("an unexpected shape is refused")
	}
	projects, err := ParseProjects(`{"items": [{
		"display_name": "team/repo-a", "id": 7, "sheet": {"title": "A sheet", "mission": "M"},
		"presences": [{"machine": "box", "path": "/srv/r", "machine_online": true},
		              {"machine": "old", "archived_at": "2026-01-01T00:00:00Z"}],
		"active_agents": [{"handle": "agent@box", "agent_type": "builder", "machine": "box"}]
	}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(projects) != 1 || len(projects[0].Presences) != 1 || len(projects[0].Agents) != 1 {
		t.Fatalf("projects: %+v", projects)
	}
	if projects[0].Title == nil || *projects[0].Title != "A sheet" {
		t.Fatalf("sheet title fallback: %+v", projects[0])
	}
}

func TestExternalCandidates(t *testing.T) {
	agentAddress := "agent@box"
	projects := []ExternalProject{{
		Name: "repo-a", ID: float64(7),
		Presences: []ExternalPresence{{Machine: "box", Path: routingPath("/srv/r"), Online: boolPtr(true)}},
		Agents:    []ExternalProjectAgent{{Address: agentAddress, Type: routingPath("builder")}},
	}}
	responses := []RoutingQueryAnswer{
		{Query: "q1", Matches: []ExternalMatch{
			{Name: "repo-a", MatchKind: RoutingMatchHandles, Score: 5},
			{Name: "repo-z", MatchKind: RoutingMatchOutOfScope, Mission: routingPath("elsewhere")},
		}},
		{Query: "q2", Matches: []ExternalMatch{
			{Name: "repo-a", MatchKind: RoutingMatchHandles, Score: 9},
			{Name: "repo-b", MatchKind: RoutingMatchReferred, Score: 3},
		}},
	}
	outcome, outOfScope := ExternalCandidates(responses, projects, "outer-tool")
	if len(outcome.Candidates) != 2 {
		t.Fatalf("candidates: %+v", outcome.Candidates)
	}
	first := outcome.Candidates[0]
	if first.Repo != "repo-a" || first.Score != 9 || !first.Qualified {
		t.Fatalf("best answer wins, made whole by the project list: %+v", first)
	}
	if first.Path == nil || *first.Path != "/srv/r" || first.Agent == nil || *first.Agent.Address != agentAddress {
		t.Fatalf("path and agent from the directory: %+v", first)
	}
	if len(outOfScope) != 1 || outOfScope[0].Repo != "repo-z" {
		t.Fatalf("out of scope aside: %+v", outOfScope)
	}
	views := MachinesFromProjects(projects)
	if len(views) != 1 || views[0].Machine != "box" || !views[0].Live || len(views[0].Repos) != 1 || views[0].Repos[0].Repo != "repo-a" {
		t.Fatalf("inventory by machine: %+v", views)
	}
	ordered := OrderMachines([]string{"zeta", "main-box", "side-box"}, map[string]bool{"side-box": true}, "main-box")
	if len(ordered) != 3 || ordered[0].Machine != "main-box" || ordered[1].Machine != "side-box" || ordered[2].Order != 3 {
		t.Fatalf("main, then live, then rest: %+v", ordered)
	}
	if tool := MainTool([]string{"other", "claude-code"}); tool == nil || *tool != "claude-code" {
		t.Fatalf("preferred tool: %v", tool)
	}
	if tool := MainTool(nil); tool != nil {
		t.Fatalf("no tool invents nothing: %v", tool)
	}
}

func TestExternalCandidatesEdgeCases(t *testing.T) {
	emptyOutcome, emptyOut := ExternalCandidates(nil, nil, "router")
	if len(emptyOutcome.Candidates) != 0 || len(emptyOut) != 0 || emptyOutcome.RouterName != "router" {
		t.Fatalf("unexpected empty outcome: %+v %+v", emptyOutcome, emptyOut)
	}

	mission := "Out of scope mission"
	outcome, outOfScope := ExternalCandidates([]RoutingQueryAnswer{
		{
			Query: "q1",
			Matches: []ExternalMatch{
				{Name: "repo-oos", MatchKind: RoutingMatchOutOfScope, Mission: &mission},
				{Name: "repo-oos", MatchKind: RoutingMatchOutOfScope},
				{Name: "repo-rank", MatchKind: RoutingMatchReferred, Score: 99},
				{Name: "repo-rank", MatchKind: RoutingMatchHandles, Score: 10},
				{Name: "repo-score", MatchKind: RoutingMatchHandles, Score: 5},
				{Name: "repo-score", MatchKind: RoutingMatchHandles, Score: 25},
				{Name: "repo-kept", MatchKind: RoutingMatchOutOfScope},
				{Name: "repo-kept", MatchKind: RoutingMatchHandles, Score: 12},
			},
		},
	}, nil, "ext")

	if len(outOfScope) != 1 || outOfScope[0].Repo != "repo-oos" || outOfScope[0].Mission == nil || *outOfScope[0].Mission != mission {
		t.Fatalf("expected deduplicated out-of-scope entry, got %+v", outOfScope)
	}
	if len(outcome.Candidates) != 3 {
		t.Fatalf("expected 3 candidates, got %+v", outcome.Candidates)
	}
	if outcome.Candidates[0].Repo != "repo-kept" || outcome.Candidates[1].Repo != "repo-rank" || outcome.Candidates[1].Score != 10 {
		t.Fatalf("rank should beat higher score: %+v", outcome.Candidates)
	}
	if outcome.Candidates[2].Repo != "repo-score" || outcome.Candidates[2].Score != 25 {
		t.Fatalf("higher score should win within same rank: %+v", outcome.Candidates[2])
	}
	if outcome.Candidates[0].Qualified || outcome.Candidates[0].Note == nil {
		t.Fatalf("missing project metadata should leave candidate unqualified with note: %+v", outcome.Candidates[0])
	}
}

func boolPtr(b bool) *bool { return &b }
