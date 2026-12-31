package core

import (
	"strings"
	"time"
)

const OnboardingWindowDays = 30

const OnboardingState = "en_mise_en_service" //nolint:misspell // internal state name, shared with Python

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

// Nil when nothing is pending.
type OnboardingBlock struct {
	State   string
	Virgin  bool
	Sources []OnboardingSource
	Lines   []string
}

// The second answer is false when the label is empty. //nolint:misspell // internal label word, shared with Python
func SystemFromLabel(label string) (string, bool) {
	base := strings.SplitN(label, ":", 2)[0]
	if base == "" {
		return "", false
	}
	return base, true
}

// Whole days; false when unmeasured. A future commissioning reads as a negative age, which is fresh.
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

func SourceInOnboarding(source OnboardingSource, now time.Time, windowDays int) bool {
	age, ok := OnboardingAgeDays(source.CommissionedAt, now)
	if !ok || age > windowDays {
		return false
	}
	if source.Passes == 0 {
		return true
	}
	return source.PeopleToQualify > 0 || source.GroupsToDecide > 0
}

func onboardingHeaderLine(tr *Translator, source OnboardingSource) string {
	le := source.CommissionedAt
	if len(le) >= 10 {
		le = le[:10]
	}
	age := source.AgeDays
	if age < 0 {
		age = 0
	}
	if source.Passes == 0 {
		return tr.T("msg.mise_en_service.entete_sans_collecte", //nolint:misspell // message parameter names, shared with Python
			StringParam("compte", source.Account), StringParam("connecteur", source.Connector),
			StringParam("le", le), IntParam("age", int64(age)))
	}
	return tr.T("msg.mise_en_service.entete", //nolint:misspell // message parameter names, shared with Python
		StringParam("compte", source.Account), StringParam("connecteur", source.Connector),
		StringParam("le", le), IntParam("age", int64(age)),
		IntParam("messages", int64(source.Messages)), IntParam("historique", int64(source.InitialHistory)))
}

func onboardingStepLines(tr *Translator, pending []OnboardingSource) []string {
	var historyAccounts, qualifyAccounts, groupAccounts []string
	peopleTotal, groupsTotal := 0, 0
	for _, source := range pending {
		if source.Passes == 0 {
			continue
		}
		if source.Messages > 0 {
			historyAccounts = append(historyAccounts, source.Account)
		}
		if source.PeopleToQualify > 0 {
			qualifyAccounts = append(qualifyAccounts, source.Account)
			peopleTotal += source.PeopleToQualify
		}
		if source.GroupsToDecide > 0 {
			groupAccounts = append(groupAccounts, source.Account)
			groupsTotal += source.GroupsToDecide
		}
	}
	lines := []string{}
	if len(historyAccounts) > 0 {
		lines = append(lines, tr.T("msg.mise_en_service.etape_historique", //nolint:misspell // message parameter names, shared with Python
			StringParam("prog", tr.Prog), StringParam("comptes", strings.Join(historyAccounts, ", ")))) //nolint:misspell // message parameter names, shared with Python
	}
	if peopleTotal > 0 {
		lines = append(lines, tr.T("msg.mise_en_service.etape_qualifier", //nolint:misspell // message parameter names, shared with Python
			StringParam("prog", tr.Prog), IntParam("n", int64(peopleTotal)),
			StringParam("comptes", strings.Join(qualifyAccounts, ", ")))) //nolint:misspell // message parameter names, shared with Python
	}
	if groupsTotal > 0 {
		lines = append(lines, tr.T("msg.mise_en_service.etape_groupes", //nolint:misspell // message parameter names, shared with Python
			StringParam("prog", tr.Prog), IntParam("n", int64(groupsTotal)),
			StringParam("comptes", strings.Join(groupAccounts, ", ")))) //nolint:misspell // message parameter names, shared with Python
	}
	return lines
}

// Nil when nothing is pending. virginAt is the creation date of a database where nothing was ever collected; "" otherwise.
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
	lines := make([]string, 0, len(pending)+3)
	for _, source := range pending {
		lines = append(lines, onboardingHeaderLine(tr, source))
	}
	lines = append(lines, onboardingStepLines(tr, pending)...)
	if virgin {
		lines = []string{
			tr.T("msg.mise_en_service.vierge_entete"),                              //nolint:misspell // message key, shared with Python
			tr.T("msg.mise_en_service.vierge_etape", StringParam("prog", tr.Prog)), //nolint:misspell // message parameter names, shared with Python
		}
	}
	for i := range lines {
		lines[i] = tr.AdviseText(lines[i])
	}
	return &OnboardingBlock{State: OnboardingState, Virgin: virgin, Sources: pending, Lines: lines}
}
