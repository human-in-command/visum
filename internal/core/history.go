// The pure decisions of the historical backfill (ported from the decision half of
// `assistant/historique.py`): the date window, what a page keeps, what it leaves to the collection, the resume
// decision of a source, the conduct on a connector error, and which chats a filter keeps. No database, no
// clock, no connector: the caller injects the messages, the cursors and the time.
//
//nolint:misspell // the JSON keys and the stored values are shared with Python, byte for byte
package core

import (
	"cmp"
	"slices"
	"strings"
	"time"
)

// The stored names of the historical backfill, shared with Python.
const (
	HistorySystem      = "historique" //nolint:misspell // stored system name shared with Python
	HistoryCloseReason = "historique" //nolint:misspell // stored close reason shared with Python
	HistoryDefaultDays = 120
	HistoryPauseSec    = 0.25 // between two calls of the connector
	History429PauseSec = 30.0 // after a 429 the retry layer could not absorb
	HistoryMaxFailures = 5    // sources failed in a row: the run stops (network or dead token)
)

// HistoryMailSource is one mail folder of the backfill: its cursor key and its folder name.
type HistoryMailSource struct {
	Key    string // "mails:recus" or "mails:envoyes"
	Folder string // "recus" or "envoyes"
}

// HistoryMailSources are the two mail sources, in the order the reference visits them.
var HistoryMailSources = [2]HistoryMailSource{
	{Key: "mails:recus", Folder: "recus"},     //nolint:misspell // stored cursor key shared with Python
	{Key: "mails:envoyes", Folder: "envoyes"}, //nolint:misspell // stored cursor key shared with Python
}

// HistoryWindowStart is the UTC ISO start of the window: `days` days before now.
func HistoryWindowStart(nowISO string, days int) string {
	now, err := ParseUTC(nowISO)
	if err != nil {
		return ""
	}
	return ToUTCISO(now.AddDate(0, 0, -days))
}

// HistoryInWindow says whether a message stands in the window (its date at or after the start). An unreadable
// date is outside.
func HistoryInWindow(receivedAt, startISO string) bool {
	at, err := ParseUTC(receivedAt)
	if err != nil {
		return false
	}
	start, serr := ParseUTC(startISO)
	return serr == nil && !at.Before(start)
}

// HistoryBefore says whether a message was received strictly before a bound (`dans_fenetre` cuts at the second:
// the message lost the sub-second of the bound). No bound: yes. An unreadable date: no.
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

// HistoryPartition splits one page into what it keeps, what fell outside the window, and what it leaves to the
// collection (`partager`): the window is [start, until), and a message that arrived at or after the collection
// bound has not been seen by a pass yet — stored here, it would be closed without ever waking.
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

// HistoryChatKey is the cursor key of one chat source.
func HistoryChatKey(ref string) string { return "chat:" + ref }

// HistoryBoundedKey is the cursor key of a run with a bound: its own, so a bounded run never declares the whole
// window done (`cle_bornee`).
func HistoryBoundedKey(key, untilISO string) string {
	if untilISO == "" {
		return key
	}
	return key + "@" + untilISO
}

// HistoryReusableSuite is an opaque pagination cursor that a resume can follow directly: an expiring nextLink
// URL is not one (`_suite_reutilisable`).
func HistoryReusableSuite(suite string) string {
	s := strings.TrimSpace(suite)
	if s == "" || strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
		return ""
	}
	return s
}

// HistoryOlderBound is the older of two timestamps: the cursor of a source never moves forward on a resume
// (`_plus_ancien_borne`). An unreadable bound keeps the other answer.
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

// HistoryCursor is one saved cursor of one source, the exact JSON shape the reference stores. Oldest is the
// oldest item already read (nil when none was); Read and Inserted carry the running counts of the source.
type HistoryCursor struct {
	State    string  `json:"etat"`              // "fait", "en_cours" or "illisible"
	Oldest   *string `json:"plus_ancien"`       // the oldest item read, null when none
	Suite    string  `json:"suite,omitempty"`   // an opaque pagination cursor a resume can follow
	Start    string  `json:"debut,omitempty"`   // the window start this cursor covers
	Read     int     `json:"lus,omitempty"`     // messages read by this run of the source
	Inserted int     `json:"inseres,omitempty"` // messages inserted by this run of the source
	Updated  string  `json:"maj,omitempty"`     // the instant the cursor was written
}

// What one source does on a resume.
type HistoryResumeAction int

const (
	HistoryResumeFresh HistoryResumeAction = iota // start again from the top (replay, idempotent)
	HistoryResumeBelow                            // resume under the oldest item already read
	HistoryResumeSkip                             // the cursor already covers the window, or is unreadable
)

// HistoryResume is the decision for one source (`decision_reprise`): what to do, where to restart, and the
// opaque pagination cursor to follow when one was saved.
type HistoryResume struct {
	Action     HistoryResumeAction
	Before     string // the oldest item already read, "" when the run starts from the top
	Suite      string // an opaque pagination cursor, "" when there is none to follow
	Unreadable bool   // the source answered 403: skipped and counted apart
	Reason     string // the catalogue key of the internal reason, translated nowhere but the log
}

// HistoryResumeDecision decides what one source does (`decision_reprise`): without --resume a run replays from
// the top; with it, a cursor that covers the window is skipped, an unreadable (403) one too, and a cursor with a
// position resumes under the oldest item already read.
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

// HistoryChatInWindow says whether a chat can hold anything of the window: one whose last message is older than
// the start has nothing to store. An unknown preview is read.
func HistoryChatInWindow(previewISO, startISO string) bool {
	if previewISO == "" {
		return true
	}
	return HistoryInWindow(previewISO, startISO)
}

// HistoryChatMatches says whether a chat is one `--chat REF` named: the exact Graph id, or the exact title,
// case aside (`chat_correspond`).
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

// HistoryIdentities are the identities of one person, each one normalized: only an identity decides that a chat
// concerns them, never a name.
type HistoryIdentities struct {
	Accounts     map[string]bool // AAD account ids
	Mails        map[string]bool // lowercased mail addresses
	Phones       map[string]bool // normalized phone numbers
	MessagingIDs map[string]bool // lowercased messaging ids, blanks dropped
}

// HistoryIdentitiesOf builds the identities of one person out of their stored identity rows: an account id, a
// mail, a phone (normalized with the default country code of the configuration) or a messaging id.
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

// HistoryChatConcerned says whether one of these identities is a member of the chat (`chat_concerne`): by
// account id, by mail, by normalized phone, or by messaging id.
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

// StoredIdentity is one identity row of a person, as the database holds it.
type StoredIdentity struct {
	Kind  string // "compte_id", "mail", "telephone", "messagerie_id"
	Value string
}

// HistoryBudgetSpent says whether the run ran out of its budget of seconds.
func HistoryBudgetSpent(elapsed, budgetSec float64) bool {
	return budgetSec != 0 && elapsed >= budgetSec
}

// HistoryPageDone says whether a source is exhausted after one page (`page_terminee`): no next page, or the
// oldest item of the page is under the window.
func HistoryPageDone(oldest, startISO, suite string) bool {
	if suite == "" {
		return true
	}
	return oldest != "" && !HistoryInWindow(oldest, startISO)
}

// What the run does on a connector error.
type HistoryConduct int

const (
	HistoryConductUnreadable   HistoryConduct = iota // a 403: the source is skipped, counted apart
	HistoryConductRetry429                           // one pause, then one more try
	HistoryConductRateLimited                        // a 429 that stayed: the run stops
	HistoryConductStop                               // too many failures in a row: the run stops
	HistoryConductSourceFailed                       // the source failed: the next one is visited
)

// HistoryErrorConduct decides what an error of the connector means (`conduite_erreur`): a 403 makes the source
// unreadable, a 429 is retried once after a pause and then stops the run, too many failures in a row stop it,
// and any other error fails the source alone.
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

// HistorySourceChat is one chat source of a run: the channel and the preview of its last message.
type HistorySourceChat struct {
	Channel SourceChannel
	Preview string // UTC ISO of the last message, "" when unknown
}

// OrderHistorySources puts the chats oldest last: the most talking ones are read first
// (`ordonner_sources`).
func OrderHistorySources(chats []HistorySourceChat) []HistorySourceChat {
	out := slices.Clone(chats)
	slices.SortStableFunc(out, func(a, b HistorySourceChat) int {
		return cmp.Compare(b.Preview, a.Preview)
	})
	return out
}

// HistoryProgressDue says whether a progress line is due: every interval seconds, or when the run forces one.
func HistoryProgressDue(elapsed, lastEmission, everySec float64, force bool) bool {
	if everySec <= 0 {
		everySec = 30
	}
	return force || elapsed-lastEmission >= everySec
}
