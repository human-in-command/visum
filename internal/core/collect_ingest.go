// Pure collection-ingest rules (ported from `assistant/collecte.py`, `assistant/noyau/suivi.py`,
// `assistant/noyau/regles.py` and `assistant/noyau/agenda.py`): incoming follow-level resolution,
// mandate wake coverage (visum#432), owner-exchange wake gating (visum#416), moved-mail detection,
// attachment pairing, meeting-invite deduplication (visum#320) and untrusted-item validation.
// No database, no clock, no I/O: inputs are values handed in by the caller.

package core

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// Moved-mail decisions (`collecte.decider_mail_deplace`) and attachment kinds shared with Python.
const (
	MovedMailNew     = "nouveau"  //nolint:misspell // decision shared with Python
	MovedMailMoved   = "deplace"  //nolint:misspell // decision shared with Python
	MovedMailHomonym = "homonyme" //nolint:misspell // decision shared with Python

	AttachmentKindFile  = "fichier" //nolint:misspell // stored attachment kind shared with Python
	AttachmentKindImage = "image"

	// DefaultEventDedupWindowMinutes is the +/- window for pairing a meeting mail and an agenda event (visum#320).
	DefaultEventDedupWindowMinutes = 120
)

// OwnerExchangeChannelTypes are the channel types whose owner messages can trigger an exchange wake-up
// (visum#416): chats and mails, never notes or agenda.
var OwnerExchangeChannelTypes = []string{"chat_1a1", "chat_groupe", "canal_equipe", "conversation_mail"} //nolint:misspell // stored channel types shared with Python

// SilentFollowLevels are the follow levels that stay silent on owner exchanges (`suivi.NIVEAUX_MUETS`).
var SilentFollowLevels = []string{"mute", "watch"}

// StoredSourceClass returns value when it is a recognized source classification ("primary" or
// "other"), else "" (`collecte.classe_source_stockee`). Written once at collection.
func StoredSourceClass(value string) string {
	if value == SourceClassPrimary || value == SourceClassOther {
		return value
	}
	return ""
}

// StoredMeetingResponse returns value when it is a recognized meeting response ("accepted",
// "declined", "tentative", "unknown"), else "" (`regles.REPONSES_REUNION`).
func StoredMeetingResponse(value string) string {
	if containsString(meetingResponseValues, value) {
		return value
	}
	return ""
}

// SectionForChannelType maps a stored channel type to its collection section.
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

// IsTopicToScope reports whether an incoming message needs topic scoping (`collecte.est_sujet_a_cadrer`):
// non-zero urgency, human author, and either a newly created person or a conversation with no topic/case yet.
func IsTopicToScope(urgency, nature string, personCreated, channelUnattached bool) bool {
	return urgency != "aucune" && nature == NatureHuman && (personCreated || channelUnattached) //nolint:misspell // stored urgency value shared with Python
}

// WakeupMandateCoverage gates automatic-mandate wake coverage by whether the follow level wakes
// (`regles.couverture_reveil`, visum#432): a mandate never raises `canal_auto` when the message's
// follow level does not wake (mute, watch, or unmentioned checkpoint).
func WakeupMandateCoverage(covered bool, topicsToQualify []int64, wakes bool) (bool, []int64) {
	if !wakes {
		return false, nil
	}
	return covered, topicsToQualify
}

// IncomingFollowInput is everything the incoming follow-level rule reads.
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
	Stored             FollowStoredFacts // the stored values of the follow facts
	MeetingAnswer      bool
}

// ResolveIncomingFollow resolves the follow level of an incoming message of someone else
// (visum#26): computes the code default from known status, automation,
// source class, mail role and group participation, then resolves active follow rules over it.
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

// ConversationCanWakeExchange reports whether a conversation may wake the agent on the owner's own
// exchange (`suivi.conversation_peut_reveiller`, visum#416): silent when a conversation-level follow
// rule settles at mute or watch, otherwise wakes.
func ConversationCanWakeExchange(rules []FollowRule, channel FollowMessageFeatures) bool {
	res := ResolveFollowRule(rules, channel, "follow")
	return !containsString(SilentFollowLevels, res.Level)
}

// InterlocutorCanWakeExchange reports whether a 1-to-1 chat exchange wakes given its interlocutor
// (`suivi.interlocuteur_peut_reveiller`, visum#416): a sender rule holding the interlocutor at mute
// or watch silences the exchange in both directions; an unknown interlocutor (nil) wakes.
func InterlocutorCanWakeExchange(rules []FollowRule, interlocutorID *int64, channel FollowMessageFeatures) bool {
	if interlocutorID == nil {
		return true
	}
	features := channel
	features.AuthorPersonID = interlocutorID
	res := ResolveFollowRule(rules, features, "")
	return !containsString(SilentFollowLevels, res.Level)
}

// MovedMailCandidate is one stored message sharing the same internet_message_id.
type MovedMailCandidate struct {
	ID              int64
	ChannelID       int64
	ConversationRef string
	MessageRef      string
	ReceivedAt      string
	Status          string
}

// DecideMovedMail decides whether a mail with a known internet_message_id under a new remote id is
// the same mail moved to another folder (`collecte.decider_mail_deplace`):
//   - ("deplace", id) when exactly one non-ignored stored mail matches the same channel or
//     conversation, exact ReceivedAt, and its old id is not also present in passRefs (which rules
//     out self-sent mail having both Sent and Inbox copies);
//   - ("nouveau", 0) when nothing matches (or the same ref is already known);
//   - ("homonyme", 0) otherwise, so a legitimate copy is kept as a distinct message.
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

// StoredAttachment is one stored row of `piece` as attachment pairing reads it.
type StoredAttachment struct {
	ID   int64
	Ref  string
	Name string
}

// IngestFile is a collected file or pasted image tagged with its stored kind ("fichier" or "image").
type IngestFile struct {
	SourceFile
	Kind string
}

// AttachmentPair maps a fresh attachment to the stored row id it updates (nil to insert a new row).
type AttachmentPair struct {
	File       IngestFile
	ExistingID *int64
}

// PairAttachments pairs fresh attachments against stored ones (`collecte.apparier_pieces`): by
// remote ref first, then by name among unclaimed rows. Replaying the same listing pairs everything
// without duplicates and never removes rows absent from a partial listing.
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

// EventIdentifier is one deterministic calendar identifier (`("ical_uid", ...)` or `("event_id", ...)`).
type EventIdentifier struct {
	Type  string
	Value string
}

// EventIdentifiers builds the sorted, deduplicated deterministic identifiers of an event
// (`agenda.identifiants_evenement`, visum#320).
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

// EventDedupCandidate is one stored meeting or agenda message considered for calendar deduplication.
type EventDedupCandidate struct {
	MessageID   int64
	Identifiers []EventIdentifier
	ReceivedAt  string
	Paired      bool
}

// MatchEventDedup returns the message id of the closest unpaired candidate sharing at least one
// identifier within windowMinutes (`agenda.correspond_evenement`, visum#320), or (0, false).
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

// CalendarDuplicateReason returns the stable English closure reason code naming the calendar
// message that covers a duplicate meeting-invite mail (`agenda.raison_doublon_agenda`, visum#320).
func CalendarDuplicateReason(messageID int64) string {
	return fmt.Sprintf("covered_by_calendar_event #%d", messageID)
}

// ValidateIngestChannel checks that a collected channel has the required structural fields.
// Returns a safe diagnostic phrase (never containing untrusted text) or "" when valid.
func ValidateIngestChannel(c SourceChannel) string {
	if strings.TrimSpace(c.Ref) == "" {
		return "missing channel reference"
	}
	if c.Type != "" && !containsString(StyleChannelTypes, c.Type) {
		return "unknown channel type"
	}
	return ""
}

// ValidateIngestMessage checks that a collected message has the required structural fields.
// Returns a safe diagnostic phrase (never containing body, subject or author text) or "" when valid.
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
