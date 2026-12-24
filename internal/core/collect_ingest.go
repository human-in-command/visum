package core

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

const (
	MovedMailNew     = "nouveau"  //nolint:misspell // decision shared with Python
	MovedMailMoved   = "deplace"  //nolint:misspell // decision shared with Python
	MovedMailHomonym = "homonyme" //nolint:misspell // decision shared with Python

	AttachmentKindFile  = "fichier" //nolint:misspell // stored attachment kind shared with Python
	AttachmentKindImage = "image"

	// +/- minutes to pair a meeting mail with an agenda event.
	DefaultEventDedupWindowMinutes = 120
)

// Owner messages on these channels can wake an exchange; never notes or agenda (visum#416).
var OwnerExchangeChannelTypes = []string{"chat_1a1", "chat_groupe", "canal_equipe", "conversation_mail"} //nolint:misspell // stored channel types shared with Python

var SilentFollowLevels = []string{"mute", "watch"}

// "" when value is not a recognized source classification.
func StoredSourceClass(value string) string {
	if value == SourceClassPrimary || value == SourceClassOther {
		return value
	}
	return ""
}

// "" when value is not a recognized meeting response.
func StoredMeetingResponse(value string) string {
	if containsString(meetingResponseValues, value) {
		return value
	}
	return ""
}

func SectionForChannelType(channelType string) string {
	switch channelType {
	case ChannelNotes:
		return "notes"
	case ChannelTypeTeam:
		return "canaux_equipe" //nolint:misspell // section name shared with Python
	case ChannelMail:
		return "mails"
	default:
		return "chats"
	}
}

func IsTopicToScope(urgency, nature string, personCreated, channelUnattached bool) bool {
	return urgency != "aucune" && nature == NatureHuman && (personCreated || channelUnattached) //nolint:misspell // stored urgency value shared with Python
}

// A mandate never raises canal_auto when the follow level does not wake
// (mute, watch, or an unmentioned checkpoint) (visum#432).
func WakeupMandateCoverage(covered bool, topicsToQualify []int64, wakes bool) (bool, []int64) {
	if !wakes {
		return false, nil
	}
	return covered, topicsToQualify
}

type IncomingFollowInput struct {
	AuthorPersonID     *int64
	AuthorName         string
	AuthorMail         string
	AuthorNature       string
	Known              bool
	ChannelID          *int64
	ChannelType        string
	ChannelExternalRef string
	TopicID            *int64
	AccountID          *int64
	SourceClass        string
	SocialNetwork      bool
	Recipients         []MessageRecipient
	OwnerAddresses     []string
	LastOwnerWriteISO  string
	ReceivedAt         string
	GroupActiveDays    int
	Stored             FollowStoredFacts
	MeetingAnswer      bool
}

func ResolveIncomingFollow(rules []FollowRule, in IncomingFollowInput) FollowResolution {
	participates := false
	if containsString(GroupChannelTypes, in.ChannelType) {
		days := in.GroupActiveDays
		if days <= 0 {
			days = DefaultFollowParticipationDays
		}
		participates = FollowOwnerParticipates(in.LastOwnerWriteISO, in.ReceivedAt, days)
	}
	ownerRole := ""
	if in.ChannelType == ChannelMail {
		ownerRole = RecipientRole(in.Recipients, in.OwnerAddresses)
	}
	class := StoredSourceClass(in.SourceClass)
	defaultLevel := DefaultFollowLevel(FollowFeatures{
		Known:             in.Known,
		Automated:         containsString(AutomatedPersonNatures, in.AuthorNature), // visum#687: declared nature only
		AuthorNature:      in.AuthorNature,
		SourceClass:       class,
		OwnerRole:         ownerRole,
		ChannelType:       in.ChannelType,
		OwnerParticipates: participates,
		SocialNetwork:     in.SocialNetwork,
		MeetingAnswer:     in.MeetingAnswer,
	})
	features := FollowMessageFeatures{
		AuthorPersonID: in.AuthorPersonID,
		AuthorMail:     in.AuthorMail,
		ChannelID:      in.ChannelID,
		ChannelType:    in.ChannelType,
		ExternalRef:    in.ChannelExternalRef,
		TopicID:        in.TopicID,
		AccountID:      in.AccountID,
		SourceClass:    class,
		SocialNetwork:  in.SocialNetwork,
	}
	if in.MeetingAnswer {
		return ResolveFollowRule(rules, features.WithStoredFacts(in.Stored), defaultLevel)
	}
	return ResolveReceivedFollow(rules, features.WithStoredFacts(in.Stored), defaultLevel)
}

func ConversationCanWakeExchange(rules []FollowRule, channel FollowMessageFeatures) bool {
	res := ResolveFollowRule(rules, channel, "follow")
	return !containsString(SilentFollowLevels, res.Level)
}

// nil (an unknown interlocutor) wakes; a sender rule at mute or watch silences the exchange both ways.
func InterlocutorCanWakeExchange(rules []FollowRule, interlocutorID *int64, channel FollowMessageFeatures) bool {
	if interlocutorID == nil {
		return true
	}
	features := channel
	features.AuthorPersonID = interlocutorID
	res := ResolveFollowRule(rules, features, "")
	return !containsString(SilentFollowLevels, res.Level)
}

type MovedMailCandidate struct {
	ID              int64
	ChannelID       int64
	ConversationRef string
	MessageRef      string
	ReceivedAt      string
	Status          string
}

// Collapsed only when its old id is not also in passRefs: a self-sent mail with Sent and Inbox copies stays two,
// and a legitimate copy is kept as a distinct message ("homonyme").
func DecideMovedMail(existing []MovedMailCandidate, messageRef string, channelID int64,
	conversationRef, receivedAt string, passRefs map[string]bool) (string, int64) {
	candidates := make([]MovedMailCandidate, 0, len(existing))
	for _, row := range existing {
		if row.Status != "ignore" {
			candidates = append(candidates, row)
		}
	}
	if len(candidates) == 0 {
		return MovedMailNew, 0
	}
	if len(candidates) > 1 {
		return MovedMailHomonym, 0
	}
	c := candidates[0]
	if c.MessageRef == messageRef {
		return MovedMailNew, 0
	}
	sameThread := c.ChannelID == channelID || (conversationRef != "" && c.ConversationRef == conversationRef)
	if !sameThread || c.ReceivedAt != receivedAt || passRefs[c.MessageRef] {
		return MovedMailHomonym, 0
	}
	return MovedMailMoved, c.ID
}

type StoredAttachment struct {
	ID   int64
	Ref  string
	Name string
}

type IngestFile struct {
	SourceFile
	Kind string
}

// nil to insert a new row.
type AttachmentPair struct {
	File       IngestFile
	ExistingID *int64
}

// Never removes a row absent from a partial listing; replaying the same listing duplicates nothing.
func PairAttachments(existing []StoredAttachment, fresh []IngestFile) []AttachmentPair {
	byRef := map[string]int64{}
	for _, row := range existing {
		if row.Ref != "" {
			byRef[row.Ref] = row.ID
		}
	}
	claimed := map[int64]bool{}
	for _, f := range fresh {
		if id, ok := byRef[f.ID]; ok && f.ID != "" {
			claimed[id] = true
		}
	}
	out := make([]AttachmentPair, 0, len(fresh))
	for _, f := range fresh {
		matched := pairOneAttachment(existing, byRef, claimed, f)
		out = append(out, AttachmentPair{File: f, ExistingID: matched})
	}
	return out
}

func pairOneAttachment(existing []StoredAttachment, byRef map[string]int64,
	claimed map[int64]bool, f IngestFile) *int64 {
	if id, ok := byRef[f.ID]; ok && f.ID != "" {
		return &id
	}
	for _, row := range existing {
		if !claimed[row.ID] && row.Name == f.Name {
			claimed[row.ID] = true
			id := row.ID
			return &id
		}
	}
	return nil
}

type EventIdentifier struct {
	Type  string
	Value string
}

func EventIdentifiers(icalUID, eventRef string) []EventIdentifier {
	out := []EventIdentifier{}
	if v := strings.TrimSpace(eventRef); v != "" {
		out = append(out, EventIdentifier{Type: "event_id", Value: v})
	}
	if v := strings.TrimSpace(icalUID); v != "" {
		out = append(out, EventIdentifier{Type: "ical_uid", Value: v})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Type != out[j].Type {
			return out[i].Type < out[j].Type
		}
		return out[i].Value < out[j].Value
	})
	return out
}

type EventDedupCandidate struct {
	MessageID   int64
	Identifiers []EventIdentifier
	ReceivedAt  string
	Paired      bool
}

// (0, false) when none matches.
func MatchEventDedup(candidateIDs []EventIdentifier, candidateAt string,
	existing []EventDedupCandidate, windowMinutes int) (int64, bool) {
	if len(candidateIDs) == 0 || candidateAt == "" {
		return 0, false
	}
	if windowMinutes <= 0 {
		windowMinutes = DefaultEventDedupWindowMinutes
	}
	targetAt, err := ParseUTC(candidateAt)
	if err != nil {
		return 0, false
	}
	want := map[EventIdentifier]bool{}
	for _, id := range candidateIDs {
		want[id] = true
	}
	found := false
	var bestID int64
	bestGap := math.Inf(1)
	for _, cand := range existing {
		if cand.Paired || !sharesEventID(cand.Identifiers, want) {
			continue
		}
		at, err := ParseUTC(cand.ReceivedAt)
		if err != nil {
			continue
		}
		gap := math.Abs(targetAt.Sub(at).Minutes())
		if gap > float64(windowMinutes) {
			continue
		}
		if !found || gap < bestGap || (gap == bestGap && cand.MessageID < bestID) {
			found, bestGap, bestID = true, gap, cand.MessageID
		}
	}
	return bestID, found
}

func sharesEventID(ids []EventIdentifier, want map[EventIdentifier]bool) bool {
	for _, id := range ids {
		if want[id] {
			return true
		}
	}
	return false
}

func CalendarDuplicateReason(messageID int64) string {
	return fmt.Sprintf("covered_by_calendar_event #%d", messageID)
}

// A safe phrase, never holding untrusted text; "" when valid.
func ValidateIngestChannel(c SourceChannel) string {
	if strings.TrimSpace(c.Ref) == "" {
		return "missing channel reference"
	}
	if c.Type != "" && !containsString(StyleChannelTypes, c.Type) {
		return "unknown channel type"
	}
	return ""
}

// A safe phrase, never holding body, subject or author text; "" when valid.
func ValidateIngestMessage(m SourceMessage) string {
	if strings.TrimSpace(m.Ref) == "" {
		return "missing message reference"
	}
	if strings.TrimSpace(m.ChannelRef) == "" {
		return "missing channel reference"
	}
	if strings.TrimSpace(m.ReceivedAt) == "" {
		return "missing reception timestamp"
	}
	if _, err := ParseUTC(m.ReceivedAt); err != nil {
		return "unreadable reception timestamp"
	}
	return ""
}
