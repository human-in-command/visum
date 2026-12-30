package core

import (
	"testing"
)

func routingPath(s string) *string { return &s }

func TestRepoNames(t *testing.T) {
	if RepoKey("Project_Sample") != RepoKey("project-sample") {
		t.Fatal("separators and case fold away")
	}
	if RepoShortName("team/project-sample/") != "project-sample" {
		t.Fatal("short name is the last segment")
	}
	if !SameRepo("team/project-sample", "Project Sample") {
		t.Fatal("full name or last segment may match")
	}
	if SameRepo("", "x") || SameRepo("x", "") {
		t.Fatal("an empty name matches nothing")
	}
	noRepo := "sans repo (X)"
	if !IsPseudoRepo(noRepo) {
		t.Fatal("the no-repo grouping is a pseudo repository")
	}
}

func TestRoutingStatusAndGaps(t *testing.T) {
	path := routingPath("/srv/r")
	machine := RoutingMachine{Machine: "box", Path: path, Source: RoutingSourceObserved}
	agent := RoutingAgent{Address: routingPath("a@box"), Source: RoutingSourceReference}
	if RoutingStatusOf([]RoutingMachine{machine}, []RoutingAgent{agent}) != RoutingStatusQualified {
		t.Fatal("a reliable machine path and agent qualify")
	}
	assumedMachine := machine
	assumedMachine.Source = RoutingSourceAssumed
	if RoutingStatusOf([]RoutingMachine{assumedMachine}, []RoutingAgent{agent}) == RoutingStatusQualified {
		t.Fatal("an assumed machine never qualifies")
	}
	if RoutingStatusOf(nil, nil) != RoutingStatusToQualify {
		t.Fatal("nothing stands: to qualify")
	}
	gaps := RoutingGaps("repo-a", nil, nil)
	if len(gaps) != 2 {
		t.Fatalf("gaps: %v", gaps)
	}
	if got := RoutingGaps("sans repo (X)", nil, nil); len(got) != 0 {
		t.Fatalf("a pseudo repository has no gaps: %v", got)
	}
	if note := RoutingQualifyNote(gaps); note != "to qualify (no machine, no agent)" {
		t.Fatalf("note: %q", note)
	}
	if note := RoutingQualifyNote(nil); note != "to qualify (repository not validated)" {
		t.Fatalf("empty note: %q", note)
	}
}

func TestCrossCandidates(t *testing.T) {
	path := routingPath("/srv/r")
	agentAddress := routingPath("agent@box")
	links := []TopicRepoLink{
		{TopicID: 1, Slug: "river", RepoID: 10, Repo: "repo-a", Path: path, RoutingStatus: RoutingStatusQualified, Rank: 1},
		{TopicID: 1, Slug: "river", RepoID: 11, Repo: "repo-b", RoutingStatus: RoutingStatusToQualify, Rank: 2},
		{TopicID: 2, Slug: "beta", RepoID: 10, Repo: "repo-a", Path: path, RoutingStatus: RoutingStatusQualified, Rank: 1},
	}
	machines := []RoutingMachine{
		{RepoID: 10, Machine: "box", Order: routingOrderPtr(1), Path: path, Source: RoutingSourceObserved},
	}
	agents := []RoutingAgent{
		{RepoID: 10, Address: agentAddress, Source: RoutingSourceReference},
		{RepoID: 10, Address: routingPath("second@box"), Source: RoutingSourceObserved},
	}
	exact := int64(1)
	candidates := CrossCandidates([]PersonTopic{{TopicID: 2, Slug: "beta", Label: "Beta"}},
		links, machines, agents, &exact)
	if len(candidates) != 2 {
		t.Fatalf("candidates: %+v", candidates)
	}
	if candidates[0].Repo != "repo-a" || candidates[0].Score != 101 || !candidates[0].Qualified {
		t.Fatalf("exact topic plus person topic, qualified: %+v", candidates[0])
	}
	if candidates[0].Agent == nil || candidates[0].Agent.Address == nil || *candidates[0].Agent.Address != "agent@box" {
		t.Fatalf("principal agent: %+v", candidates[0].Agent)
	}
	if len(candidates[0].OtherAgents) != 1 {
		t.Fatalf("the second agent stands beside: %+v", candidates[0].OtherAgents)
	}
	if candidates[1].Repo != "repo-b" || candidates[1].Score != 90 || candidates[1].Qualified || candidates[1].Note == nil {
		t.Fatalf("rank two, unqualified, noted: %+v", candidates[1])
	}
	none := CrossCandidates(nil, links, machines, agents, nil)
	if len(none) != 0 {
		t.Fatalf("no exact topic and no person topic: %+v", none)
	}
}

func routingOrderPtr(n int64) *int64 { return &n }

func TestMayOverwriteProtectsOwnerStated(t *testing.T) {
	if MayOverwrite(RoutingSourceOwnerStated, RoutingSourceReference) {
		t.Fatal("a reference must not overwrite an owner-stated line")
	}
	if MayOverwrite(RoutingSourceOwnerStated, RoutingSourceAssumed) {
		t.Fatal("an assumed source must not overwrite an owner-stated line")
	}
	if MayOverwrite(RoutingSourceOwnerStated, "") {
		t.Fatal("an empty source must not overwrite an owner-stated line")
	}
	if !MayOverwrite(RoutingSourceOwnerStated, RoutingSourceOwnerStated) {
		t.Fatal("another owner statement may replace an owner-stated line")
	}
	if !MayOverwrite(RoutingSourceReference, RoutingSourceOwnerStated) {
		t.Fatal("an owner statement may replace a reference line")
	}
	if !MayOverwrite(RoutingSourceAssumed, RoutingSourceReference) {
		t.Fatal("a reference may replace an assumed line")
	}
}

func TestCrossCandidatesEdgeCases(t *testing.T) {
	empty := ""
	fallback := "/srv/fallback"
	links := []TopicRepoLink{
		{TopicID: 1, Slug: "alpha", RepoID: 2, Repo: "repo-z", RoutingStatus: RoutingStatusToQualify, Rank: 0},
		{TopicID: 1, Slug: "alpha", RepoID: 1, Repo: "repo-a", RoutingStatus: RoutingStatusToQualify, Rank: -3},
	}
	machines := []RoutingMachine{
		{RepoID: 1, Machine: "zeta", Order: nil, Path: &empty, Source: RoutingSourceObserved},
		{RepoID: 1, Machine: "beta", Order: routingOrderPtr(2), Path: &fallback, Source: RoutingSourceObserved},
		{RepoID: 1, Machine: "alpha", Order: routingOrderPtr(2), Path: nil, Source: RoutingSourceObserved},
	}
	exact := int64(1)
	got := CrossCandidates(nil, links, machines, nil, &exact)
	if len(got) != 2 {
		t.Fatalf("got %d candidates, want 2: %+v", len(got), got)
	}
	if got[0].Repo != "repo-a" || got[1].Repo != "repo-z" {
		t.Fatalf("expected repo tie-break repo-a before repo-z, got %s, %s", got[0].Repo, got[1].Repo)
	}
	if got[0].Score != RoutingExactTopicScore || got[0].Reason != `exact topic "alpha" (rank 1)` {
		t.Fatalf("expected rank < 1 clamped to 1, got score=%d reason=%q", got[0].Score, got[0].Reason)
	}
	if got[0].Path == nil || *got[0].Path != fallback {
		t.Fatalf("expected fallback path %q, got %+v", fallback, got[0].Path)
	}
	if len(got[0].Machines) != 3 || got[0].Machines[0].Machine != "alpha" || got[0].Machines[1].Machine != "beta" || got[0].Machines[2].Machine != "zeta" {
		t.Fatalf("unexpected machine ordering: %+v", got[0].Machines)
	}
	if got[0].Qualified || got[0].Note == nil || *got[0].Note != "to qualify (no agent)" {
		t.Fatalf("unexpected qualification note: qualified=%v note=%v", got[0].Qualified, got[0].Note)
	}
}
