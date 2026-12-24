// A chat platform also mails a notification for a message already collected from the chat: as mail, it would look unanswered (visum#69).
// Nothing is written: the link is derived at read time.

package core

import (
	"regexp"
	"strings"
	"time"
	"unicode"
)

var EchoNotificationSenders = map[string][]string{
	"teams": {"no-reply@teams.mail.microsoft", "noreply@email.teams.microsoft.com"},
}

var EchoChatChannelTypes = map[string][]string{
	"teams": {"chat_1a1", "chat_groupe", "canal_equipe"}, //nolint:misspell // stored channel types, shared with Python
}

const (
	EchoWindowBefore     = 24 * time.Hour
	EchoWindowAfter      = 10 * time.Minute
	EchoExcerptMax       = 30
	EchoExcerptMin       = 2
	EchoExcerptNoNameMin = 8
)

var accentFold = map[rune]string{
	'à': "a", 'á': "a", 'â': "a", 'ã': "a", 'ä': "a", 'å': "a", 'æ': "ae",
	'ç': "c", 'è': "e", 'é': "e", 'ê': "e", 'ë': "e",
	'ì': "i", 'í': "i", 'î': "i", 'ï': "i", 'ð': "d", 'ñ': "n",
	'ò': "o", 'ó': "o", 'ô': "o", 'õ': "o", 'ö': "o", 'ø': "o",
	'ù': "u", 'ú': "u", 'û': "u", 'ü': "u", 'ý': "y", 'ÿ': "y", 'þ': "th", 'ß': "ss",
	'ā': "a", 'ă': "a", 'ą': "a", 'ć': "c", 'ĉ': "c", 'ċ': "c", 'č': "c",
	'ď': "d", 'đ': "d", 'ē': "e", 'ĕ': "e", 'ė': "e", 'ę': "e", 'ě': "e",
	'ĝ': "g", 'ğ': "g", 'ġ': "g", 'ģ': "g", 'ĥ': "h", 'ħ': "h",
	'ĩ': "i", 'ī': "i", 'ĭ': "i", 'į': "i", 'ı': "i",
	'ĵ': "j", 'ķ': "k", 'ĺ': "l", 'ļ': "l", 'ľ': "l", 'ŀ': "l", 'ł': "l",
	'ń': "n", 'ņ': "n", 'ň': "n", 'ŋ': "n", 'ō': "o", 'ŏ': "o", 'ő': "o",
	'ŕ': "r", 'ŗ': "r", 'ř': "r", 'ś': "s", 'ŝ': "s", 'ş': "s", 'š': "s",
	'ţ': "t", 'ť': "t", 'ŧ': "t", 'ũ': "u", 'ū': "u", 'ŭ': "u", 'ů': "u", 'ű': "u", 'ų': "u",
	'ŵ': "w", 'ŷ': "y", 'ź': "z", 'ż': "z", 'ž': "z", 'ſ': "s",
}

func NormalizeForEcho(text string) string {
	var b strings.Builder
	spacePending := false
	for _, r := range text {
		if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) {
			continue
		}
		lower := unicode.ToLower(r)
		folded, ok := accentFold[lower]
		if !ok {
			folded = string(lower)
		}
		for _, fr := range folded {
			if unicode.IsSpace(fr) {
				spacePending = true
				continue
			}
			if spacePending && b.Len() > 0 {
				b.WriteByte(' ')
			}
			spacePending = false
			b.WriteRune(fr)
		}
	}
	return b.String()
}

func EchoSkeleton(text string) string {
	var b strings.Builder
	for _, r := range NormalizeForEcho(text) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsNumber(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func NotificationPlatform(address string) (string, bool) {
	a := strings.ToLower(strings.TrimSpace(address))
	for platform, senders := range EchoNotificationSenders {
		if containsString(senders, a) {
			return platform, true
		}
	}
	return "", false
}

var echoSubjectPatterns = []string{
	`^(.+?) sent (?:you )?(?:a message|\d+ messages)\b`,
	`^(.+?) (?:mentioned you|mentioned everyone|replied)\b`,
	`^(.+?) a envoyé (?:un message|\d+\s+messages)\b`,                             //nolint:misspell // French subject words, shared with Python
	`^(.+?) (?:vous a mentionné|a mentionné|mentionné tout le monde|a répondu)\b`, //nolint:misspell // French subject words, shared with Python
}

var echoSubjectRegexps = compileEchoSubjects()

func compileEchoSubjects() []*regexp.Regexp {
	out := make([]*regexp.Regexp, len(echoSubjectPatterns))
	for i, p := range echoSubjectPatterns {
		out[i] = regexp.MustCompile(`(?i)` + p)
	}
	return out
}

var echoSenderPattern = regexp.MustCompile(`(?i)^(.+?) (?:in|dans) (?:Microsoft )?Teams$`)
var echoSummaryPattern = regexp.MustCompile(`(?i)^(?:you have|you've got|new activity|vous avez|nouvelle activit)`) //nolint:misspell // French subject words, shared with Python
var echoBannerPattern = regexp.MustCompile(`(?i)zjqcmqryfpfpt`)

// False for a summary that names nobody.
func NotifiedName(subject, authorName string) (string, bool) {
	for _, pattern := range echoSubjectRegexps {
		if m := pattern.FindStringSubmatch(strings.TrimSpace(subject)); m != nil {
			name := strings.TrimSpace(m[1])
			lower := strings.ToLower(name)
			if lower != "you" && lower != "vous" { //nolint:misspell // French subject word, shared with Python
				return name, true
			}
		}
	}
	m := echoSenderPattern.FindStringSubmatch(strings.TrimSpace(authorName))
	if m == nil || echoSummaryPattern.MatchString(strings.TrimSpace(m[1])) {
		return "", false
	}
	return strings.TrimSpace(m[1]), true
}

// False when there is none. A security banner ends the search.
func EchoExcerpt(body string) (string, bool) {
	for _, line := range strings.Split(body, "\n") {
		if echoBannerPattern.MatchString(line) {
			return "", false
		}
		skeleton := EchoSkeleton(line)
		if len([]rune(skeleton)) >= EchoExcerptMin {
			runes := []rune(skeleton)
			if len(runes) > EchoExcerptMax {
				runes = runes[:EchoExcerptMax]
			}
			return string(runes), true
		}
	}
	return "", false
}

type EchoMessage struct {
	AuthorMail string
	Subject    string
	AuthorName string
	Body       string
}

type EchoInfo struct {
	Platform string
	Name     string
	HasName  bool
	Excerpt  string
}

func DetectEcho(m EchoMessage) (EchoInfo, bool) {
	platform, ok := NotificationPlatform(m.AuthorMail)
	if !ok {
		return EchoInfo{}, false
	}
	excerpt, ok := EchoExcerpt(m.Body)
	if !ok || excerpt == "" {
		return EchoInfo{}, false
	}
	name, hasName := NotifiedName(m.Subject, m.AuthorName)
	return EchoInfo{Platform: platform, Name: name, HasName: hasName, Excerpt: excerpt}, true
}

func EchoWindow(receivedAt string) (string, string, error) {
	t, err := ParseUTC(receivedAt)
	if err != nil {
		return "", "", err
	}
	return ToUTCISO(t.Add(-EchoWindowBefore)), ToUTCISO(t.Add(EchoWindowAfter)), nil
}

func sameEchoPerson(name string, hasName bool, authorName string) bool {
	if !hasName {
		return true
	}
	a := map[string]bool{}
	for _, w := range strings.Fields(NormalizeForEcho(name)) {
		a[w] = true
	}
	b := map[string]bool{}
	for _, w := range strings.Fields(NormalizeForEcho(authorName)) {
		b[w] = true
	}
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	subset := func(x, y map[string]bool) bool {
		for w := range x {
			if !y[w] {
				return false
			}
		}
		return true
	}
	return subset(a, b) || subset(b, a)
}

type EchoCandidate struct {
	ID          int64
	ChannelType string
	ReceivedAt  string
	AuthorName  string
	Body        string
}

func FindEchoOriginal(info EchoInfo, receivedAt string, candidates []EchoCandidate) (int64, bool) {
	if !info.HasName && len([]rune(info.Excerpt)) < EchoExcerptNoNameMin {
		return 0, false
	}
	from, to, err := EchoWindow(receivedAt)
	if err != nil {
		return 0, false
	}
	at, err := ParseUTC(receivedAt)
	if err != nil {
		return 0, false
	}
	types := EchoChatChannelTypes[info.Platform]
	bestID := int64(0)
	bestGap := -1.0
	found := false
	for _, c := range candidates {
		if !containsString(types, c.ChannelType) || c.ReceivedAt == "" || c.ReceivedAt < from || c.ReceivedAt > to {
			continue
		}
		if !strings.HasPrefix(EchoSkeleton(c.Body), info.Excerpt) {
			continue
		}
		if !sameEchoPerson(info.Name, info.HasName, c.AuthorName) {
			continue
		}
		candidateAt, err := ParseUTC(c.ReceivedAt)
		if err != nil {
			continue
		}
		gap := candidateAt.Sub(at).Seconds()
		if gap < 0 {
			gap = -gap
		}
		if !found || gap < bestGap || (gap == bestGap && c.ID < bestID) {
			found, bestGap, bestID = true, gap, c.ID
		}
	}
	return bestID, found
}

type PartialMessage struct {
	ID          int64
	ReceivedAt  string
	ChannelType string
}

type PartialHint struct {
	ID          int64
	ChannelType string
	ReceivedAt  string
}

// The filtered reading is not refused, it is informed.
func PartialReadingHint(all, retained []PartialMessage) (PartialHint, bool) {
	retainedIDs := map[int64]bool{}
	lastRetained := ""
	for _, m := range retained {
		retainedIDs[m.ID] = true
		if m.ReceivedAt > lastRetained {
			lastRetained = m.ReceivedAt
		}
	}
	var newest *PartialMessage
	for i := range all {
		m := &all[i]
		if retainedIDs[m.ID] || m.ReceivedAt == "" {
			continue
		}
		if newest == nil || m.ReceivedAt > newest.ReceivedAt ||
			(m.ReceivedAt == newest.ReceivedAt && m.ID > newest.ID) {
			newest = m
		}
	}
	if newest == nil || newest.ReceivedAt <= lastRetained {
		return PartialHint{}, false
	}
	return PartialHint{ID: newest.ID, ChannelType: newest.ChannelType, ReceivedAt: newest.ReceivedAt}, true
}
