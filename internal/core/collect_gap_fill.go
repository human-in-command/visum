package core

import (
	"cmp"
	"slices"
	"time"
)

const (
	GapUnknownStartDays = 7  // days before its end, for a gap whose start nobody knows
	GapFillMaxAgeDays   = 14 // days; a gap that ended longer ago waits for a hand fill, as waking on it is noise
	GapFillPerRun       = 3
	GapFillBudgetSec    = 60 // seconds for all the fills of one run
	GapFillMaxAttempts  = 3  // failed attempts after which a gap is given up
)

// Widens both ends of a renumbered folder's window: the server's dates can lie just before the start,
// and a mail read again is the same mail.
const GapClockMargin = time.Hour

// Stable codes shown to the agent: never rename one.
const (
	GapSkipNoReader      = "no_reader"
	GapSkipTooOld        = "too_old"
	GapSkipGivenUp       = "given_up"
	GapSkipAccountFailed = "account_failed"
	GapSkipBudget        = "budget"
)

var gapSkipReasons = []string{GapSkipNoReader, GapSkipTooOld, GapSkipGivenUp, GapSkipAccountFailed, GapSkipBudget}

// Account is "" for a connector without accounts.
type GapSource struct {
	Connector string
	Account   string
}

type GapReaders struct {
	Chats   bool
	Folders bool
}

type GapCandidate struct {
	Gap      RecordedGap
	Attempts int
	Cursor   string // "" from the start
}

type GapFillInput struct {
	Now    string // UTC ISO
	Gaps   []GapCandidate
	Read   map[string]GapReaders // by connector name; a connector absent reads nothing back
	Passed map[GapSource]bool
}

type GapFill struct {
	Gap          RecordedGap
	Chat         bool
	From         string // UTC ISO
	To           string // UTC ISO
	AssumedStart bool   // nobody knew the start: From is GapUnknownStartDays before To
	Cursor       string
}

type GapLeftOut struct {
	Gap    RecordedGap
	Reason string
}

// Seconds are shared by the fills; a gap cut by the budget keeps a cursor for the next run.
type GapFillPlan struct {
	Fills     []GapFill
	LeftOut   []GapLeftOut
	BudgetSec int
}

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

func gapFillOf(candidate GapCandidate, in GapFillInput) (GapFill, string) {
	return GapFillOfGap(candidate, in, false)
}

// force, a fill asked by hand, goes past the age limit and the give-up only: a gap with no reader or a failed
// account still has no fill.
func GapFillOfGap(candidate GapCandidate, in GapFillInput, force bool) (GapFill, string) {
	gap := candidate.Gap
	if !force && candidate.Attempts >= GapFillMaxAttempts {
		return GapFill{}, GapSkipGivenUp
	}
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
		from, fill.AssumedStart = from.AddDate(0, 0, -GapUnknownStartDays), true
	}
	fill.From, fill.To = ToUTCISO(from), ToUTCISO(to)
	return fill, ""
}

// now is the instant of the read; an unreadable one counts as too old, as in the planner.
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

func gapConnectorReadsBack(connector string) bool {
	descriptor, known := ConnectorDescriptorOf(connector)
	return known && descriptor.ReadBack
}

const (
	GapStatePending  = "pending"
	GapStateTooOld   = "too_old"
	GapStateGivenUp  = "given_up"
	GapStateNoReader = GapSkipNoReader
)
