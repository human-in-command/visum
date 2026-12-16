// Tests of the duplicate-person candidates (ported from the read-only half of
// `assistant/noyau/fusion.py`): shared names, aliases and identities suggest a pair; a
// dismissed pair stays out; two different natures never suggest a merge.
//
//nolint:misspell // the stored vocabulary shared with Python is French, byte for byte
package core

import "testing"

func TestFusionCandidatesNameAliasIdentity(t *testing.T) {
	people := []FusionPerson{
		{ID: 1, Slug: "casey-rivers", Name: "Casey Rivers", Nature: "humain"},
		{ID: 2, Slug: "casey-r", Name: "casey rivers", Nature: "humain"},
		{ID: 3, Slug: "dan-okafor", Name: "Daniel Okafor", Nature: "humain"},
		{ID: 4, Slug: "relay-bot", Name: "Relay Bot", Nature: "machine"},
		{ID: 5, Slug: "owner", Name: "Fixture Owner", Nature: "humain", IsOwner: true},
	}
	aliases := []FusionAlias{{PersonID: 3, Normalized: "casey rivers"}}
	identities := []FusionIdentity{
		{PersonID: 1, Type: "mail", Value: "casey@fixture.example"},
		{PersonID: 2, Type: "mail", Value: "Casey@fixture.example"},
	}
	candidates := FusionCandidates(people, aliases, identities, nil, nil)
	if len(candidates) != 3 {
		t.Fatalf("candidates: %+v", candidates)
	}
	got := candidates[0]
	if got.A.ID != 1 || got.B.ID != 2 {
		t.Fatalf("pair: %+v", got)
	}
	reasons := FusionSuggestionReasons(got)
	if len(reasons) != 2 || reasons[0] != "nom_identique" || reasons[1] != "identite_partagee" {
		t.Fatalf("reasons: %+v", got.Reasons)
	}
}

func TestFusionCandidatesDismissedAndNature(t *testing.T) {
	people := []FusionPerson{
		{ID: 1, Slug: "casey-rivers", Name: "Casey Rivers", Nature: "humain"},
		{ID: 2, Slug: "casey-rivers-bis", Name: "Casey Rivers", Nature: "machine"},
	}
	dismissed := FusionFinalPairs([][2]int64{{1, 2}}, nil)
	candidates := FusionCandidates(people, nil, nil, dismissed, nil)
	if len(candidates) != 0 {
		t.Fatalf("dismissed pair must stay out: %+v", candidates)
	}
	candidates = FusionCandidates(people, nil, nil, nil, nil)
	if len(candidates) != 1 {
		t.Fatalf("candidates: %+v", candidates)
	}
	if len(FusionSuggestionReasons(candidates[0])) != 0 {
		t.Fatalf("different natures never suggest: %+v", candidates[0])
	}
}

func TestFusionCommonMembersAndFinals(t *testing.T) {
	identities := []FusionIdentity{
		{PersonID: 7, Type: "mail", Value: "casey@fixture.example"},
		{PersonID: 8, Type: "compte_id", Value: "fx-account-7"},
	}
	members := []FusionMember{{Mail: "Casey@fixture.example", Ref: "fx-account-7"}}
	commons := FusionCommonMembers(members, identities)
	if len(commons) != 1 || commons[0] != [2]int64{7, 8} {
		t.Fatalf("commons: %+v", commons)
	}
	finals := FusionFinalPairs([][2]int64{{1, 2}}, map[int64]int64{2: 9})
	if len(finals) != 1 || finals[0] != [2]int64{1, 9} {
		t.Fatalf("finals: %+v", finals)
	}
}
