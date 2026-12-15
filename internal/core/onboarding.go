// Onboarding state derived from measured fill (ported from `assistant/noyau/mise_en_service.py`,
// visum#342), pure: a source is in onboarding while it is fresh — commissioned within the window of
// the injected now — and measured commissioning work remains on it. Nothing is stored; counts and
// dates only, no clock, no heuristic.

package core

import (
	"strings"
	"time"
)

// OnboardingWindowDays is the commissioning nudge window; permanent debt stays on its own surfaces.
const OnboardingWindowDays = 30

// OnboardingState is the state name of an onboarding block.
const OnboardingState = "en_mise_en_service" //nolint:misspell // internal state name, shared with Python

// OnboardingSource is one measured source: its account and connector, when it was commissioned, and
// what remains to do on it.
type OnboardingSource struct {
	Account         string
	Connector       string
	CommissionedAt  string // local ISO, as the read service renders it
	Passes          int
	Messages        int
	InitialHistory  int
	People          int
	PeopleToQualify int
	GroupsToDecide  int
	AgeDays         int
}

// OnboardingBlock is the onboarding block, or nothing when nothing is pending (zero noise).
type OnboardingBlock struct {
	State   string
	Virgin  bool
	Sources []OnboardingSource
	Lines   []string
}

// SystemFromLabel is the base system of a pass label: the Teams/Notes passes are labelled
// `systeme:teams`, every other pass carries the bare system name. The second answer is false when
// the label is empty. //nolint:misspell // internal label word, shared with Python
func SystemFromLabel(label string) (string, bool) {
	base := strings.SplitN(label, ":", 2)[0]
	if base == "" {
		return "", false
	}
	return base, true
}

// OnboardingAgeDays is whole days from the commissioning instant to now (injected); false when
// unmeasured. A commissioning in the future reads as a negative age, which is fresh.
func OnboardingAgeDays(commissionedAt string, now time.Time) (int, bool) {
	if commissionedAt == "" {
		return 0, false
	}
	start, err := ParseUTC(commissionedAt)
	if err != nil {
		return 0, false
	}
	delta := now.UTC().Sub(start)
	days := int(delta.Hours() / 24)
	if delta < 0 && delta%(24*time.Hour) != 0 {
		days-- // Python timedelta.days floors toward negative infinity
	}
	return days, true
}

// SourceInOnboarding reports whether this measured source is freshly commissioned and commissioning
// work remains on it.
func SourceInOnboarding(source OnboardingSource, now time.Time, windowDays int) bool {
	age, ok := OnboardingAgeDays(source.CommissionedAt, now)
	if !ok || age > windowDays {
		return false
	}
	if source.Passes == 0 {
		return true // configured, but no collection pass has run yet
	}
	return source.PeopleToQualify > 0 || source.GroupsToDecide > 0
}

// onboardingSourceLines renders the header and steps of one pending source.
func onboardingSourceLines(tr *Translator, source OnboardingSource) []string {
	le := ""
	if len(source.CommissionedAt) >= 10 {
		le = source.CommissionedAt[:10]
	} else {
		le = source.CommissionedAt
	}
	age := source.AgeDays
	if age < 0 {
		age = 0
	}
	if source.Passes == 0 {
		return []string{tr.T("msg.mise_en_service.entete_sans_collecte", //nolint:misspell // message parameter names, shared with Python
			StringParam("compte", source.Account), StringParam("connecteur", source.Connector),
			StringParam("le", le), IntParam("age", int64(age)))}
	}
	lines := []string{tr.T("msg.mise_en_service.entete", //nolint:misspell // message parameter names, shared with Python
		StringParam("compte", source.Account), StringParam("connecteur", source.Connector),
		StringParam("le", le), IntParam("age", int64(age)),
		IntParam("messages", int64(source.Messages)), IntParam("historique", int64(source.InitialHistory)))}
	if source.Messages > 0 {
		lines = append(lines, tr.T("msg.mise_en_service.etape_historique", StringParam("prog", tr.Prog))) //nolint:misspell // message parameter names, shared with Python
	}
	if source.PeopleToQualify > 0 {
		lines = append(lines, tr.T("msg.mise_en_service.etape_qualifier", //nolint:misspell // message parameter names, shared with Python
			StringParam("prog", tr.Prog), IntParam("n", int64(source.PeopleToQualify))))
	}
	if source.GroupsToDecide > 0 {
		lines = append(lines, tr.T("msg.mise_en_service.etape_groupes", //nolint:misspell // message parameter names, shared with Python
			StringParam("prog", tr.Prog), IntParam("n", int64(source.GroupsToDecide))))
	}
	return lines
}

// EvaluateOnboarding is the onboarding block from measured sources, or nil when nothing is pending.
// virginAt is the measured creation date of a database where nothing was ever collected, else "".
func EvaluateOnboarding(tr *Translator, sources []OnboardingSource, now time.Time, virginAt string, windowDays int) *OnboardingBlock {
	pending := []OnboardingSource{}
	for _, source := range sources {
		if SourceInOnboarding(source, now, windowDays) {
			age, _ := OnboardingAgeDays(source.CommissionedAt, now)
			if age < 0 {
				age = 0
			}
			source.AgeDays = age
			pending = append(pending, source)
		}
	}
	virgin := false
	if len(pending) == 0 && virginAt != "" {
		if age, ok := OnboardingAgeDays(virginAt, now); ok && age <= windowDays {
			virgin = true
		}
	}
	if len(pending) == 0 && !virgin {
		return nil
	}
	lines := []string{}
	for _, source := range pending {
		lines = append(lines, onboardingSourceLines(tr, source)...)
	}
	if virgin {
		lines = []string{
			tr.T("msg.mise_en_service.vierge_entete"),                              //nolint:misspell // message key, shared with Python
			tr.T("msg.mise_en_service.vierge_etape", StringParam("prog", tr.Prog)), //nolint:misspell // message parameter names, shared with Python
		}
	}
	return &OnboardingBlock{State: OnboardingState, Virgin: virgin, Sources: pending, Lines: lines}
}
