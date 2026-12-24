// A window the cursor moved past is recorded with a stable reason, never as text in the pass error.

package core

import (
	"strconv"
	"strings"
	"time"
)

// Stable codes stored in the ledger: never rename one.
const (
	GapPageLimit         = "page_limit"
	GapUIDValidityReset  = "uidvalidity_reset"
	GapHistoryExpired    = "history_expired"
	GapUnreadableMessage = "unreadable_message"
)

const (
	GapListDays  = 7 // days
	GapListLimit = 20
	GapToldLimit = 5
)

var gapReasons = []string{GapPageLimit, GapUIDValidityReset, GapHistoryExpired, GapUnreadableMessage}

// From or To is "" when the connector does not know it; the store completes them.
type CollectionGap struct {
	Channel string
	From    string // UTC ISO
	To      string // UTC ISO
	Reason  string
	// Recorded once while it stays open for its channel, though a connector re-reads the same message at each pass.
	Once bool
}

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
	// FillAttempts counts the failed fills; FillGivenUpAt is "" while the gap is still tried.
	FillAttempts  int
	FillGivenUpAt string
}

func ValidGapReason(reason string) bool {
	return containsString(gapReasons, reason)
}

// The start stays unknown rather than naming the window that was read, since what was cut lies before lastReadAt.
// A gap with no channel or an unknown reason is refused.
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

func InvalidGapWarning(gap CollectionGap) string {
	return "gap not recorded (" + gap.Reason + ") " + gap.Channel + " " + gap.From + " → " + gap.To
}

// "?" for a bound nobody knows.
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

func GapIDs(gaps []RecordedGap) []int64 {
	ids := make([]int64, len(gaps))
	for i, gap := range gaps {
		ids[i] = gap.ID
	}
	return ids
}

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

// Marks a wake-up that told only gaps, so it does not count as the day's alert: a failure later that day is still told.
func GapWarningMark(label string, ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return label + " : gap " + strings.Join(parts, ",")
}
