// What a checkpoint wake-up says it counts, and which showings of a to-read group age it (visum#926).
package core

import (
	"fmt"
	"strings"
)

// counts are the numbers of a backlog, under the names of the JSON answers.
func (b CheckpointBacklog) counts() []struct {
	name  string
	count int64
} {
	return []struct {
		name  string
		count int64
	}{
		{"non_urgents", b.NotUrgent}, {"relances_dues", b.FollowUpsDue}, {"suites", b.NextSteps}, //nolint:misspell // names shared with Python
		{"dossiers_dus", b.CasesDue}, {"mandats_proposes", b.ProposedMandates}, {"comptes_rendus_envois_auto", b.Reports}, //nolint:misspell // names shared with Python
	}
}

func (b CheckpointBacklog) sum() (total int64) {
	for _, part := range b.counts() {
		total += part.count
	}
	return total
}

func (b CheckpointBacklog) parts(tr *Translator) string {
	parts := []string{}
	for _, part := range b.counts() {
		if part.count == 0 {
			continue
		}
		name := part.name // the key the agent reads in the JSON answers (visum#924)
		if public, ok := tr.nameValue(CategoryKeys, name); ok {
			name = public
		}
		parts = append(parts, fmt.Sprintf("%s=%d", name, part.count))
	}
	return strings.Join(parts, ", ")
}

// ReadingSeen says whether the agent saw the checkpoint that showed a group at shownAt: its wake-up was read since
// (acknowledgedAt) or closed, or a checkpoint was closed since (cursor). One that passed unseen ages nothing. The
// times are UTC, in the one form the database writes; "" is none.
func ReadingSeen(shownAt, acknowledgedAt, followUp, cursor string) bool {
	return followUp != "" || acknowledgedAt >= shownAt && acknowledgedAt != "" || cursor >= shownAt && cursor != ""
}
