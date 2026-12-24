// Recent exchanges with a person across channels (ported from `assistant/noyau/echanges.py`), pure: the
// selection rules, the reply window, the since bound and the bounded full text. The code returns the texts
// and never qualifies a tone. A candidate is metadata only; the body is read after the selection, at the
// source, so a preview never stands in for the message itself.

package core

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// The exchange sizes of the reference: a retained text is cut at 6,000 characters after masking, a group
// reply counts inside the 24 hours that follow a message of the person, and the defaults are 10 exchanges,
// 50 with a since bound.
const (
	ExchangeTextBound        = 6000
	ExchangeReplyWindowHours = 24
	ExchangeDefaultCount     = 10
	ExchangeSinceCount       = 50
)

// ExchangeTruncationNote is appended to a retained text cut at the bound.
const ExchangeTruncationNote = "[truncated]" //nolint:misspell // wording of the note, kept short on purpose

// The exchange directions, in the English keys of the public surface.
const (
	ExchangeFromAgent  = "from_agent"
	ExchangeFromOwner  = "from_owner"
	ExchangeFromPerson = "from_contact"
)

// ExchangeChannelTypes are the channel types an exchange filter names.
var ExchangeChannelTypes = []string{
	"conversation_mail", "chat_1a1", "chat_groupe", "canal_equipe", "notes", //nolint:misspell // stored channel types, shared with Python
}

// ExchangeDirectTypes are the types that never need the group reply rule.
var ExchangeDirectTypes = []string{"chat_1a1", "conversation_mail", "notes", "agenda"} //nolint:misspell // stored channel types, shared with Python

// AutomatedPersonNatures are the person natures whose own messages are set aside.
var AutomatedPersonNatures = []string{"machine", "liste"} //nolint:misspell // stored natures, shared with Python

// ExchangeCandidate is one message as the exchange selection reads it: metadata only, no body yet.
type ExchangeCandidate struct {
	ID              int64
	ChannelID       int64
	ChannelType     string
	ReceivedAt      string
	Sender          *string
	FromOwner       bool
	AuthorPersonID  *int64
	HasAuthorPerson bool
}

// ExchangeChannelTitle answers the title a channel is shown under: its title, else its reference.
func ExchangeChannelTitle(title, ref *string, channelID int64) string {
	if title != nil && *title != "" {
		return *title
	}
	if ref != nil && *ref != "" {
		return *ref
	}
	return fmt.Sprintf("#%d", channelID)
}

// ExchangeDirection is who wrote a candidate: the agent (never the owner), the owner, or the person.
func ExchangeDirection(m ExchangeCandidate) string {
	if m.Sender != nil {
		if containsString(AgentSenders, *m.Sender) {
			return ExchangeFromAgent
		}
		if *m.Sender == "titulaire" { //nolint:misspell // stored sender value, shared with Python
			return ExchangeFromOwner
		}
		return ExchangeFromPerson
	}
	if m.FromOwner {
		return ExchangeFromOwner
	}
	return ExchangeFromPerson
}

// IsOwnerWritten reports whether the owner wrote a candidate, the sender column winning over the flag.
func IsOwnerWritten(m ExchangeCandidate) bool {
	if m.Sender != nil {
		return *m.Sender == "titulaire" //nolint:misspell // stored sender value, shared with Python
	}
	return m.FromOwner
}

// BoundExchangeText masks the secrets of a text, then cuts it at bound characters: the masking comes first,
// so a secret is never cut in two. The note names the cut in the caller's wording.
func BoundExchangeText(text string, bound int, note string) (string, bool) {
	if bound <= 0 {
		bound = ExchangeTextBound
	}
	if note == "" {
		note = ExchangeTruncationNote
	}
	masked := MaskSecrets(text)
	if utf8.RuneCountInString(masked) <= bound {
		return masked, false
	}
	cut := searchRunesPrefix(masked, bound)
	return strings.TrimRight(cut, " \t\r\n") + "\n" + note, true
}

var exchangeSincePattern = regexp.MustCompile(`^(\d{1,4})[jd]$`) //nolint:misspell // the day suffixes of the since option

var exchangeDatePattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// ExchangeSinceBound reads a since option ("7d", "30d" or a local date at midnight) to a UTC ISO bound. The
// now instant and the zone are parameters: this file reads no clock.
func ExchangeSinceBound(text, nowISO string, loc *time.Location) (string, error) {
	s := strings.ToLower(strings.TrimSpace(text))
	if m := exchangeSincePattern.FindStringSubmatch(s); m != nil {
		days := 0
		for _, r := range m[1] {
			days = days*10 + int(r-'0')
		}
		now, err := ParseUTC(nowISO)
		if err != nil {
			return "", err
		}
		return ToUTCISO(now.AddDate(0, 0, -days)), nil
	}
	if exchangeDatePattern.MatchString(s) {
		bound, err := HumanToUTCISO(s+"T00:00:00", loc)
		if err != nil {
			return "", fmt.Errorf("unreadable since %q", text)
		}
		return bound, nil
	}
	return "", fmt.Errorf("unreadable since %q: expected 7d, 30d or YYYY-MM-DD", text)
}

// GroupReplyKeep is the group rule: among the owner messages of one group channel, the ones that answer the
// person — after one of hers, and either within the reply window that follows it or before her next message.
// An owner message before any of hers, or more than the window after the last with none of hers after, is out.
func GroupReplyKeep(owner, person []ExchangeCandidate, windowHours int) []ExchangeCandidate {
	if windowHours <= 0 {
		windowHours = ExchangeReplyWindowHours
	}
	window := time.Duration(windowHours) * time.Hour
	personTimes := make([]time.Time, 0, len(person))
	for _, p := range person {
		if t, err := ParseUTC(p.ReceivedAt); err == nil {
			personTimes = append(personTimes, t)
		}
	}
	sort.Slice(personTimes, func(i, j int) bool { return personTimes[i].Before(personTimes[j]) })
	kept := []ExchangeCandidate{}
	for _, m := range owner {
		at, err := ParseUTC(m.ReceivedAt)
		if err != nil {
			continue
		}
		var lastBefore *time.Time
		hasAfter := false
		for i := range personTimes {
			if !personTimes[i].After(at) {
				t := personTimes[i]
				lastBefore = &t
			} else {
				hasAfter = true
			}
		}
		if lastBefore == nil {
			continue
		}
		if at.Sub(*lastBefore) <= window || hasAfter {
			kept = append(kept, m)
		}
	}
	return kept
}

// CombineExchanges merges the three candidate sets, deduplicated by id, oldest first (received, then id):
// what the person wrote, the direct owner messages (one-to-one chats and mails to her), and the group owner
// messages kept by the group rule. A machine or list person's own messages are set aside when asked.
func CombineExchanges(author, direct, group []ExchangeCandidate, excludeAutomated bool, windowHours int) []ExchangeCandidate {
	if excludeAutomated {
		author = nil
	}
	byChannelPerson := map[int64][]ExchangeCandidate{}
	for _, x := range author {
		byChannelPerson[x.ChannelID] = append(byChannelPerson[x.ChannelID], x)
	}
	byChannelOwner := map[int64][]ExchangeCandidate{}
	for _, x := range group {
		byChannelOwner[x.ChannelID] = append(byChannelOwner[x.ChannelID], x)
	}
	retained := []ExchangeCandidate{}
	for channelID, ownerMessages := range byChannelOwner {
		retained = append(retained, GroupReplyKeep(ownerMessages, byChannelPerson[channelID], windowHours)...)
	}
	merged := map[int64]ExchangeCandidate{}
	order := []int64{}
	add := func(list []ExchangeCandidate) {
		for _, x := range list {
			if _, seen := merged[x.ID]; !seen {
				order = append(order, x.ID)
			}
			merged[x.ID] = x
		}
	}
	add(author)
	add(direct)
	add(retained)
	out := make([]ExchangeCandidate, 0, len(order))
	for _, id := range order {
		out = append(out, merged[id])
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].ReceivedAt != out[j].ReceivedAt {
			return out[i].ReceivedAt < out[j].ReceivedAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// FilterExchanges applies, after the group rule, the since bound (received at or after) and the channel
// filter (a type or a channel id). A nil slice leaves its axis open; an empty non-nil slice matches nothing.
func FilterExchanges(messages []ExchangeCandidate, sinceISO *string, types []string, channelIDs []int64) []ExchangeCandidate {
	out := []ExchangeCandidate{}
	var bound *time.Time
	if sinceISO != nil && *sinceISO != "" {
		if t, err := ParseUTC(*sinceISO); err == nil {
			bound = &t
		} else {
			return out
		}
	}
	filtering := types != nil || channelIDs != nil
	for _, x := range messages {
		if bound != nil {
			at, err := ParseUTC(x.ReceivedAt)
			if err != nil || at.Before(*bound) {
				continue
			}
		}
		if filtering {
			byType := types != nil && containsString(types, x.ChannelType)
			byID := channelIDs != nil && containsInt64(channelIDs, x.ChannelID)
			if !byType && !byID {
				continue
			}
		}
		out = append(out, x)
	}
	return out
}

// LastExchanges is the last n of an already chronological list, order kept; nothing when n is not positive.
func LastExchanges(messages []ExchangeCandidate, n int) []ExchangeCandidate {
	if n <= 0 {
		return []ExchangeCandidate{}
	}
	if n >= len(messages) {
		return append([]ExchangeCandidate{}, messages...)
	}
	return append([]ExchangeCandidate{}, messages[len(messages)-n:]...)
}

// ExchangeCount is how many exchanges a command returns: the asked count, else 50 with a since bound, else 10.
func ExchangeCount(requested *int, hasSince bool) int {
	if requested != nil {
		return *requested
	}
	if hasSince {
		return ExchangeSinceCount
	}
	return ExchangeDefaultCount
}

// ExchangeConversationMax is how many messages a whole conversation returns when no count is asked (#911).
const ExchangeConversationMax = 200

// ConversationCount is how many messages `exchanges --conversation` returns: the asked count, else
// ExchangeConversationMax. Pure.
func ConversationCount(requested *int) int {
	if requested != nil {
		return *requested
	}
	return ExchangeConversationMax
}

// ExchangeBody is the full text of a retained message: a mail keeps its subject line, an empty body falls
// back to the subject.
func ExchangeBody(channelType, subject, body string) string {
	if channelType == "conversation_mail" && subject != "" { //nolint:misspell // stored channel type, shared with Python
		return "Subject: " + subject + "\n" + body
	}
	if body == "" {
		return subject
	}
	return body
}

// ExchangeEntry is one retained exchange, ready to render: the bounded, masked full text, its direction and
// its channel, with no qualification of tone.
type ExchangeEntry struct {
	ID          int64   `json:"id"`
	WhenLocal   string  `json:"when_local"`
	Channel     string  `json:"channel"`
	ChannelType string  `json:"channel_type"`
	Direction   string  `json:"direction"`
	Sender      *string `json:"sender,omitempty"`
	Text        string  `json:"text"`
	Truncated   bool    `json:"truncated"`
	EchoOf      *int64  `json:"echo_of,omitempty"`
}

// PresentExchange builds one entry from a full candidate: the text is masked and bounded, never summarized.
func PresentExchange(c ExchangeCandidate, channelTitle, whenLocal, subject, body, note string) ExchangeEntry {
	text, truncated := BoundExchangeText(ExchangeBody(c.ChannelType, subject, body), ExchangeTextBound, note)
	return ExchangeEntry{
		ID: c.ID, WhenLocal: whenLocal, Channel: channelTitle, ChannelType: c.ChannelType,
		Direction: ExchangeDirection(c), Sender: c.Sender, Text: text, Truncated: truncated,
	}
}

// ExtractLine is a one-line excerpt cut at a word end: spaces collapsed, the cut at a word boundary, an
// ellipsis added when cut.
func ExtractLine(text string, bound int) (string, bool) {
	flat := strings.Join(strings.Fields(text), " ")
	runes := []rune(flat)
	if bound <= 0 || len(runes) <= bound {
		return flat, false
	}
	cut := runes[:bound]
	if containsRune(cut, ' ') && runes[bound] != ' ' {
		last := len(cut) - 1
		for last >= 0 && cut[last] != ' ' {
			last--
		}
		if last >= 0 {
			cut = cut[:last]
		}
	}
	return strings.TrimRight(string(cut), " ,;:.") + "…", true //nolint:misspell // the ellipsis mark of the excerpt
}

func containsRune(runes []rune, want rune) bool {
	for _, r := range runes {
		if r == want {
			return true
		}
	}
	return false
}
