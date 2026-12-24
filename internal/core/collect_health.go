// The collection verdict of one account (`visum health`, and the same block in `welcome` and `state`): the age of its last
// good pass against the freshness limit, its failed passes in a row, the state of its token or session. Pure: the caller
// reads the passes, the vault and the clock. Nothing here is told by resemblance: every reason is a measured fact.

package core

import (
	"slices"
	"strings"
	"time"
)

// The verdict of one account, and the stable codes of what degrades it.
const (
	HealthStatusOK       = "ok"
	HealthStatusDegraded = "degraded"

	HealthReasonFailing        = "failing"         // passes fail in a row
	HealthReasonStale          = "stale"           // the last good pass is older than the limit
	HealthReasonNeverCollected = "never_collected" // no good pass at all
	HealthReasonTokenInvalid   = "token_invalid"   // the token or session cannot be used
)

// The state of the token or session of an account, as health tells it.
const (
	HealthTokenValid   = "valid"
	HealthTokenInvalid = "invalid"
	HealthTokenUnknown = "unknown" // not readable offline
)

// HealthStream is the recent passes of one connector label of an account, newest first, as their stored error texts.
// LastGoodAt is the end of the latest pass of that label that did not fail, "" when none is in reach.
type HealthStream struct {
	Label      string
	Statuses   []string
	LastGoodAt string
}

// HealthAccountInput is what the verdict of one account is decided from. TokenValid is nil when the state is not
// readable offline.
type HealthAccountInput struct {
	Account    string
	Provider   string
	Streams    []HealthStream
	TokenValid *bool
	// AuthServIDSet tells whether an IMAP account names the authserv-id of its provider (visum#870); nil for the
	// other connectors, which have none to name.
	AuthServIDSet *bool
	// Parts are the levels chosen for the account: what is off is not collected, so neither stale nor failed.
	Parts AccountParts
}

// AccountHealth is the verdict of one account.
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
	AuthServIDSet       *bool // see HealthAccountInput.AuthServIDSet
}

// Degraded says that the account needs attention.
func (a AccountHealth) Degraded() bool { return a.Status == HealthStatusDegraded }

// HealthReport is the verdict of every account, with the state of the wake-up signal (not tied to an account).
type HealthReport struct {
	Accounts      []AccountHealth
	SignalRefused bool
	Degraded      bool
}

// PassStreamKind is the pass kind a stored connector label stands for: ":teams" is a chat pass, the bare label a complete one.
func PassStreamKind(label string) string {
	if IsPassLabel(label) {
		return PassKindChats
	}
	return PassKindComplete
}

// IsPassLabel says that a stored name is the label of a chat pass ("m365:teams"), not a connector.
func IsPassLabel(name string) bool { return strings.HasSuffix(name, teamsLabelSuffix) }

// StreamFailures counts the failed passes in a row of one stream, with the threshold health applies to its kind.
func StreamFailures(s HealthStream) int64 {
	return int64(HealthFailureCount(PassStreamKind(s.Label), s.Statuses))
}

// MaxStreamFailures is the longest run of failed passes in a row among the streams: a failing account between two
// healthy ones is not hidden by them.
func MaxStreamFailures(streams []HealthStream) int64 {
	var worst int64
	for _, s := range streams {
		worst = max(worst, StreamFailures(s))
	}
	return worst
}

// EvaluateAccountHealth decides the verdict of one account. Freshness is judged at every hour: collection runs day and
// night, the working window only drives the wake-ups. staleMinutes <= 0 turns freshness off.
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
	out.LastGoodAt = freshnessEnd(freshnessStreams(in.Provider, in.Streams, in.Parts))
	if !collectsNothing(in.Provider, in.Parts) {
		out.Reasons = append(out.Reasons, freshnessReasons(&out, out.LastGoodAt, now, staleMinutes)...)
	}
	out.Status = HealthStatusOK
	if len(out.Reasons) > 0 {
		out.Status = HealthStatusDegraded
		out.Fix = healthAccountFix(out)
	}
	return out
}

// collectsNothing says that an account has nothing to collect: the demo connector of a trial database, which reads
// no source, or an account whose every collected part is off. It is never judged stale or never collected; its failed
// passes and its token still are.
func collectsNothing(provider string, parts AccountParts) bool {
	desc, known := ConnectorDescriptorOf(provider)
	if !known {
		return false
	}
	reads := desc.Mails && (parts.Allows(PartMail, LevelRead) || parts.Allows(PartCalendar, LevelRead)) ||
		desc.Chats && parts.Allows(PartChat, LevelRead)
	return desc.State == StateDemo || !reads
}

// freshnessStreams are the streams the freshness of an account is judged on: the mail and calendar pass when its
// connector reads mails in it (ConnectorDescriptor.Mails), the chat pass when it reads chats (Chats). The pass of a
// kind its connector does not read is left out, so an empty pass that always succeeds never makes the account fresh.
// A connector the catalogue does not know is judged on every stream it has. A stream with no pass in reach stays as an
// empty stream, which is never collected.
func freshnessStreams(provider string, streams []HealthStream, parts AccountParts) []HealthStream {
	desc, known := ConnectorDescriptorOf(provider)
	if !known {
		return streams
	}
	var labels []string
	if desc.Mails && (parts.Allows(PartMail, LevelRead) || parts.Allows(PartCalendar, LevelRead)) {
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

// freshnessEnd is the end of the least fresh of the streams: an account is only as fresh as its stalest read. "" when
// there is no stream, or one of them has no good pass in reach.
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

// freshnessReasons sets the age of the last good pass on the verdict and tells whether it is too old.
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

// healthAccountFix is the command the owner or the agent runs first for a degraded account. A paired phone that does
// not answer is fixed on the phone: its catalogue fix says what to do there.
func healthAccountFix(a AccountHealth) string {
	if IsPhoneCode(a.ErrorCode) {
		if entry, known := Lookup(a.ErrorCode); known && entry.Fix != "" {
			return entry.Fix
		}
	}
	command := "visum connection --state"
	if a.Token == HealthTokenInvalid || a.ErrorCode == CodeAuthRequired {
		command = "visum connection"
	}
	return command + " --account " + a.Account
}

// BuildHealthReport gathers the verdicts: degraded as soon as one account is, or the wake-up signal is refused.
func BuildHealthReport(accounts []AccountHealth, signalRefused bool) HealthReport {
	report := HealthReport{Accounts: accounts, SignalRefused: signalRefused, Degraded: signalRefused}
	for _, a := range accounts {
		if a.Degraded() {
			report.Degraded = true
		}
	}
	return report
}
