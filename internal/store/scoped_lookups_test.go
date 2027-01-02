package store

import (
	"slices"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestDistinctRowIntIDsAndUniqueInt64s(t *testing.T) {
	if got := distinctRowIntIDs(nil, "canal_id"); len(got) != 0 {
		t.Fatalf("empty rows: got %v", got)
	}
	rows := []map[string]any{
		{"canal_id": int64(7)},
		{"canal_id": nil},
		{"canal_id": int64(3)},
		{"canal_id": int64(7)},
		{"other": int64(9)},
		{"canal_id": int64(5)},
	}
	if got := distinctRowIntIDs(rows, "canal_id"); !slices.Equal(got, []int64{7, 3, 5}) {
		t.Fatalf("distinctRowIntIDs: got %v, want [7 3 5]", got)
	}
	if got := uniqueInt64s(nil); len(got) != 0 {
		t.Fatalf("uniqueInt64s(nil): got %v", got)
	}
	if got := uniqueInt64s([]int64{9, 4, 9, 2, 4}); !slices.Equal(got, []int64{9, 4, 2}) {
		t.Fatalf("uniqueInt64s: got %v, want [9 4 2]", got)
	}
}

func TestWakeupRuleContext(t *testing.T) {
	accID := int64(11)
	spaceID := int64(22)
	channels := map[int64]wakeupChannelInfo{
		5: {channelType: "chat_1a1", accountID: &accID, spaceID: &spaceID},
	}
	groups := map[int64][]int64{
		3: {101, 102},
	}
	row := map[string]any{
		"id":                 int64(99),
		"auteur_personne_id": int64(3),
		"sujet_id":           int64(4),
		"dossier_id":         int64(6),
		"canal_id":           int64(5),
	}
	got := wakeupRuleContext(row, channels, groups)
	if !slices.Equal(got.Person, []int64{3}) || !slices.Equal(got.Group, []int64{101, 102}) ||
		!slices.Equal(got.Topic, []int64{4}) || !slices.Equal(got.Case, []int64{6}) ||
		!slices.Equal(got.Message, []int64{99}) || !slices.Equal(got.Discussion, []int64{5}) ||
		!slices.Equal(got.ConversationType, []string{"chat_1a1"}) ||
		!slices.Equal(got.Account, []int64{11}) || !slices.Equal(got.Space, []int64{22}) {
		t.Fatalf("unexpected context: %+v", got)
	}

	hiddenChannelRow := map[string]any{
		"id":       int64(100),
		"canal_id": int64(999),
	}
	hidden := wakeupRuleContext(hiddenChannelRow, channels, groups)
	if len(hidden.Discussion) != 0 || len(hidden.ConversationType) != 0 || len(hidden.Account) != 0 || len(hidden.Space) != 0 {
		t.Fatalf("missing channel should leave channel targets empty: %+v", hidden)
	}
}

func TestBriefOpenEligiblePairs(t *testing.T) {
	p1, p2 := int64(1), int64(2)
	c10, c20 := int64(10), int64(20)
	pairs := []TriagePair{
		{Message: TriageRow{ID: 1, AuthorPersonID: &p1, ChannelID: &c10}, State: core.ProcessingState{State: core.StateToHandle}},
		{Message: TriageRow{ID: 2, AuthorPersonID: &p1, ChannelID: &c10}, State: core.ProcessingState{State: core.StateToRead}},
		{Message: TriageRow{ID: 3, AuthorPersonID: &p2, ChannelID: &c20}, State: core.ProcessingState{State: core.StateToConfirm}},
		{Message: TriageRow{ID: 4, AuthorPersonID: &p1, ChannelID: &c10}, State: core.ProcessingState{State: core.StateToValidate}},
		{Message: TriageRow{ID: 5, AuthorPersonID: &p1, ChannelID: nil}, State: core.ProcessingState{State: core.StateToHandle}},
	}
	if elig, cids := briefOpenEligiblePairs(map[int64]bool{}, pairs); len(elig) != 0 || len(cids) != 0 {
		t.Fatalf("empty present should return nothing: %v %v", elig, cids)
	}
	elig, cids := briefOpenEligiblePairs(map[int64]bool{p1: true}, pairs)
	if len(elig) != 2 || elig[0].Message.ID != 1 || elig[1].Message.ID != 4 {
		t.Fatalf("unexpected eligible pairs: %+v", elig)
	}
	if !slices.Equal(cids, []int64{10}) {
		t.Fatalf("unexpected channel IDs: %v", cids)
	}
}

func TestBriefSelectPointToDo(t *testing.T) {
	first, second := "Follow first", "Follow second"
	latest := map[int64]string{
		1: "10",
		2: "",
		3: "20",
		4: "30",
	}
	titles := map[int64]*string{
		10: &first,
		20: &second,
	}
	got := briefSelectPointToDo([]int64{1, 2, 3, 4}, latest, titles)
	if got == nil || *got != "Follow second" {
		t.Fatalf("want Follow second (sealed 30 skipped), got %v", got)
	}
	titlesWithNil := map[int64]*string{
		10: &first,
		30: nil,
	}
	if gotNil := briefSelectPointToDo([]int64{1, 4}, latest, titlesWithNil); gotNil != nil {
		t.Fatalf("existing journal with nil title should clear previous title, got %q", *gotNil)
	}
}
