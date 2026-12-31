// Every reason is a measured fact, never a resemblance.

package core

import (
	"slices"
	"strings"
	"time"
)

const (
	HealthStatusOK       = "ok"
	HealthStatusDegraded = "degraded"

	HealthReasonFailing        = "failing"
	HealthReasonStale          = "stale"
	HealthReasonNeverCollected = "never_collected"
	HealthReasonTokenInvalid   = "token_invalid"
)

const (
	HealthTokenValid   = "valid"
	HealthTokenInvalid = "invalid"
	HealthTokenUnknown = "unknown" // not readable offline
)

// LastGoodAt is the end of the latest pass that did not fail; "" when none is in reach.
type HealthStream struct {
	Label      string
	Statuses   []string
	LastGoodAt string
}

// TokenValid is nil when the state is not readable offline.
type HealthAccountInput struct {
	Account    string
	Provider   string
	Streams    []HealthStream
	TokenValid *bool
	// nil for the connectors with no authserv-id to name.
	AuthServIDSet *bool
	// What is off is not collected, so it is neither stale nor failed.
	Parts AccountParts
}

type AccountHealth struct {
	Account             string
	Provider            string
	Status              string
	Reasons             []string
	LastGoodAt          string
	AgeMinutes          *int64
	ThresholdMinutes    int
	ConsecutiveFailures int64
	ErrorCode           string
	Token               string
	Fix                 string
	AuthServIDSet       *bool
}

func (a AccountHealth) Degraded() bool { return a.Status == HealthStatusDegraded }

type HealthReport struct {
	Accounts      []AccountHealth
	SignalRefused bool
	Degraded      bool
}

func PassStreamKind(label string) string {
	if IsPassLabel(label) {
		return PassKindChats
	}
	return PassKindComplete
}

func IsPassLabel(name string) bool { return strings.HasSuffix(name, teamsLabelSuffix) }

func HasGoodChatPass(provider string, streams []HealthStream) bool {
	return slices.ContainsFunc(streams, func(s HealthStream) bool {
		return s.Label == provider+teamsLabelSuffix && s.LastGoodAt != ""
	})
}

func StreamFailures(s HealthStream) int64 {
	return int64(HealthFailureCount(PassStreamKind(s.Label), s.Statuses))
}

// A failing stream between two healthy ones is not hidden by them.
func MaxStreamFailures(streams []HealthStream) int64 {
	var worst int64
	for _, s := range streams {
		worst = max(worst, StreamFailures(s))
	}
	return worst
}

// staleMinutes is the freshness limit in minutes; zero or less turns freshness off.
// Freshness is judged at every hour: the working window only drives the wake-ups.
func EvaluateAccountHealth(in HealthAccountInput, now time.Time, staleMinutes int) AccountHealth {
	out := AccountHealth{Account: in.Account, Provider: in.Provider, Reasons: []string{}, ThresholdMinutes: staleMinutes,
		Token: HealthTokenUnknown, AuthServIDSet: in.AuthServIDSet}
	if !in.Parts.Allows(PartChat, LevelRead) {
		in.Streams = slices.DeleteFunc(slices.Clone(in.Streams), func(s HealthStream) bool { return IsPassLabel(s.Label) })
	}
	for _, s := range in.Streams {
		if n := StreamFailures(s); n > out.ConsecutiveFailures {
			out.ConsecutiveFailures = n
			if len(s.Statuses) > 0 {
				out.ErrorCode = PassErrorCode(s.Statuses[0])
			}
		}
	}
	if out.ConsecutiveFailures >= healthFailureThreshold {
		out.Reasons = append(out.Reasons, HealthReasonFailing)
	}
	if in.TokenValid != nil {
		out.Token = HealthTokenValid
		if !*in.TokenValid {
			out.Token = HealthTokenInvalid
			out.Reasons = append(out.Reasons, HealthReasonTokenInvalid)
			if out.ErrorCode == "" {
				out.ErrorCode = CodeAuthRequired
			}
		}
	}
	streams := freshnessStreams(in.Provider, in.Streams, in.Parts)
	out.LastGoodAt = freshnessEnd(streams)
	if !collectsNothing(in.Provider, in.Parts) {
		out.Reasons = append(out.Reasons, freshnessReasons(&out, out.LastGoodAt, now, staleMinutes)...)
	}
	out.Status = HealthStatusOK
	if len(out.Reasons) > 0 {
		out.Status = HealthStatusDegraded
		out.Fix = healthAccountFix(out, streams)
	}
	return out
}

// Never judged stale or never collected, but its failed passes and its token still are.
func collectsNothing(provider string, parts AccountParts) bool {
	desc, known := ConnectorDescriptorOf(provider)
	if !known {
		return false
	}
	reads := (desc.Mails && parts.Allows(PartMail, LevelRead)) ||
		(desc.Agendas && parts.Allows(PartCalendar, LevelRead)) ||
		(desc.Chats && parts.Allows(PartChat, LevelRead))
	return desc.State == StateDemo || !reads
}

// A pass the connector does not read is left out, so an empty pass that always succeeds never makes the account fresh.
// A connector the catalogue does not know is judged on every stream.
func freshnessStreams(provider string, streams []HealthStream, parts AccountParts) []HealthStream {
	desc, known := ConnectorDescriptorOf(provider)
	if !known {
		return streams
	}
	var labels []string
	if (desc.Mails && parts.Allows(PartMail, LevelRead)) || (desc.Agendas && parts.Allows(PartCalendar, LevelRead)) {
		labels = append(labels, provider)
	}
	if desc.Chats && parts.Allows(PartChat, LevelRead) {
		labels = append(labels, provider+teamsLabelSuffix)
	}
	out := make([]HealthStream, 0, len(labels))
	for _, label := range labels {
		read := HealthStream{Label: label}
		for _, s := range streams {
			if s.Label == label {
				read = s
			}
		}
		out = append(out, read)
	}
	return out
}

// "" when there is no stream, or one of them has no good pass in reach.
func freshnessEnd(streams []HealthStream) string {
	var oldest time.Time
	end := ""
	for i, s := range streams {
		if s.LastGoodAt == "" {
			return ""
		}
		at, err := ParseUTC(s.LastGoodAt)
		if err != nil {
			return s.LastGoodAt
		}
		if i == 0 || at.Before(oldest) {
			oldest, end = at, s.LastGoodAt
		}
	}
	return end
}

func freshnessReasons(out *AccountHealth, lastGoodAt string, now time.Time, staleMinutes int) []string {
	if lastGoodAt == "" {
		return []string{HealthReasonNeverCollected}
	}
	finished, err := ParseUTC(lastGoodAt)
	if err != nil {
		return nil
	}
	age := max(int64(now.Sub(finished).Minutes()), 0)
	out.AgeMinutes = &age
	if staleMinutes > 0 && age > int64(staleMinutes) {
		return []string{HealthReasonStale}
	}
	return nil
}

func lateStream(streams []HealthStream) HealthStream {
	var late HealthStream
	for i, s := range streams {
		if s.LastGoodAt == "" {
			return s
		}
		if i == 0 || s.LastGoodAt < late.LastGoodAt {
			late = s
		}
	}
	return late
}

func healthAccountFix(a AccountHealth, streams []HealthStream) string {
	if IsPhoneCode(a.ErrorCode) {
		if entry, known := Lookup(a.ErrorCode); known && entry.Fix != "" {
			return entry.Fix
		}
	}
	command := "visum connection --state"
	if a.Token == HealthTokenInvalid || a.ErrorCode == CodeAuthRequired {
		command = "visum connection"
	} else if a.Token == HealthTokenValid && !slices.Contains(a.Reasons, HealthReasonFailing) && len(streams) > 0 {
		command = "visum collect"
		if IsPassLabel(lateStream(streams).Label) {
			command += " --teams"
		}
	}
	return command + " --account " + a.Account
}

func BuildHealthReport(accounts []AccountHealth, signalRefused bool) HealthReport {
	report := HealthReport{Accounts: accounts, SignalRefused: signalRefused, Degraded: signalRefused}
	for _, a := range accounts {
		if a.Degraded() {
			report.Degraded = true
		}
	}
	return report
}
