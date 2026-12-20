// Pure duplicate-pair rules of the moved-mail dedupe (ported from `assistant/services_mail.py`,
// issue #457): grouping the stored mail rows that share an internet_message_id into keep/duplicate
// pairs, the movable-pair prudence rule of the collection ingest, and the display truncation of
// long remote mail ids. No database, no clock, no I/O: inputs are values handed in by the caller.

package core

import "sort"

// DuplicateLine is one stored `message` row as the dedupe of moved mails reads it.
type DuplicateLine struct {
	ID                int64
	ReceivedAt        string // recu_le, as stored (UTC ISO 8601)
	Status            string // statut, never "ignore" once grouped
	InternetMessageID string
	MessageRef        string // ref_message, the remote id
	ChannelID         int64
	ConversationRef   string // ref_conversation
}

// DuplicatePair is one keep/duplicates decision over the rows sharing an internet_message_id.
type DuplicatePair struct {
	InternetMessageID string
	KeepID            int64   // the OLDEST row, which stays
	DuplicateIDs      []int64 // the others, oldest to newest
	NewRef            string  // the remote id of the newest row, for the kept one
	Movable           bool
}

// ShortGraphID is a remote mail id truncated for display: mail ids are long, base64
// (`services_mail._id_court`). Cut at 18 characters, an ellipsis only when it ran longer.
func ShortGraphID(id string) string {
	if id == "" {
		return ""
	}
	if len([]rune(id)) <= 18 {
		return id
	}
	return string([]rune(id)[:18]) + "…"
}

// DuplicatePairs groups the stored mail rows that share an internet_message_id into keep/duplicate
// pairs (`services_mail.paires_doublons`): rows with no internet_message_id, an ignore status or no
// remote id are never grouped; groups of one are skipped. The pairs answer oldest group first; in a
// group the oldest row is kept, the others are the duplicates, and the newest remote id is the kept
// row's new id. Movable follows the prudence of `collecte.decider_mail_deplace`: every duplicate in
// the same channel or the same conversation (a non-empty ref), with the same ReceivedAt — an
// unmovable pair (a mail sent to itself: one copy in Sent, one in the Inbox) is listed but never
// handled by --apply.
func DuplicatePairs(lines []DuplicateLine) []DuplicatePair {
	groups := map[string][]DuplicateLine{}
	order := []string{}
	for _, line := range lines {
		if line.InternetMessageID == "" || line.Status == "ignore" || line.MessageRef == "" {
			continue
		}
		if _, seen := groups[line.InternetMessageID]; !seen {
			order = append(order, line.InternetMessageID)
		}
		groups[line.InternetMessageID] = append(groups[line.InternetMessageID], line)
	}
	sort.SliceStable(order, func(i, j int) bool {
		return oldestReceivedAt(groups[order[i]]) < oldestReceivedAt(groups[order[j]])
	})
	pairs := []DuplicatePair{}
	for _, iid := range order {
		rows := groups[iid]
		if len(rows) < 2 {
			continue
		}
		rows = sortDuplicateRows(rows)
		keep := rows[0]
		duplicates := rows[1:]
		pairs = append(pairs, DuplicatePair{
			InternetMessageID: iid,
			KeepID:            keep.ID,
			DuplicateIDs:      duplicateIDs(duplicates),
			NewRef:            rows[len(rows)-1].MessageRef,
			Movable:           duplicatesMovable(keep, duplicates),
		})
	}
	return pairs
}

// oldestReceivedAt is the earliest reception instant of a group (the sort key of the groups).
func oldestReceivedAt(rows []DuplicateLine) string {
	oldest := rows[0].ReceivedAt
	for _, row := range rows[1:] {
		if row.ReceivedAt < oldest {
			oldest = row.ReceivedAt
		}
	}
	return oldest
}

// sortDuplicateRows orders the rows of one group oldest first (received instant, then id).
func sortDuplicateRows(rows []DuplicateLine) []DuplicateLine {
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].ReceivedAt != rows[j].ReceivedAt {
			return rows[i].ReceivedAt < rows[j].ReceivedAt
		}
		return rows[i].ID < rows[j].ID
	})
	return rows
}

// duplicateIDs is the ids of the duplicate rows, in their group order.
func duplicateIDs(rows []DuplicateLine) []int64 {
	ids := make([]int64, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	return ids
}

// duplicatesMovable reports whether every duplicate sits in the same discussion as the kept row,
// received at the same instant: same channel, or same non-empty conversation ref.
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
