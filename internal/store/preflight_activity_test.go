//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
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

func TestActivityQuerySQLBindsEveryPlaceholderAndPreservesGuards(t *testing.T) {
	maxID := int64(40)
	unsealed := unsealedMessageCondition("m")
	for _, query := range []ActivityQuery{
		{PersonIDs: []int64{3, 7}, TopicIDs: []int64{5}, ChannelID: 2, Since: "2026-10-20T10:00:00Z"},
		{PersonIDs: []int64{3}, ChannelID: 2, Since: "2026-10-20T10:00:00Z", MaxOpenID: &maxID},
		{TopicIDs: []int64{5, 6}, ChannelID: 2, Since: "2026-10-20T10:00:00Z"},
		{PersonIDs: []int64{3, 7}, TopicIDs: []int64{5, 6}, ChannelID: 2, Since: "2026-10-20T10:00:00Z", MaxOpenID: &maxID},
	} {
		sql, params, err := activityQuerySQL(query)
		if err != nil {
			t.Fatal(err)
		}
		if marks := strings.Count(sql, "?"); marks != len(params) {
			t.Fatalf("%d placeholders for %d values in %q", marks, len(params), sql)
		}
		if !strings.Contains(sql, unsealed) {
			t.Fatalf("missing unsealedMessageCondition in %q", sql)
		}
		withoutUnsealed := strings.ReplaceAll(sql, unsealed, "")
		if strings.Contains(withoutUnsealed, "main.") {
			t.Fatalf("limited-key reach view bypassed by main. prefix in %q", withoutUnsealed)
		}
		if !strings.Contains(sql, "c.type NOT IN ('notes','agenda')") || !strings.Contains(sql, "ORDER BY m.recu_le DESC, m.id DESC LIMIT ?") {
			t.Fatalf("missing outer filter or ordering in %q", sql)
		}
		if len(query.TopicIDs) > 0 && !strings.Contains(sql, "m.sujet_id IS NOT NULL AND m.sujet_id IN (") {
			t.Fatalf("topic branch must match partial index message_sujet in %q", sql)
		}
	}
}

func TestOpenActivityQuerySQLBindsEveryPlaceholderAndPreservesGuards(t *testing.T) {
	unsealed := unsealedMessageCondition("m")
	for _, tc := range []struct {
		pids, topics []int64
		since        string
	}{
		{[]int64{3, 7}, []int64{5}, "2026-10-20T10:00:00Z"},
		{[]int64{3}, nil, ""},
		{nil, []int64{5, 6}, "2026-10-20T10:00:00Z"},
		{[]int64{3}, []int64{5}, ""},
	} {
		sql, params, err := openActivityQuerySQL(tc.pids, tc.topics, 2, tc.since)
		if err != nil {
			t.Fatal(err)
		}
		if marks := strings.Count(sql, "?"); marks != len(params) {
			t.Fatalf("%d placeholders for %d values in %q", marks, len(params), sql)
		}
		if !strings.Contains(sql, unsealed) {
			t.Fatalf("missing unsealedMessageCondition in %q", sql)
		}
		withoutUnsealed := strings.ReplaceAll(sql, unsealed, "")
		if strings.Contains(withoutUnsealed, "main.") {
			t.Fatalf("limited-key reach view bypassed by main. prefix in %q", withoutUnsealed)
		}
		hasBound := strings.Contains(sql, "m.recu_le>=?")
		if hasBound != (tc.since != "") {
			t.Fatalf("since=%q: hasBound=%v in %q", tc.since, hasBound, sql)
		}
	}
	if _, _, err := openActivityQuerySQL([]int64{3}, nil, 2, "not a date"); err == nil {
		t.Fatal("an unreadable since date must be an error")
	}
}

func TestActivityQuerySQLBoundIsADayBeforeTheOpening(t *testing.T) {
	_, params, err := activityQuerySQL(ActivityQuery{TopicIDs: []int64{5}, ChannelID: 2, Since: "2026-10-20T10:00:00Z"})
	if err != nil {
		t.Fatal(err)
	}
	if got := params[len(params)-2]; got != "2026-10-19T10:00:00" {
		t.Fatalf("bound = %v, want 2026-10-19T10:00:00", got)
	}
	if got := params[len(params)-1]; got != activityCandidateLimit {
		t.Fatalf("limit = %v, want %d", got, activityCandidateLimit)
	}
	if _, _, err := activityQuerySQL(ActivityQuery{TopicIDs: []int64{5}, Since: "not a date"}); err == nil {
		t.Fatal("an opening that does not read must be an error")
	}
}
