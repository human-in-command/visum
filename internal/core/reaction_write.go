// A reaction of the application never counts as the owner's word. Pure: stored and read rows in, decisions out.

package core

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

type ReactionCandidate struct {
	Ref  string
	Last string // UTC ISO, "" when unknown
}

// A chat read less than interval minutes ago waits.
func ChatsToReread(candidates []ReactionCandidate, reread map[string]string, nowISO string, limit, intervalMinutes int) ([]string, error) {
	refs := []string{}
	if limit <= 0 {
		return refs, nil
	}
	now, err := ParseUTC(nowISO)
	if err != nil {
		return nil, fmt.Errorf("choose the chats to read again: %w", err)
	}
	due := []ReactionCandidate{}
	for _, candidate := range candidates {
		if last, known := reread[candidate.Ref]; known {
			at, err := ParseUTC(last)
			if err != nil {
				return nil, fmt.Errorf("choose the chats to read again: %w", err)
			}
			if now.Sub(at) < time.Duration(intervalMinutes)*time.Minute {
				continue
			}
		}
		due = append(due, candidate)
	}
	slices.SortStableFunc(due, func(a, b ReactionCandidate) int {
		lastA, knownA := reread[a.Ref]
		lastB, knownB := reread[b.Ref]
		if knownA != knownB {
			if knownB {
				return -1
			}
			return 1
		}
		if order := strings.Compare(lastA, lastB); order != 0 {
			return order
		}
		return strings.Compare(b.Last, a.Last)
	})
	for _, candidate := range due[:min(limit, len(due))] {
		refs = append(refs, candidate.Ref)
	}
	return refs, nil
}

// ID is zero for a reaction just read.
type MessageReaction struct {
	ID        int64
	AccountID string
	Reaction  string
	FromOwner bool
}

func (r MessageReaction) same(other MessageReaction) bool {
	return r.AccountID == other.AccountID && r.Reaction == other.Reaction
}

// When nothing was read nothing changed: unknown is not empty.
func ReactionChanges(stored, seen []MessageReaction, read bool) (added []MessageReaction, removed []int64) {
	added, removed = []MessageReaction{}, []int64{}
	if !read {
		return added, removed
	}
	for _, reaction := range seen {
		if !slices.ContainsFunc(stored, reaction.same) && !slices.ContainsFunc(added, reaction.same) {
			added = append(added, reaction)
		}
	}
	for _, reaction := range stored {
		if !slices.ContainsFunc(seen, reaction.same) {
			removed = append(removed, reaction.ID)
		}
	}
	return added, removed
}

func ReactionSender(reaction MessageReaction, setByApplication bool) string {
	switch {
	case !reaction.FromOwner:
		return SenderOther
	case setByApplication:
		return SenderAgent
	default:
		return SenderOwner
	}
}

// Of an author nobody knows, only the message itself.
func SettledMessageIDs(messages []TriageMessage, messageID int64) ([]int64, error) {
	at := slices.IndexFunc(messages, func(m TriageMessage) bool { return m.ID == messageID })
	if at < 0 || IsTriageReplyMessage(messages[at]) || !slices.Contains(ActiveMessageStatuses, messages[at].Status) {
		return []int64{}, nil
	}
	if messages[at].AuthorPersonID == nil {
		return []int64{messageID}, nil
	}
	burst, err := BurstMessageIDs(messages, nil, messages[at].AuthorPersonID)
	if err != nil {
		return nil, err
	}
	last := slices.Index(burst, messageID)
	if last < 0 {
		return []int64{messageID}, nil
	}
	settled := []int64{}
	for _, id := range burst[:last+1] {
		if slices.ContainsFunc(messages, func(m TriageMessage) bool {
			return m.ID == id && slices.Contains(ActiveMessageStatuses, m.Status)
		}) {
			settled = append(settled, id)
		}
	}
	return settled, nil
}
