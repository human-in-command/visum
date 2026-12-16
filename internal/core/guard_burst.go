// The status changes a send brings to the messages it answers (ported from the burst part of
// `assistant/noyau/regles.py`): which messages of others form one burst, which one a proposal answers, and which
// proposed messages a completed send closes. Pure, and careful in one direction: a message put to the owner again
// after a send, or still waiting under another proposal, is not closed by that send. The first half needs the instant
// of the send: without it nothing tells what came after, and a message under one of its proposals closes, as in
// Python. An unreadable instant is an error, never an order guessed.

package core

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// messageStatusProposed is the stored status of a message whose answer waits for the owner.
const messageStatusProposed = "propose"

// ActiveMessageStatuses are the statuses of a message nobody handled yet.
var ActiveMessageStatuses = []string{"nouveau", "a_lire", "a_repondre"} //nolint:misspell // stored statuses shared with Python

// BurstSendReason is the coded reason of a message closed with a completed send.
func BurstSendReason(sendID int64) string { return fmt.Sprintf("burst_of_send #%d", sendID) }

var proposalReasonPattern = ignoreCase(`^(?:proposal|proposition)[` + guardSpaceSet + `]+#(\p{Nd}+)`)

// ProposalIDFromReason is the proposal a status reason names (`proposal #N`, with or without a suffix), or false.
func ProposalIDFromReason(reason string) (int64, bool) {
	id, _ := proposalInReason(reason)
	return id, id != 0
}

// proposalInReason reads the proposal a status reason names. A number Go cannot hold still names a proposal, as in
// Python: it comes back as 0, a proposal nobody knows, so that the message does not pass for one under no proposal.
func proposalInReason(reason string) (id int64, named bool) {
	text := strings.TrimFunc(reason, searchSpace)
	groups := proposalReasonPattern.FindStringSubmatchIndex(text)
	if groups == nil || wordRuneAfter(text, groups[1]) {
		return 0, false
	}
	number, err := strconv.ParseInt(text[groups[2]:groups[3]], 10, 64)
	if err != nil {
		return 0, true
	}
	return number, true
}

// conversationOrder orders messages from the oldest to the latest, ids breaking ties.
func conversationOrder(messages []TriageMessage) ([]TriageMessage, error) {
	for _, m := range messages {
		if _, err := ParseUTC(m.ReceivedAt); err != nil {
			return nil, fmt.Errorf("order the messages of a conversation: message %d: %w", m.ID, err)
		}
	}
	ordered := append([]TriageMessage{}, messages...)
	sortTriageMessages(ordered)
	return ordered, nil
}

// samePerson reports whether two person ids are known and equal.
func samePerson(a, b *int64) bool { return a != nil && b != nil && *a == *b }

// BurstMessageIDs lists the burst of a conversation, oldest first (`rafale`): the messages of others after the last
// reply of the owner or of the agent. Statuses keeps only those statuses (nil keeps them all), author only that
// person's messages (nil keeps everybody's).
func BurstMessageIDs(messages []TriageMessage, statuses []string, author *int64) ([]int64, error) {
	ordered, err := conversationOrder(messages)
	if err != nil {
		return nil, err
	}
	from := 0
	for i, m := range ordered {
		if IsTriageReplyMessage(m) {
			from = i + 1
		}
	}
	ids := []int64{}
	for _, m := range ordered[from:] {
		if (statuses == nil || containsString(statuses, m.Status)) && (author == nil || samePerson(m.AuthorPersonID, author)) {
			ids = append(ids, m.ID)
		}
	}
	return ids, nil
}

// ProposalTarget is the message a proposal answers (`cible_proposition`): the last one the same person wrote in the
// burst, with the earlier ones of that burst. The message itself, alone, when exact is asked, when its author is
// unknown, when it is a reply, or when a reply already came after it.
func ProposalTarget(messageID int64, messages []TriageMessage, exact bool) (int64, []int64, error) {
	var target *TriageMessage
	for i := range messages {
		if messages[i].ID == messageID {
			target = &messages[i]
			break
		}
	}
	if exact || target == nil || IsTriageReplyMessage(*target) || target.AuthorPersonID == nil {
		return messageID, []int64{}, nil
	}
	ids, err := BurstMessageIDs(messages, nil, target.AuthorPersonID)
	if err != nil {
		return 0, nil, err
	}
	for _, id := range ids {
		if id == messageID {
			return ids[len(ids)-1], ids[:len(ids)-1], nil
		}
	}
	return messageID, []int64{}, nil
}

// ProposedStatus is one row of the status journal that put a message under a proposal.
type ProposedStatus struct {
	ID        int64
	MessageID int64
	Reason    string
	At        string // UTC ISO, "" when unknown
}

// latestProposal is the last proposal a message was put under (0 when its number cannot be read), and when.
type latestProposal struct {
	proposalID int64
	at         string
}

// latestProposals reads the last proposal of each message from the status journal.
func latestProposals(rows []ProposedStatus) map[int64]latestProposal {
	ordered := append([]ProposedStatus{}, rows...)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].At != ordered[j].At {
			return ordered[i].At < ordered[j].At
		}
		return ordered[i].ID < ordered[j].ID
	})
	latest := map[int64]latestProposal{}
	for _, row := range ordered {
		if id, named := proposalInReason(row.Reason); named {
			latest[row.MessageID] = latestProposal{proposalID: id, at: row.At}
		}
	}
	return latest
}

// ProposalMessageIDs lists the proposed messages that wait on a proposal (`messages_de_proposition`): those whose
// last proposed status names it, and its own message when that status names no proposal. The rows are those of
// messages still proposed.
func ProposalMessageIDs(proposalID, targetID int64, rows []ProposedStatus) []int64 {
	latest := latestProposals(rows)
	ids := []int64{}
	for messageID, last := range latest {
		if last.proposalID == proposalID {
			ids = append(ids, messageID)
		}
	}
	if _, named := latest[targetID]; !named {
		for _, row := range rows {
			if row.MessageID == targetID {
				ids = append(ids, targetID)
				break
			}
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// ProposalRecord is a stored proposal as the closing of a burst reads it; 0 is no message or no channel.
type ProposalRecord struct {
	ID        int64
	MessageID int64
	ChannelID int64
	State     string
	CreatedAt string
}

// instantAfter reports whether a is strictly after b; an absent instant is never after, nor before, another.
func instantAfter(a, b string) (bool, error) {
	if a == "" || b == "" {
		return false, nil
	}
	first, err := ParseUTC(a)
	if err != nil {
		return false, err
	}
	second, err := ParseUTC(b)
	if err != nil {
		return false, err
	}
	return first.After(second), nil
}

// ProposalCreatedAfter reports whether a proposal was created strictly after a send.
func ProposalCreatedAfter(proposal ProposalRecord, sentAt string) (bool, error) {
	return instantAfter(proposal.CreatedAt, sentAt)
}

// shieldedByLaterProposal says whether a message waits under a live proposal newer than a send: one created after it,
// or one the message was put under again after it. That send does not close the message. A send without an instant
// shields nothing.
func shieldedByLaterProposal(last latestProposal, named bool, proposals map[int64]ProposalRecord, sentAt string) (bool, error) {
	if !named {
		return false, nil
	}
	proposal, known := proposals[last.proposalID]
	if !known || (proposal.State != ProposalStateOpen && proposal.State != ProposalStateDecided) {
		return false, nil
	}
	created, err := ProposalCreatedAfter(proposal, sentAt)
	if err != nil || created {
		return created, err
	}
	return instantAfter(last.at, sentAt)
}

// SentBurst is a completed send, seen from the conversation it went to.
type SentBurst struct {
	TargetID      int64 // the message it answers
	Messages      []TriageMessage
	ProposalIDs   []int64
	ProposedRows  []ProposedStatus
	Proposals     []ProposalRecord
	SentAt        string // UTC ISO; "" protects no message put to the owner again
	IncludeTarget bool
}

// sameAuthorBefore lists who the author of a target wrote just before it, back to the last reply.
func sameAuthorBefore(ordered []TriageMessage, targetID int64) map[int64]bool {
	burst := map[int64]bool{}
	index := -1
	for i, m := range ordered {
		if m.ID == targetID {
			index = i
			break
		}
	}
	if index < 0 || IsTriageReplyMessage(ordered[index]) || ordered[index].AuthorPersonID == nil {
		return burst
	}
	for i := index - 1; i >= 0 && !IsTriageReplyMessage(ordered[i]); i-- {
		if samePerson(ordered[i].AuthorPersonID, ordered[index].AuthorPersonID) {
			burst[ordered[i].ID] = true
		}
	}
	return burst
}

// MessagesClosedBySend lists, oldest first, the proposed messages a completed send closes
// (`messages_rafale_envoi`): those whose last proposal is one of the send's, and those of the same author's burst
// before the target that are under no other proposal. A message of any other status is never listed, nor
// one put to the owner again after the send, when SentAt says when that was.
func MessagesClosedBySend(sent SentBurst) ([]int64, error) {
	ordered, err := conversationOrder(sent.Messages)
	if err != nil {
		return nil, err
	}
	ours := map[int64]bool{}
	for _, id := range sent.ProposalIDs {
		ours[id] = true
	}
	proposals := proposalsByID(sent.Proposals)
	latest := latestProposals(sent.ProposedRows)
	burst := sameAuthorBefore(ordered, sent.TargetID)
	ids, seen := []int64{}, map[int64]bool{}
	for _, m := range ordered {
		isTarget := m.ID == sent.TargetID
		if seen[m.ID] || m.Status != messageStatusProposed || (isTarget && !sent.IncludeTarget) {
			continue
		}
		last, named := latest[m.ID]
		shielded, err := shieldedByLaterProposal(last, named, proposals, sent.SentAt)
		if err != nil {
			return nil, fmt.Errorf("close the burst of a send: message %d: %w", m.ID, err)
		}
		if shielded {
			continue
		}
		byProposal := named && ours[last.proposalID]
		byBurst := burst[m.ID] && !named
		byTarget := isTarget && (!named || len(ours) == 0)
		if byProposal || byBurst || byTarget {
			seen[m.ID] = true
			ids = append(ids, m.ID)
		}
	}
	return ids, nil
}

// proposalsByID indexes proposals by their id.
func proposalsByID(proposals []ProposalRecord) map[int64]ProposalRecord {
	byID := map[int64]ProposalRecord{}
	for _, p := range proposals {
		byID[p.ID] = p
	}
	return byID
}

// SendRecord is a stored send as the backfill of the bursts reads it; 0 is no proposal, no message or no channel.
type SendRecord struct {
	ID          int64
	ProposalID  int64
	MessageID   int64
	ChannelID   int64
	Kind        string // "" is a message
	Simulated   bool
	HTTPStatus  *int
	ExternalRef string
	SentAt      string
}

// SendCompleted says whether a send really left: not simulated, a message or a mail, and accepted by the provider.
// A send with neither a status nor an external reference proves nothing.
func SendCompleted(send SendRecord) bool {
	if send.Simulated || (send.Kind != "" && send.Kind != "message" && send.Kind != "mail") {
		return false
	}
	if send.HTTPStatus == nil {
		return send.ExternalRef != ""
	}
	return *send.HTTPStatus < 300
}

// BurstClosure is one message to close, with the send that closes it.
type BurstClosure struct {
	MessageID  int64
	ChannelID  int64
	SendID     int64
	ProposalID int64 // 0 when none is known
	Reason     string
}

// firstID is the first id that is set.
func firstID(ids ...int64) int64 {
	for _, id := range ids {
		if id != 0 {
			return id
		}
	}
	return 0
}

// PlanBurstClosures plans the closing of the burst messages completed sends left open (`plan_rattrapage_rafales`), at
// most once per message, the latest send first, ordered by send then by message.
func PlanBurstClosures(sends []SendRecord, proposals []ProposalRecord, messagesByChannel map[int64][]TriageMessage, rows []ProposedStatus) ([]BurstClosure, error) {
	completed := []SendRecord{}
	for _, send := range sends {
		if SendCompleted(send) {
			completed = append(completed, send)
		}
	}
	sort.SliceStable(completed, func(i, j int) bool {
		if completed[i].SentAt != completed[j].SentAt {
			return completed[i].SentAt > completed[j].SentAt
		}
		return completed[i].ID > completed[j].ID
	})
	byID := proposalsByID(proposals)
	latest := latestProposals(rows)
	planned := map[int64]bool{}
	closures := []BurstClosure{}
	for _, send := range completed {
		proposal := byID[send.ProposalID]
		targetID := firstID(send.MessageID, proposal.MessageID)
		channelID := firstID(send.ChannelID, proposal.ChannelID)
		if targetID == 0 || channelID == 0 {
			continue
		}
		proposalIDs := []int64{}
		if send.ProposalID != 0 {
			proposalIDs = append(proposalIDs, send.ProposalID)
		}
		for _, other := range byID {
			if other.MessageID != targetID || other.ID == send.ProposalID {
				continue
			}
			later, err := ProposalCreatedAfter(other, send.SentAt)
			if err != nil {
				return nil, fmt.Errorf("plan the closing of bursts: proposal %d: %w", other.ID, err)
			}
			if !later {
				proposalIDs = append(proposalIDs, other.ID)
			}
		}
		ids, err := MessagesClosedBySend(SentBurst{TargetID: targetID, Messages: messagesByChannel[channelID],
			ProposalIDs: proposalIDs, ProposedRows: rows, Proposals: proposals, SentAt: send.SentAt, IncludeTarget: true})
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			if planned[id] {
				continue
			}
			planned[id] = true
			closures = append(closures, BurstClosure{MessageID: id, ChannelID: channelID, SendID: send.ID,
				ProposalID: firstID(latest[id].proposalID, send.ProposalID), Reason: BurstSendReason(send.ID)})
		}
	}
	sort.SliceStable(closures, func(i, j int) bool {
		if closures[i].SendID != closures[j].SendID {
			return closures[i].SendID < closures[j].SendID
		}
		return closures[i].MessageID < closures[j].MessageID
	})
	return closures, nil
}
