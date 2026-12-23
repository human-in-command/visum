// The gap ledger: a window a connector could not read, and that its cursor moved past, is a fact recorded with a stable
// reason, never a line of text in the pass error. Each new gap is told once by the health wake-up, naming the account
// and the window. Pure: the caller reads and writes the ledger.

package core

import (
	"strconv"
	"strings"
	"time"
)

// The reasons of a gap, stable English codes stored in the ledger. Never rename one.
const (
	GapPageLimit         = "page_limit"         // the source had more than the pages a pass reads: the older ones were cut
	GapUIDValidityReset  = "uidvalidity_reset"  // an IMAP folder was renumbered: what arrived since the last pass was skipped
	GapHistoryExpired    = "history_expired"    // the change history of the source no longer reaches the cursor
	GapUnreadableMessage = "unreadable_message" // one mail could not be read and was set aside
)

// Bounds of the ledger shown by `collection state`, `welcome` and the health wake-up.
const (
	GapListDays  = 7  // the gaps not filled recorded in the last days are listed
	GapListLimit = 20 // at most that many, newest first
	GapToldLimit = 5  // a health wake-up names that many gaps, and counts the others
)

var gapReasons = []string{GapPageLimit, GapUIDValidityReset, GapHistoryExpired, GapUnreadableMessage}

// CollectionGap is a window a pass could not read and its cursor moved past: the messages of Channel (a conversation
// reference, or a mail folder) between From and To were not collected. From or To is "" when the connector does not
// know it: the store completes them (CompleteGap).
type CollectionGap struct {
	Channel string
	From    string // UTC ISO
	To      string // UTC ISO
	Reason  string // one of the Gap* codes
	// Once says the gap is recorded once while it stays open for its channel: a connector that reads the same
	// message again at each pass (the margin of late messages) names it at each pass, and the ledger keeps one.
	Once bool
}

// RecordedGap is a gap of the ledger.
type RecordedGap struct {
	ID         int64
	Connector  string
	Account    string // slug, "" for a connector without accounts
	Channel    string
	From       string
	To         string
	Reason     string
	RecordedAt string
	ReportedAt string // "" until a health wake-up told it
	FilledAt   string // "" until the history filled it
	// FillAttempts counts the fills of this gap that failed; FillGivenUpAt is when the limit was reached ("" while the
	// gap is still tried). A given-up gap waits for a hand fill and shows so in `collection state`.
	FillAttempts  int
	FillGivenUpAt string
}

// ValidGapReason says whether reason is one of the stable codes of a gap.
func ValidGapReason(reason string) bool {
	return containsString(gapReasons, reason)
}

// CompleteGap gives a gap the bounds its connector did not know: To is the instant of the pass, From the last time the
// cursor of the source moved (lastReadAt), unless that is after To: what was cut then lies before lastReadAt, and the
// start stays unknown rather than naming the window that was read. A gap without a channel or with an unknown reason is refused: the caller
// tells it as a warning instead of recording it.
func CompleteGap(gap CollectionGap, lastReadAt, now string) (CollectionGap, bool) {
	gap.Channel = strings.TrimSpace(gap.Channel)
	if gap.Channel == "" || !ValidGapReason(gap.Reason) {
		return CollectionGap{}, false
	}
	if gap.To == "" {
		gap.To = now
	}
	if gap.From == "" && lastReadAt <= gap.To {
		gap.From = lastReadAt
	}
	if gap.From != "" && gap.To != "" && gap.From > gap.To {
		gap.From, gap.To = gap.To, gap.From
	}
	return gap, true
}

// InvalidGapWarning is the warning of a gap the ledger refused, so that it is not lost either.
func InvalidGapWarning(gap CollectionGap) string {
	return "gap not recorded (" + gap.Reason + ") " + gap.Channel + " " + gap.From + " → " + gap.To
}

// GapWindow renders the window of a gap in local time, "?" for a bound nobody knows.
func GapWindow(gap RecordedGap, zone *time.Location) string {
	return gapInstant(gap.From, zone) + " → " + gapInstant(gap.To, zone)
}

func gapInstant(iso string, zone *time.Location) string {
	if iso == "" {
		return "?"
	}
	parsed, err := ParseUTC(iso)
	if err != nil {
		return iso
	}
	return LocalISO(parsed, zone)
}

// GapIDs is the ids of gaps, in their order.
func GapIDs(gaps []RecordedGap) []int64 {
	ids := make([]int64, len(gaps))
	for i, gap := range gaps {
		ids[i] = gap.ID
	}
	return ids
}

// gapTroubles is what a health wake-up says of the gaps: each one with its channel, window and reason, up to
// GapToldLimit, then how many more.
func gapTroubles(gaps []RecordedGap, zone *time.Location, tr *Translator) []string {
	troubles := make([]string, 0, min(len(gaps), GapToldLimit)+1)
	for i, gap := range gaps {
		if i == GapToldLimit {
			troubles = append(troubles, tr.T("msg.regles.health_gaps_more", IntParam("n", int64(len(gaps)-GapToldLimit))))
			break
		}
		troubles = append(troubles, tr.T("msg.regles.health_gap",
			StringParam("channel", gap.Channel), StringParam("window", GapWindow(gap, zone)),
			StringParam("reason", gap.Reason)))
	}
	return troubles
}

// GapWarningMark is the mark a health wake-up that told only gaps leaves in its history, so that it does not count as
// the alert of the day: a failure later the same day is still told.
func GapWarningMark(label string, ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return label + " : gap " + strings.Join(parts, ",")
}
