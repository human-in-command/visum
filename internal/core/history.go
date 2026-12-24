// Pure decisions of the historical backfill: no database, clock or connector; the caller injects them.
//
//nolint:misspell // the JSON keys and the stored values are shared with Python, byte for byte
package core

import (
	"cmp"
	"slices"
	"strings"
	"time"
)

const (
	HistorySystem      = "historique" //nolint:misspell // stored system name shared with Python
	HistoryCloseReason = "historique" //nolint:misspell // stored close reason shared with Python
	HistoryDefaultDays = 120
	HistoryPauseSec    = 0.25
	History429PauseSec = 30.0 // after a 429 the retry layer could not absorb
	HistoryMaxFailures = 5    // sources failed in a row: the run stops (network or dead token)
)

type HistoryMailSource struct {
	Key    string
	Folder string
}

var HistoryMailSources = [2]HistoryMailSource{
	{Key: "mails:recus", Folder: "recus"},     //nolint:misspell // stored cursor key shared with Python
	{Key: "mails:envoyes", Folder: "envoyes"}, //nolint:misspell // stored cursor key shared with Python
}

func HistoryWindowStart(nowISO string, days int) string {
	now, err := ParseUTC(nowISO)
	if err != nil {
		return ""
	}
	return ToUTCISO(now.AddDate(0, 0, -days))
}

// An unreadable date is outside the window.
func HistoryInWindow(receivedAt, startISO string) bool {
	at, err := ParseUTC(receivedAt)
	if err != nil {
		return false
	}
	start, serr := ParseUTC(startISO)
	return serr == nil && !at.Before(start)
}

// Cut at the second; no bound means yes, an unreadable date no.
func HistoryBefore(receivedAt, boundISO string) bool {
	if boundISO == "" {
		return true
	}
	at, err := ParseUTC(receivedAt)
	if err != nil {
		return false
	}
	bound, berr := ParseUTC(boundISO)
	if berr != nil {
		return false
	}
	return at.Before(bound.Truncate(time.Second))
}

// A message at or after the collection bound is left to the collection: stored here, it would close without ever waking.
func HistoryPartition(messages []SourceMessage, startISO, untilISO, collectionBound string,
) (kept, outside, leftToCollection []SourceMessage) {
	for _, m := range messages {
		in := HistoryInWindow(m.ReceivedAt, startISO) && HistoryBefore(m.ReceivedAt, untilISO)
		switch {
		case !in:
			outside = append(outside, m)
		case !HistoryBefore(m.ReceivedAt, collectionBound):
			leftToCollection = append(leftToCollection, m)
		default:
			kept = append(kept, m)
		}
	}
	return kept, outside, leftToCollection
}

func HistoryChatKey(ref string) string { return "chat:" + ref }

// A bounded run has its own cursor key: it never declares the whole window done.
func HistoryBoundedKey(key, untilISO string) string {
	if untilISO == "" {
		return key
	}
	return key + "@" + untilISO
}

// An expiring nextLink URL is not reusable: a resume cannot follow it.
func HistoryReusableSuite(suite string) string {
	s := strings.TrimSpace(suite)
	if s == "" || strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
		return ""
	}
	return s
}

// The cursor never moves forward on a resume; an unreadable bound keeps the other one.
func HistoryOlderBound(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}
	if at, err := ParseUTC(a); err == nil {
		if other, oerr := ParseUTC(b); oerr == nil && at.After(other) {
			return b
		}
	}
	return a
}

// Oldest is nil when none was read. The JSON keys are the reference's, byte for byte.
type HistoryCursor struct {
	State    string  `json:"etat"`
	Oldest   *string `json:"plus_ancien"` // the oldest item read, null when none
	Suite    string  `json:"suite,omitempty"`
	Start    string  `json:"debut,omitempty"`
	Read     int     `json:"lus,omitempty"`
	Inserted int     `json:"inseres,omitempty"`
	Updated  string  `json:"maj,omitempty"`
}

type HistoryResumeAction int

const (
	HistoryResumeFresh HistoryResumeAction = iota
	HistoryResumeBelow
	HistoryResumeSkip
)

type HistoryResume struct {
	Action     HistoryResumeAction
	Before     string // the oldest item already read, "" when the run starts from the top
	Suite      string // an opaque pagination cursor, "" when there is none to follow
	Unreadable bool   // the source answered 403: skipped and counted apart
	Reason     string
}

func HistoryResumeDecision(cursor *HistoryCursor, resume bool, startISO string) HistoryResume {
	if !resume || cursor == nil {
		return HistoryResume{Action: HistoryResumeFresh, Reason: "msg.historique.resume_from_top"}
	}
	switch {
	case cursor.State == "illisible":
		return HistoryResume{Action: HistoryResumeSkip, Unreadable: true, Reason: "msg.historique.resume_unreadable_403"}
	case cursor.State == "fait" && cursor.Start != "":
		if at, err := ParseUTC(cursor.Start); err == nil {
			if start, serr := ParseUTC(startISO); serr == nil && !at.After(start) {
				return HistoryResume{Action: HistoryResumeSkip, Reason: "msg.historique.resume_already_done"}
			}
		}
	}
	oldest, suite := "", HistoryReusableSuite(cursor.Suite)
	if cursor.Oldest != nil {
		oldest = *cursor.Oldest
	}
	if oldest != "" || suite != "" {
		return HistoryResume{Action: HistoryResumeBelow, Before: oldest, Suite: suite,
			Reason: "msg.historique.resume_resume_below_oldest"}
	}
	return HistoryResume{Action: HistoryResumeFresh, Reason: "msg.historique.resume_cursor_without_position"}
}

// An unknown preview is read.
func HistoryChatInWindow(previewISO, startISO string) bool {
	if previewISO == "" {
		return true
	}
	return HistoryInWindow(previewISO, startISO)
}

func HistoryChatMatches(channel SourceChannel, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ""
	}
	if channel.Ref == ref || strings.TrimSpace(strings.ToLower(channel.Title)) == strings.ToLower(ref) {
		return ref
	}
	return ""
}

// Only an identity decides that a chat concerns a person, never a name.
type HistoryIdentities struct {
	Accounts     map[string]bool
	Mails        map[string]bool
	Phones       map[string]bool
	MessagingIDs map[string]bool
}

func HistoryIdentitiesOf(rows []StoredIdentity, defaultCountryCode string) HistoryIdentities {
	out := HistoryIdentities{Accounts: map[string]bool{}, Mails: map[string]bool{},
		Phones: map[string]bool{}, MessagingIDs: map[string]bool{}}
	for _, row := range rows {
		value := strings.TrimSpace(row.Value)
		if value == "" {
			continue
		}
		switch row.Kind {
		case "compte_id":
			out.Accounts[value] = true
		case "mail":
			out.Mails[strings.ToLower(value)] = true
		case "telephone":
			if phone, ok := TryNormalizePhoneNumber(value, nil, defaultCountryCode); ok {
				out.Phones[phone] = true
			}
		case "messagerie_id":
			out.MessagingIDs[strings.ToLower(value)] = true
		}
	}
	return out
}

func HistoryChatConcerned(channel SourceChannel, idents HistoryIdentities) bool {
	none := len(idents.Accounts) == 0 && len(idents.Mails) == 0 && len(idents.Phones) == 0 && len(idents.MessagingIDs) == 0
	if none {
		return false
	}
	for _, member := range channel.Members {
		if member.AccountID != "" && idents.Accounts[member.AccountID] {
			return true
		}
		if member.Mail != "" && idents.Mails[strings.ToLower(member.Mail)] {
			return true
		}
		if len(idents.Phones) > 0 && member.Phone != "" {
			if phone, ok := TryNormalizePhoneNumber(member.Phone, nil, ""); ok && idents.Phones[phone] {
				return true
			}
		}
		if member.MessagingID != "" && idents.MessagingIDs[strings.ToLower(member.MessagingID)] {
			return true
		}
	}
	return false
}

type StoredIdentity struct {
	Kind  string
	Value string
}

// Budget and elapsed time, in seconds.
func HistoryBudgetSpent(elapsed, budgetSec float64) bool {
	return budgetSec != 0 && elapsed >= budgetSec
}

func HistoryPageDone(oldest, startISO, suite string) bool {
	if suite == "" {
		return true
	}
	return oldest != "" && !HistoryInWindow(oldest, startISO)
}

type HistoryConduct int

const (
	HistoryConductUnreadable HistoryConduct = iota // a 403: the source is skipped, counted apart
	HistoryConductRetry429
	HistoryConductRateLimited
	HistoryConductStop
	HistoryConductSourceFailed // the source failed: the next one is visited
)

func HistoryErrorConduct(status int, alreadyRetried429 bool, consecutiveFailures int) HistoryConduct {
	switch {
	case status == 403:
		return HistoryConductUnreadable
	case status == 429:
		if alreadyRetried429 {
			return HistoryConductRateLimited
		}
		return HistoryConductRetry429
	case consecutiveFailures+1 >= HistoryMaxFailures:
		return HistoryConductStop
	}
	return HistoryConductSourceFailed
}

type HistorySourceChat struct {
	Channel SourceChannel
	Preview string // UTC ISO of the last message, "" when unknown
}

func OrderHistorySources(chats []HistorySourceChat) []HistorySourceChat {
	out := slices.Clone(chats)
	slices.SortStableFunc(out, func(a, b HistorySourceChat) int {
		return cmp.Compare(b.Preview, a.Preview)
	})
	return out
}

// Times are in seconds.
func HistoryProgressDue(elapsed, lastEmission, everySec float64, force bool) bool {
	if everySec <= 0 {
		everySec = 30
	}
	return force || elapsed-lastEmission >= everySec
}
