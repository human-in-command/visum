// The body is read at the source after selection: a preview never stands in for the message.
// The texts are returned unqualified: no tone is judged.

package core

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Units: a retained text is cut at 6,000 characters after masking; the group window is 24 hours.
const (
	ExchangeTextBound        = 6000
	ExchangeReplyWindowHours = 24
	ExchangeDefaultCount     = 10
	ExchangeSinceCount       = 50
)

const ExchangeTruncationNote = "[truncated]" //nolint:misspell // wording of the note, kept short on purpose

const (
	ExchangeFromAgent  = "from_agent"
	ExchangeFromOwner  = "from_owner"
	ExchangeFromPerson = "from_contact"
)

var ExchangeChannelTypes = []string{
	"conversation_mail", "chat_1a1", "chat_groupe", "canal_equipe", "notes", //nolint:misspell // stored channel types, shared with Python
}

var ExchangeDirectTypes = []string{"chat_1a1", "conversation_mail", "notes", "agenda"} //nolint:misspell // stored channel types, shared with Python

var AutomatedPersonNatures = []string{"machine", "liste"} //nolint:misspell // stored natures, shared with Python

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

func ExchangeChannelTitle(title, ref *string, channelID int64) string {
	if title != nil && *title != "" {
		return *title
	}
	if ref != nil && *ref != "" {
		return *ref
	}
	return fmt.Sprintf("#%d", channelID)
}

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

func IsOwnerWritten(m ExchangeCandidate) bool {
	if m.Sender != nil {
		return *m.Sender == "titulaire" //nolint:misspell // stored sender value, shared with Python
	}
	return m.FromOwner
}

// Masks secrets before cutting, so a secret is never cut in two.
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

// A nil slice leaves its axis open; an empty one matches nothing.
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

// Nothing when n is not positive.
func LastExchanges(messages []ExchangeCandidate, n int) []ExchangeCandidate {
	if n <= 0 {
		return []ExchangeCandidate{}
	}
	if n >= len(messages) {
		return append([]ExchangeCandidate{}, messages...)
	}
	return append([]ExchangeCandidate{}, messages[len(messages)-n:]...)
}

// Counts are exchanges: 10 by default, 50 with a since bound.
func ExchangeCount(requested *int, hasSince bool) int {
	if requested != nil {
		return *requested
	}
	if hasSince {
		return ExchangeSinceCount
	}
	return ExchangeDefaultCount
}

// Messages a whole conversation returns when no count is asked (#911).
const ExchangeConversationMax = 200

func ConversationCount(requested *int) int {
	if requested != nil {
		return *requested
	}
	return ExchangeConversationMax
}

func ExchangeBody(channelType, subject, body string) string {
	if channelType == "conversation_mail" && subject != "" { //nolint:misspell // stored channel type, shared with Python
		return "Subject: " + subject + "\n" + body
	}
	if body == "" {
		return subject
	}
	return body
}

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

// The text is masked and bounded, never summarized.
func PresentExchange(c ExchangeCandidate, channelTitle, whenLocal, subject, body, note string) ExchangeEntry {
	text, truncated := BoundExchangeText(ExchangeBody(c.ChannelType, subject, body), ExchangeTextBound, note)
	return ExchangeEntry{
		ID: c.ID, WhenLocal: whenLocal, Channel: channelTitle, ChannelType: c.ChannelType,
		Direction: ExchangeDirection(c), Sender: c.Sender, Text: text, Truncated: truncated,
	}
}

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
