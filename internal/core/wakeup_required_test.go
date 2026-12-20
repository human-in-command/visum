// Pure unit tests of the `required_actions` block of `wakeup show` (`internal/core/wakeup_required.go`).

package core

import (
	"slices"
	"strings"
	"testing"
)

func requiredTestTranslator(t *testing.T) *Translator {
	t.Helper()
	tr, err := NewTranslator(LangEnglish)
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func TestBuildRequiredActionsOmitsEmptyKeysAndKeepsOrder(t *testing.T) {
	tr := requiredTestTranslator(t)
	if _, ok := BuildRequiredActions(RequiredActionsInput{}, tr); ok {
		t.Fatal("nothing to do must leave the block out")
	}
	block, ok := BuildRequiredActions(RequiredActionsInput{
		Routing: []RequiredRouting{{TopicID: 3, Slug: "s", RepoID: 5, Repo: "repo", Gaps: []string{"no agent"}}},
		Groups:  []string{"decide group"},
		People:  []RequiredPerson{{PersonID: 9, Slug: "ada", Name: "Ada", Identifier: "ada@example.org"}},
	}, tr)
	if !ok {
		t.Fatal("expected a block")
	}
	want := []string{"to_qualify", "groups_to_decide", "routing_to_qualify"}
	if !slices.Equal(block.Keys(), want) {
		t.Fatalf("keys %v, want %v", block.Keys(), want)
	}
}

func TestRequiredPiecesReportUnreadAndUnlisted(t *testing.T) {
	tr := requiredTestTranslator(t)
	block, ok := BuildRequiredActions(RequiredActionsInput{Pieces: []RequiredPieces{
		{MessageID: 4, Unread: []int64{7, 8}, ToList: "list them"},
		{MessageID: 5, ToList: "list them too"},
	}}, tr)
	if !ok {
		t.Fatal("expected a block")
	}
	list, _ := block.Get("unread_attachments")
	if len(list.List) != 2 {
		t.Fatalf("entries: %d", len(list.List))
	}
	first := list.List[0].Object
	if keys := first.Keys(); !slices.Equal(keys, []string{"message_id", "pieces", "message", "to_list"}) {
		t.Fatalf("first entry keys %v", keys)
	}
	if msg, _ := first.Get("message"); !strings.Contains(msg.Text, "7, 8") {
		t.Fatalf("message %q", msg.Text)
	}
	if keys := list.List[1].Object.Keys(); !slices.Equal(keys, []string{"message_id", "to_list"}) {
		t.Fatalf("second entry keys %v", keys)
	}
}

func TestMessageNeedsTopicNegatives(t *testing.T) {
	id := int64(1)
	other, owner := "autrui", "titulaire"
	cases := map[string]TopicCandidate{
		"has a topic":   {TopicID: &id, Sender: &other},
		"owner wrote":   {Sender: &owner},
		"ignored":       {Sender: &other, Status: "ignore"},
		"closed":        {Sender: &other, Status: "clos"},
		"note to self":  {Sender: &other, ChannelType: "notes"},
		"agent replied": {Sender: requiredTestStr("assistant")},
	}
	for name, candidate := range cases {
		if MessageNeedsTopic(candidate) {
			t.Errorf("%s: must not need a topic", name)
		}
	}
	if !MessageNeedsTopic(TopicCandidate{Sender: &other, Status: "nouveau"}) {
		t.Error("a new message of someone else needs a topic")
	}
	if !MessageNeedsTopic(TopicCandidate{}) {
		t.Error("a message with no stored sender is treated as someone else's")
	}
}

func TestRepoGaps(t *testing.T) {
	tr := requiredTestTranslator(t)
	path := "/work/repo"
	if gaps := RepoGaps("repo", nil, nil, tr); !slices.Equal(gaps, []string{"no machine", "no agent"}) {
		t.Fatalf("gaps %v", gaps)
	}
	machines := []RoutingMachine{{Path: nil}, {Path: &path}}
	if gaps := RepoGaps("repo", machines, []RoutingAgent{{}}, tr); len(gaps) != 0 {
		t.Fatalf("a repository with a path and an agent lacks nothing: %v", gaps)
	}
	if gaps := RepoGaps("repo", []RoutingMachine{{}}, []RoutingAgent{{}}, tr); !slices.Equal(gaps, []string{"no path"}) {
		t.Fatalf("gaps %v", gaps)
	}
}

func requiredTestStr(s string) *string { return &s }
