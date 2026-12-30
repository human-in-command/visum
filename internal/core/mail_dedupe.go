// Pure duplicate-pair rules of the moved-mail dedupe (#457): no database, clock or I/O; the caller hands the values in.

package core

import "sort"

type DuplicateLine struct {
	ID                int64
	ReceivedAt        string
	Status            string // statut, never "ignore" once grouped
	InternetMessageID string
	MessageRef        string
	ChannelID         int64
	ConversationRef   string
	System            string
	AccountID         string
}

type DuplicatePair struct {
	InternetMessageID string
	KeepID            int64
	DuplicateIDs      []int64
	NewRef            string
	Movable           bool
}

type duplicateGroup struct {
	system, accountID, internetMessageID string
}

// Cut at 18 characters, with an ellipsis only when it ran longer.
func ShortGraphID(id string) string {
	if id == "" {
		return ""
	}
	if len([]rune(id)) <= 18 {
		return id
	}
	return string([]rune(id)[:18]) + "…"
}

// Rows with no internet_message_id, an ignore status or no remote id are never grouped. An unmovable pair
// (a mail sent to itself: one copy in Sent, one in the Inbox) is listed but never handled by --apply.
func DuplicatePairs(lines []DuplicateLine) []DuplicatePair {
	groups := map[duplicateGroup][]DuplicateLine{}
	order := []duplicateGroup{}
	for _, line := range lines {
		if line.InternetMessageID == "" || line.Status == "ignore" || line.MessageRef == "" {
			continue
		}
		key := duplicateGroup{line.System, line.AccountID, line.InternetMessageID}
		if _, seen := groups[key]; !seen {
			order = append(order, key)
		}
		groups[key] = append(groups[key], line)
	}
	sort.SliceStable(order, func(i, j int) bool {
		return oldestReceivedAt(groups[order[i]]) < oldestReceivedAt(groups[order[j]])
	})
	pairs := []DuplicatePair{}
	for _, key := range order {
		rows := groups[key]
		if len(rows) < 2 {
			continue
		}
		rows = sortDuplicateRows(rows)
		keep := rows[0]
		duplicates := rows[1:]
		pairs = append(pairs, DuplicatePair{
			InternetMessageID: key.internetMessageID,
			KeepID:            keep.ID,
			DuplicateIDs:      duplicateIDs(duplicates),
			NewRef:            rows[len(rows)-1].MessageRef,
			Movable:           duplicatesMovable(keep, duplicates),
		})
	}
	return pairs
}

func oldestReceivedAt(rows []DuplicateLine) string {
	oldest := rows[0].ReceivedAt
	for _, row := range rows[1:] {
		if row.ReceivedAt < oldest {
			oldest = row.ReceivedAt
		}
	}
	return oldest
}

func sortDuplicateRows(rows []DuplicateLine) []DuplicateLine {
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].ReceivedAt != rows[j].ReceivedAt {
			return rows[i].ReceivedAt < rows[j].ReceivedAt
		}
		return rows[i].ID < rows[j].ID
	})
	return rows
}

func duplicateIDs(rows []DuplicateLine) []int64 {
	ids := make([]int64, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	return ids
}

func duplicatesMovable(keep DuplicateLine, duplicates []DuplicateLine) bool {
	for _, row := range duplicates {
		sameDiscussion := row.ChannelID == keep.ChannelID ||
			(keep.ConversationRef != "" && row.ConversationRef == keep.ConversationRef)
		if !sameDiscussion || row.ReceivedAt != keep.ReceivedAt {
			return false
		}
	}
	return true
}
