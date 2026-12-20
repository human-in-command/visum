// The native `reading` group (issue #453): `reading seen` closes the old unread messages (all, or
// those of `--conversation`) on the owner's approval, reason `seen_per_owner`. `--dry-run` answers
// the same plan without writing anything, and a missing approval is refused before any write.
package main

import (
	"context"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// runReading answers the `reading` group.
func runReading(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	return runGroup(argv, req, prog0, stdout, stderr, readingGroupDecl())
}

func readingGroupDecl() groupDecl {
	verbs := map[string]verbDecl{
		"seen": {
			internal: "lecture vus", //nolint:misspell // internal command name, translated at the boundary
			decl: commandDecl{
				options: []optDecl{
					{flag: "--conversation", dest: "discussion", kind: optAppendInt}, //nolint:misspell // internal dest name
					{flag: "--dry-run", dest: "a_sec", kind: optFlag},                //nolint:misspell // internal dest name
					{flag: "--approval", dest: "parole", kind: optText},              //nolint:misspell // internal dest name
				},
			},
			native: readingSeenVerb,
		},
	}
	return groupDecl{object: "reading", verbs: verbs, order: sortedVerbs(verbs)}
}

// readingSeenVerb answers `reading seen` natively (`cmd_lecture_vus`): the plan of the old unread
// groups, then — unless `--dry-run` — the approval gate and one closure transaction.
func readingSeenVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ctx := context.Background()
	groups, err := native.db.ReadingOldGroups(ctx)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	chosen := map[int64]bool{}
	for _, raw := range v.all("discussion") { //nolint:misspell // internal dest name
		if id, perr := strconv.ParseInt(raw, 10, 64); perr == nil {
			chosen[id] = true
		}
	}
	selected := readingGroupsChosen(groups, chosen)
	if len(chosen) > 0 && len(selected) == 0 {
		reason := native.rt.tr.T("msg.services_lecture.nothing_old",
			core.StringParam("conversations", readingConversationsText(chosen)))
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	ids := readingChosenIDs(selected)
	obj := core.NewOrderedObject(
		fld("groupes", core.IntValue(int64(len(selected)))), //nolint:misspell // internal key, translated at the boundary
		fld("messages", int64ListValue(ids)),
		fld("raison", core.StringValue(core.ReadingSeenReason)),
	)
	if v.flag("a_sec") { //nolint:misspell // internal dest name
		obj.Set("a_sec", core.BoolValue(true)) //nolint:misspell // internal key, translated at the boundary
		return succeed(native, internal, core.ObjectValue(obj), nil, wantJSON, stdout, stderr)
	}
	approval, outcome := requireApproval(native, v, internal, textOptPtr(v, "parole"), //nolint:misspell // internal dest name
		wantJSON, stdout, stderr)
	if outcome != nil {
		return outcome.code
	}
	if err := native.db.ReadingSeenClose(ctx, ids, v.globals.actor, approval.ID, nowISO(native)); err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	return succeed(native, internal, core.ObjectValue(obj), nil, wantJSON, stdout, stderr)
}

// readingGroupsChosen keeps the old groups of the chosen conversations, every one when none is named.
func readingGroupsChosen(groups []store.ReadingOldGroup, chosen map[int64]bool) []store.ReadingOldGroup {
	if len(chosen) == 0 {
		return groups
	}
	out := []store.ReadingOldGroup{}
	for _, group := range groups {
		if group.Conversation != nil && chosen[*group.Conversation] {
			out = append(out, group)
		}
	}
	return out
}

// readingChosenIDs is the sorted union of the ids of the kept groups.
func readingChosenIDs(groups []store.ReadingOldGroup) []int64 {
	ids := []int64{}
	for _, group := range groups {
		ids = append(ids, group.IDs...)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// readingConversationsText cites the chosen conversations, sorted as numbers (7 before 10), as the
// refusal does.
func readingConversationsText(chosen map[int64]bool) string {
	ids := make([]int64, 0, len(chosen))
	for id := range chosen {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(parts, ", ")
}
