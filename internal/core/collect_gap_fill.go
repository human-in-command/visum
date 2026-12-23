// Which recorded collection gaps one run fills through the history backfill (#773): the eligible ones, over which
// window, in which order and within which budget, and why the others wait or are dropped. Pure: the caller reads the
// ledger, the abilities of the connectors and the passes of the run, then executes the plan.

package core

import (
	"cmp"
	"slices"
	"time"
)

// The bounds of the automatic fill. They are the decision of the owner (#773): no configuration key.
const (
	GapUnknownStartDays = 7  // a gap whose start nobody knows is read from that many days before its end
	GapFillMaxAgeDays   = 14 // a gap that ended longer ago is not filled automatically: waking on it is noise
	GapFillPerRun       = 3  // gaps filled in one run at most
	GapFillBudgetSec    = 60 // seconds for all the fills of one run
	GapFillMaxAttempts  = 3  // failed attempts after which a gap is given up
)

// GapClockMargin widens both ends of the window of a renumbered folder. Its bounds come from the clock of this
// machine, when the mail server dates the mails: one that arrived during the last pass, or on a server running late,
// lies just before the start. A mail read again is the same mail, not a second one.
const GapClockMargin = time.Hour

// Why a gap is left out of a run, stable English codes shown to the agent. Never rename one.
const (
	GapSkipNoReader      = "no_reader"      // its connector cannot read this channel back
	GapSkipTooOld        = "too_old"        // it ended more than GapFillMaxAgeDays ago: by hand only
	GapSkipGivenUp       = "given_up"       // GapFillMaxAttempts attempts failed
	GapSkipAccountFailed = "account_failed" // its account had no good pass in this run
	GapSkipBudget        = "budget"         // eligible, waits for a next run
)

var gapSkipReasons = []string{GapSkipNoReader, GapSkipTooOld, GapSkipGivenUp, GapSkipAccountFailed, GapSkipBudget}

// GapSource is one account of one connector, as a pass reads it. Account is "" for a connector without accounts.
type GapSource struct {
	Connector string
	Account   string
}

// GapReaders is what a connector can read back.
type GapReaders struct {
	Chats   bool // ConnectorHistoryChats
	Folders bool // ConnectorHistoryWindow
}

// GapCandidate is a gap of the ledger with what earlier runs left on it.
type GapCandidate struct {
	Gap      RecordedGap
	Attempts int    // failed fills so far
	Cursor   string // where a fill cut by the budget resumes, "" from the start
}

// GapFillInput is what the plan of one run is decided from.
type GapFillInput struct {
	Now    string // UTC ISO
	Gaps   []GapCandidate
	Read   map[string]GapReaders // by connector name; a connector absent reads nothing back
	Passed map[GapSource]bool    // the sources that had a good pass in this run
}

// GapFill is one gap to fill in this run, over [From, To].
type GapFill struct {
	Gap          RecordedGap
	Chat         bool   // read with PageHistoryChat, else with PageHistoryWindow
	From         string // UTC ISO
	To           string // UTC ISO
	AssumedStart bool   // nobody knew the start: From is GapUnknownStartDays before To
	Cursor       string
}

// GapLeftOut is a gap this run does not fill, with one of the GapSkip* codes.
type GapLeftOut struct {
	Gap    RecordedGap
	Reason string
}

// GapFillPlan is the fills of one run, oldest recorded first, the gaps left out in the same order, and the seconds
// the fills share: the caller stops there, and a gap it cut keeps a cursor for the next run.
type GapFillPlan struct {
	Fills     []GapFill
	LeftOut   []GapLeftOut
	BudgetSec int
}

// PlanGapFills plans the automatic fills of one run. A filled gap is in neither list.
func PlanGapFills(in GapFillInput) GapFillPlan {
	gaps := slices.Clone(in.Gaps)
	slices.SortStableFunc(gaps, func(a, b GapCandidate) int {
		return cmp.Or(cmp.Compare(a.Gap.RecordedAt, b.Gap.RecordedAt), cmp.Compare(a.Gap.ID, b.Gap.ID))
	})
	plan := GapFillPlan{BudgetSec: GapFillBudgetSec}
	for _, candidate := range gaps {
		if candidate.Gap.FilledAt != "" {
			continue
		}
		fill, reason := gapFillOf(candidate, in)
		if reason == "" && len(plan.Fills) >= GapFillPerRun {
			reason = GapSkipBudget
		}
		if reason != "" {
			plan.LeftOut = append(plan.LeftOut, GapLeftOut{Gap: candidate.Gap, Reason: reason})
			continue
		}
		plan.Fills = append(plan.Fills, fill)
	}
	return plan
}

// gapFillOf is the fill of one gap, or why it has none. The reasons that last come before those of this run.
func gapFillOf(candidate GapCandidate, in GapFillInput) (GapFill, string) {
	return GapFillOfGap(candidate, in, false)
}

// GapFillOfGap is the fill of one gap, or why it has none. force is a fill asked for by hand (`fill-gaps --gap`): it
// goes past the age limit and the give-up, and nothing else (a gap with no reader or an account that failed still has
// no fill).
func GapFillOfGap(candidate GapCandidate, in GapFillInput, force bool) (GapFill, string) {
	gap := candidate.Gap
	if !force && candidate.Attempts >= GapFillMaxAttempts {
		return GapFill{}, GapSkipGivenUp
	}
	// A connector with chats records its gaps on a chat, the others on a mail folder.
	descriptor, known := ConnectorDescriptorOf(gap.Connector)
	readers := in.Read[gap.Connector]
	chat := descriptor.Chats
	if !known || (chat && !readers.Chats) || (!chat && !readers.Folders) {
		return GapFill{}, GapSkipNoReader
	}
	fill := GapFill{Gap: gap, Chat: chat, Cursor: candidate.Cursor}
	now, nowErr := ParseUTC(in.Now)
	to, err := ParseUTC(gap.To)
	if err != nil {
		to, err = ParseUTC(gap.RecordedAt)
	}
	// a gap nothing dates is not taken for a recent one
	if err != nil || nowErr != nil || (!force && now.Sub(to) > GapFillMaxAgeDays*24*time.Hour) {
		return GapFill{}, GapSkipTooOld
	}
	if !in.Passed[GapSource{Connector: gap.Connector, Account: gap.Account}] {
		return GapFill{}, GapSkipAccountFailed
	}
	from, err := ParseUTC(gap.From)
	if err != nil {
		from, fill.AssumedStart = to.AddDate(0, 0, -GapUnknownStartDays), true
	}
	if gap.Reason == GapUIDValidityReset {
		from, to = from.Add(-GapClockMargin), to.Add(GapClockMargin)
	}
	if undatedMail(gap) && !fill.AssumedStart {
		from, fill.AssumedStart = from.AddDate(0, 0, -GapUnknownStartDays), true // the mail can be older than the pass
	}
	fill.From, fill.To = ToUTCISO(from), ToUTCISO(to)
	return fill, ""
}

// GapFillStateOf is the fill state a recorded gap shows in `collection state` and `welcome`, from the ledger and the
// connector catalog alone: "no_reader" when its connector cannot read gaps back, "given_up" when its attempts reached
// the limit, "too_old" when it ended longer ago than GapFillMaxAgeDays (by hand only), otherwise "pending". now is the
// instant of the read, an unreadable one counts as too old, as in the planner.
func GapFillStateOf(candidate GapCandidate, now string) string {
	if !gapConnectorReadsBack(candidate.Gap.Connector) {
		return GapStateNoReader
	}
	if candidate.Attempts >= GapFillMaxAttempts || candidate.Gap.FillGivenUpAt != "" {
		return GapStateGivenUp
	}
	at, err := ParseUTC(now)
	to, terr := ParseUTC(candidate.Gap.To)
	if terr != nil {
		to, terr = ParseUTC(candidate.Gap.RecordedAt)
	}
	if err != nil || terr != nil || at.Sub(to) > GapFillMaxAgeDays*24*time.Hour {
		return GapStateTooOld
	}
	return GapStatePending
}

// gapConnectorReadsBack says whether the connector of a gap can read its gaps back, by its descriptor: a connector
// the catalog does not know cannot.
func gapConnectorReadsBack(connector string) bool {
	descriptor, known := ConnectorDescriptorOf(connector)
	return known && descriptor.ReadBack
}

// The fill states of a recorded gap as `collection state` shows them. no_reader comes from the catalog, and
// account_failed is decided by a run, which has the passes: it is in the report of that run, not in the ledger.
const (
	GapStatePending  = "pending"
	GapStateTooOld   = "too_old"
	GapStateGivenUp  = "given_up"
	GapStateNoReader = GapSkipNoReader
)
