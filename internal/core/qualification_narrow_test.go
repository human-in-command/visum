package core

import (
	"slices"
	"testing"
)

func TestNarrowQualification(t *testing.T) {
	if NarrowQualification(nil, &QualificationRequest{People: []PersonToQualify{{Slug: "ada"}}}) != nil {
		t.Error("the whole cards decide: nothing to qualify stays nothing")
	}
	whole := &QualificationRequest{Topic: &TopicToFrame{}, NextCommands: []string{"whole ada", "topic"}, People: []PersonToQualify{
		{Slug: "ada", NextCommands: []string{"whole ada"}, Questions: []string{"elsewhere?"}}}}
	shown := &QualificationRequest{People: []PersonToQualify{
		{Slug: "ada", NextCommands: []string{"shown ada"}}, {Slug: "bob"}}}
	got := NarrowQualification(whole, shown)
	if len(got.People) != 1 || got.People[0].Questions != nil ||
		!slices.Equal(got.NextCommands, []string{"shown ada", "topic"}) {
		t.Errorf("got %+v", got)
	}
}
