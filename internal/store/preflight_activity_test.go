package store

import (
	"slices"
	"strings"
	"testing"
)

func TestRecipientPersonIDsLeavesTheOwnerOutAndSorts(t *testing.T) {
	stored := `[{"nom":"B","personne_id":7},{"nom":"A","personne_id":3},{"nom":"Owner","personne_id":1},` +
		`{"nom":"No id"},{"nom":"Twice","personne_id":3}]`
	if got := RecipientPersonIDs(stored, []int64{1}); !slices.Equal(got, []int64{3, 7}) {
		t.Fatalf("recipients = %v, want [3 7]", got)
	}
	if got := RecipientPersonIDs("not json", nil); got != nil {
		t.Fatalf("an unreadable list has no recipient, got %v", got)
	}
}

func TestActivityWhereBindsEveryPlaceholder(t *testing.T) {
	maxID := int64(40)
	for _, query := range []ActivityQuery{
		{PersonIDs: []int64{3, 7}, TopicIDs: []int64{5}, ChannelID: 2, Since: "2026-10-20T10:00:00Z"},
		{PersonIDs: []int64{3}, ChannelID: 2, Since: "2026-10-20T10:00:00Z", MaxOpenID: &maxID},
		{TopicIDs: []int64{5, 6}, ChannelID: 2, Since: "2026-10-20T10:00:00Z"},
	} {
		where, params, err := activityWhere(query)
		if err != nil {
			t.Fatal(err)
		}
		if marks := strings.Count(where, "?"); marks != len(params) {
			t.Fatalf("%d placeholders for %d values in %q", marks, len(params), where)
		}
	}
}

func TestActivityWhereBoundIsADayBeforeTheOpening(t *testing.T) {
	_, params, err := activityWhere(ActivityQuery{TopicIDs: []int64{5}, ChannelID: 2, Since: "2026-10-20T10:00:00Z"})
	if err != nil {
		t.Fatal(err)
	}
	if got := params[len(params)-1]; got != "2026-10-19T10:00:00" {
		t.Fatalf("bound = %v, want 2026-10-19T10:00:00", got)
	}
	if _, _, err := activityWhere(ActivityQuery{TopicIDs: []int64{5}, Since: "not a date"}); err == nil {
		t.Fatal("an opening that does not read must be an error")
	}
}
