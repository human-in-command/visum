// A message put to the owner again after a send, or still waiting under another proposal, is not closed by that send.
// Without the instant of the send nothing tells what came after: a message under one of its proposals closes, as in Python.
// An unreadable instant is an error, never an order guessed.

package core

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

const messageStatusProposed = "propose"

var ActiveMessageStatuses = []string{"nouveau", "a_lire", "a_repondre"} //nolint:misspell // stored statuses shared with Python

func BurstSendReason(sendID int64) string { return fmt.Sprintf("burst_of_send #%d", sendID) }

var proposalReasonPattern = ignoreCase(`^(?:proposal|proposition)[` + guardSpaceSet + `]+#(\p{Nd}+)`)

func ProposalIDFromReason(reason string) (int64, bool) {
	id, _ := proposalInReason(reason)
	return id, id != 0
}

// A number Go cannot hold still names a proposal, as in Python: it comes back as 0, a proposal nobody knows.
// So the message does not pass for one under no proposal.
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

func samePerson(a, b *int64) bool { return a != nil && b != nil && *a == *b }

// nil statuses or a nil author keeps them all.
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

type ProposedStatus struct {
	ID        int64
	MessageID int64
	Reason    string
	At        string // UTC ISO; "" when unknown
}

// The last proposal a message was put under; 0 when its number cannot be read.
type latestProposal struct {
	proposalID int64
	at         string
}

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

// 0 is no message or no channel.
type ProposalRecord struct {
	ID        int64
	MessageID int64
	ChannelID int64
	State     string
	CreatedAt string
}

// An absent ("") instant is never after, nor before, another.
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

func ProposalCreatedAfter(proposal ProposalRecord, sentAt string) (bool, error) {
	return instantAfter(proposal.CreatedAt, sentAt)
}

// A send without an instant shields nothing: the message waiting under a newer proposal is not closed by that send.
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

type SentBurst struct {
	TargetID      int64
	Messages      []TriageMessage
	ProposalIDs   []int64
	ProposedRows  []ProposedStatus
	Proposals     []ProposalRecord
	SentAt        string // UTC ISO; "" protects no message put to the owner again
	IncludeTarget bool
}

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

// Closes only proposed messages of the send's proposal, or of the same author's burst before the target.
// Never a message of another status, nor one put to the owner again after SentAt.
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

func proposalsByID(proposals []ProposalRecord) map[int64]ProposalRecord {
	byID := map[int64]ProposalRecord{}
	for _, p := range proposals {
		byID[p.ID] = p
	}
	return byID
}

// 0 is no proposal, no message or no channel.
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

// Counts only a real send (not simulated, a message or a mail) accepted by the provider.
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

type BurstClosure struct {
	MessageID  int64
	ChannelID  int64
	SendID     int64
	ProposalID int64 // 0 when none is known
	Reason     string
}

func firstID(ids ...int64) int64 {
	for _, id := range ids {
		if id != 0 {
			return id
		}
	}
	return 0
}

type burstPlan struct {
	byID              map[int64]ProposalRecord
	latest            map[int64]latestProposal
	proposals         []ProposalRecord
	messagesByChannel map[int64][]TriageMessage
	rows              []ProposedStatus
	planned           map[int64]bool
	closures          []BurstClosure
}

// Plans at most one closing per message, the latest send first.
func PlanBurstClosures(sends []SendRecord, proposals []ProposalRecord, messagesByChannel map[int64][]TriageMessage, rows []ProposedStatus) ([]BurstClosure, error) {
	plan := burstPlan{byID: proposalsByID(proposals), latest: latestProposals(rows), proposals: proposals,
		messagesByChannel: messagesByChannel, rows: rows, planned: map[int64]bool{}, closures: []BurstClosure{}}
	for _, send := range completedLatestFirst(sends) {
		if err := plan.add(send); err != nil {
			return nil, err
		}
	}
	closures := plan.closures
	sort.SliceStable(closures, func(i, j int) bool {
		if closures[i].SendID != closures[j].SendID {
			return closures[i].SendID < closures[j].SendID
		}
		return closures[i].MessageID < closures[j].MessageID
	})
	return closures, nil
}

func completedLatestFirst(sends []SendRecord) []SendRecord {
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
	return completed
}

func (p *burstPlan) add(send SendRecord) error {
	proposal := p.byID[send.ProposalID]
	targetID := firstID(send.MessageID, proposal.MessageID)
	channelID := firstID(send.ChannelID, proposal.ChannelID)
	if targetID == 0 || channelID == 0 {
		return nil
	}
	proposalIDs, err := p.proposalsBehind(send, targetID)
	if err != nil {
		return err
	}
	ids, err := MessagesClosedBySend(SentBurst{TargetID: targetID, Messages: p.messagesByChannel[channelID],
		ProposalIDs: proposalIDs, ProposedRows: p.rows, Proposals: p.proposals, SentAt: send.SentAt, IncludeTarget: true})
	if err != nil {
		return err
	}
	for _, id := range ids {
		if p.planned[id] {
			continue
		}
		p.planned[id] = true
		p.closures = append(p.closures, BurstClosure{MessageID: id, ChannelID: channelID, SendID: send.ID,
			ProposalID: firstID(p.latest[id].proposalID, send.ProposalID), Reason: BurstSendReason(send.ID)})
	}
	return nil
}

func (p *burstPlan) proposalsBehind(send SendRecord, targetID int64) ([]int64, error) {
	proposalIDs := []int64{}
	if send.ProposalID != 0 {
		proposalIDs = append(proposalIDs, send.ProposalID)
	}
	for _, other := range p.byID {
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
	return proposalIDs, nil
}
