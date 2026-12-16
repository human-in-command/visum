// The reactions of a chat (ported from `assistant/noyau/reactions.py`): which chats are read again, what changed since,
// who reacted, and which messages a reaction of the owner settles. A reaction of the application never counts as the
// word of the owner. Pure: stored and read rows in, the decisions out. What a reaction is sent under is decided by
// EvaluateReaction, and sealed by SealedReactionText.

package core

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// ReactionCandidate is a chat with a message of somebody else still to handle, and when the last one came.
type ReactionCandidate struct {
	Ref  string
	Last string // UTC ISO, "" when unknown
}

// ChatsToReread is the chats whose reactions are read again at this pass (`chats_a_relire`), at most limit: the ones
// never read first, then the ones read the longest ago, then the most recently active. One read less than interval
// minutes ago waits. Reread gives the last reading of each chat.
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

// MessageReaction is one reaction on a message. ID is the stored one, zero for a reaction just read.
type MessageReaction struct {
	ID        int64
	AccountID string
	Reaction  string
	FromOwner bool
}

// same reports whether two reactions are the same one: the same account, the same sign.
func (r MessageReaction) same(other MessageReaction) bool {
	return r.AccountID == other.AccountID && r.Reaction == other.Reaction
}

// ReactionChanges is what changed between the stored reactions and the ones read (`differences`): the new ones, each
// once, and the ids of the ones that are gone. When nothing was read nothing changed: unknown is not empty.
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

// ReactionSender is who reacted (`emetteur`): the owner by hand, the agent on the account of the owner when the
// application set a reaction on that message, or somebody else.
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

// SettledMessageIDs is the messages a reaction of the owner settles (`messages_pris_en_compte`): the one they reacted
// to when somebody else wrote it and it is still active, and the active ones of the same author before it in the same
// burst. What came after, what another person wrote and what is already proposed, closed or sent does not move. Of an
// author nobody knows, only the message itself.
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
