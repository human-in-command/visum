package core

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

type LearningPerson struct {
	ID           int64
	Slug         string
	Name         string
	Messages     int
	Preflights   int
	Days         int
	Trust        *string // nil when unqualified
	FactCount    int
	AssumedFacts []string
	StyleStatus  string
	StyleIDs     []int64
}

func learningPersonActive(person LearningPerson, messageThreshold, preflightThreshold int) bool {
	return person.Messages >= messageThreshold || person.Preflights >= preflightThreshold
}

func learningPersonScore(person LearningPerson) int {
	return person.Messages + 3*person.Preflights
}

type learningPersonContext struct {
	activity string
	score    int
	metrics  LearningSignalMetrics
	target   LearningSignalTarget
}

func DetectLearningPeople(people []LearningPerson, windowDays, messageThreshold, preflightThreshold int, tr *Translator) []LearningSignal {
	tr = translatorOrEnglish(tr)
	signals := []LearningSignal{}
	for _, person := range people {
		if !learningPersonActive(person, messageThreshold, preflightThreshold) {
			continue
		}
		found := newLearningPersonContext(person, windowDays, tr)
		if signal, ok := learningTrustSignal(person, found, tr); ok {
			signals = append(signals, signal)
		}
		if signal, ok := learningCardSignal(person, found, tr); ok {
			signals = append(signals, signal)
		}
		if signal, ok := learningStyleSignal(person, found, tr); ok {
			signals = append(signals, signal)
		}
	}
	return signals
}

func newLearningPersonContext(person LearningPerson, windowDays int, tr *Translator) learningPersonContext {
	pid := person.ID
	slug := person.Slug
	name := person.Name
	return learningPersonContext{
		activity: learningActivitySummary(person, windowDays, tr),
		score:    learningPersonScore(person),
		metrics: LearningSignalMetrics{
			Messages: learningIntPtr(person.Messages), Preflights: learningIntPtr(person.Preflights), Days: learningIntPtr(person.Days),
		},
		target: LearningSignalTarget{PersonID: &pid, Slug: &slug, Name: &name},
	}
}

func learningTrustSignal(person LearningPerson, found learningPersonContext, tr *Translator) (LearningSignal, bool) {
	if person.Trust == nil || *person.Trust == "a_qualifier" { //nolint:misspell // stored trust value, shared with Python
		return LearningSignal{
			Key: fmt.Sprintf("confiance:personne:%d", person.ID), Family: "confiance", Score: found.score, //nolint:misspell // stored signal key, shared with Python
			Title:  tr.T("msg.apprentissage.trust_title", StringParam("nom", person.Name)),          //nolint:misspell // message parameter name, shared with Python
			Reason: tr.T("msg.apprentissage.trust_reason", StringParam("activite", found.activity)), //nolint:misspell // message parameter name, shared with Python
			Action: tr.M("msg.apprentissage.trust_action", StringParam("slug", person.Slug)),
			Target: found.target, Metrics: found.metrics,
		}, true
	}
	return LearningSignal{}, false
}

func learningCardSignal(person LearningPerson, found learningPersonContext, tr *Translator) (LearningSignal, bool) {
	assumed := append([]string{}, person.AssumedFacts...)
	switch {
	case person.FactCount == 0:
		factMetrics := found.metrics
		factMetrics.FactCount = learningIntPtr(0)
		factMetrics.AssumedFacts = []string{}
		return LearningSignal{
			Key: fmt.Sprintf("fiche:personne:%d", person.ID), Family: "fiche", Score: found.score, //nolint:misspell // stored signal key, shared with Python
			Title:  tr.T("msg.apprentissage.empty_card_title", StringParam("nom", person.Name)),          //nolint:misspell // message parameter name, shared with Python
			Reason: tr.T("msg.apprentissage.empty_card_reason", StringParam("activite", found.activity)), //nolint:misspell // message parameter name, shared with Python
			Action: tr.M("msg.apprentissage.empty_card_action", StringParam("slug", person.Slug)),
			Target: found.target, Metrics: factMetrics,
		}, true
	case len(assumed) > 0:
		factMetrics := found.metrics
		factMetrics.FactCount = learningIntPtr(person.FactCount)
		factMetrics.AssumedFacts = assumed
		shownFacts := assumed
		if len(shownFacts) > 5 {
			shownFacts = shownFacts[:5]
		}
		return LearningSignal{
			Key: fmt.Sprintf("fiche:personne:%d", person.ID), Family: "fiche", Score: found.score + 10, //nolint:misspell // stored signal key, shared with Python
			Title: tr.T("msg.apprentissage.facts_title", StringParam("nom", person.Name)), //nolint:misspell // message parameter name, shared with Python
			Reason: tr.T("msg.apprentissage.facts_reason",
				StringParam("activite", found.activity), IntParam("n", int64(len(assumed))), //nolint:misspell // message parameter names, shared with Python
				StringParam("attributs", strings.Join(shownFacts, ", "))), //nolint:misspell // message parameter name, shared with Python
			Action: tr.M("msg.apprentissage.facts_action", StringParam("slug", person.Slug)),
			Target: found.target, Metrics: factMetrics,
		}, true
	}
	return LearningSignal{}, false
}

func learningStyleSignal(person LearningPerson, found learningPersonContext, tr *Translator) (LearningSignal, bool) {
	switch person.StyleStatus {
	case StyleStatusProposed:
		styleMetrics := found.metrics
		styleMetrics.StyleStatus = learningStringPtr(person.StyleStatus)
		styleMetrics.StyleIDs = append([]int64{}, person.StyleIDs...)
		idParts := make([]string, 0, len(person.StyleIDs))
		for _, id := range person.StyleIDs {
			idParts = append(idParts, fmt.Sprintf("#%d", id))
		}
		idsText := strings.Join(idParts, ", ")
		if idsText == "" {
			idsText = StyleStatusProposed
		}
		return LearningSignal{
			Key: fmt.Sprintf("style:personne:%d", person.ID), Family: "style", Score: found.score + 5, //nolint:misspell // stored signal key, shared with Python
			Title: tr.T("msg.apprentissage.style_proposed_title", StringParam("nom", person.Name)), //nolint:misspell // message parameter name, shared with Python
			Reason: tr.T("msg.apprentissage.style_proposed_reason",
				StringParam("activite", found.activity), StringParam("ids", idsText)), //nolint:misspell // message parameter names, shared with Python
			Action: tr.M("msg.apprentissage.style_proposed_action"),
			Target: found.target, Metrics: styleMetrics,
		}, true
	case StyleValidationNone:
		styleMetrics := found.metrics
		styleMetrics.StyleStatus = learningStringPtr(person.StyleStatus)
		return LearningSignal{
			Key: fmt.Sprintf("style:personne:%d", person.ID), Family: "style", Score: found.score, //nolint:misspell // stored signal key, shared with Python
			Title:  tr.T("msg.apprentissage.no_style_title", StringParam("nom", person.Name)),          //nolint:misspell // message parameter name, shared with Python
			Reason: tr.T("msg.apprentissage.no_style_reason", StringParam("activite", found.activity)), //nolint:misspell // message parameter name, shared with Python
			Action: tr.M("msg.apprentissage.no_style_action", StringParam("slug", person.Slug)),
			Target: found.target, Metrics: styleMetrics,
		}, true
	}
	return LearningSignal{}, false
}

var learningTechnicalTopicPattern = regexp.MustCompile(`(?i)^\s*(agenda\s*:|calendar:\s*(reply|create|modify|delete|meeting)\s*$)`)

func IsTechnicalTopic(text string) bool {
	trimmed := strings.TrimSpace(text)
	return trimmed == "" || learningTechnicalTopicPattern.MatchString(trimmed)
}

func NormalizeFreeTopic(text string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(text))), " ")
}

func FreeTopicKey(text string) string {
	slug := SlugName(NormalizeFreeTopic(text))
	if slug == "" {
		slug = "inconnu" //nolint:misspell // stored fallback slug, shared with Python
	}
	return "sujet:" + slug //nolint:misspell // stored signal key, shared with Python
}

type LearningFreeTopic struct {
	Text string
	Day  string // "" when the pre-flight carries no day
}

func DetectLearningTopics(items []LearningFreeTopic, knownSlugsOrLabels []string, windowDays, preflightThreshold, dayThreshold int, tr *Translator) []LearningSignal {
	tr = translatorOrEnglish(tr)
	known := map[string]bool{}
	for _, knownSlug := range knownSlugsOrLabels {
		if knownSlug != "" {
			known[SlugName(knownSlug)] = true
		}
	}
	type group struct {
		label string
		count int
		days  map[string]bool
	}
	order := []string{}
	groups := map[string]*group{}
	for _, item := range items {
		raw := strings.TrimSpace(item.Text)
		if IsTechnicalTopic(raw) {
			continue
		}
		key := NormalizeFreeTopic(raw)
		entry, ok := groups[key]
		if !ok {
			entry = &group{label: raw, days: map[string]bool{}}
			groups[key] = entry
			order = append(order, key)
		}
		entry.count++
		if item.Day != "" {
			entry.days[item.Day] = true
		}
	}
	signals := []LearningSignal{}
	for _, key := range order {
		entry := groups[key]
		if entry.count < preflightThreshold || len(entry.days) < dayThreshold {
			continue
		}
		candidateSlug := SlugName(key)
		if known[candidateSlug] {
			continue
		}
		slugForAction := candidateSlug
		if slugForAction == "" {
			slugForAction = "slug"
		}
		label := entry.label
		suggested := candidateSlug
		signals = append(signals, LearningSignal{
			Key: FreeTopicKey(key), Family: "sujet", Score: 5*entry.count + 3*len(entry.days), //nolint:misspell // stored signal family, shared with Python
			Title: tr.T("msg.apprentissage.topic_title", StringParam("libelle", label)), //nolint:misspell // message parameter name, shared with Python
			Reason: tr.T("msg.apprentissage.topic_reason",
				IntParam("n", int64(entry.count)), IntParam("jours", int64(len(entry.days))), //nolint:misspell // message parameter names, shared with Python
				IntParam("fenetre", int64(windowDays))), //nolint:misspell // message parameter name, shared with Python
			Action: tr.M("msg.apprentissage.topic_action", StringParam("slug", slugForAction)),
			Target: LearningSignalTarget{TopicText: &label, SuggestedSlug: &suggested},
			Metrics: LearningSignalMetrics{
				Preflights: learningIntPtr(entry.count), Days: learningIntPtr(len(entry.days)),
			},
		})
	}
	return signals
}

type LearningCase struct {
	ID           int64
	Title        string
	State        string
	Deadline     string // "" when there is none
	LastActivity string // "" when nothing was ever recorded
}

type learningCaseStatus struct {
	overdue  bool
	lateDays int
	inactive bool
	idleDays *int
}

// An unreadable stored instant reads as absent, never as due.
func DetectLearningCases(cases []LearningCase, nowISO string, inactiveDays int, tr *Translator) []LearningSignal {
	tr = translatorOrEnglish(tr)
	now, err := ParseUTC(nowISO)
	if err != nil {
		return []LearningSignal{}
	}
	limit := now.AddDate(0, 0, -inactiveDays)
	signals := []LearningSignal{}
	for _, item := range cases {
		if item.State == CaseStateClosed || item.State == CaseStateAbandoned {
			continue
		}
		status := learningCaseStatusAt(item, now, limit)
		if !status.overdue && !status.inactive {
			continue
		}
		signals = append(signals, learningCaseSignal(item, status, inactiveDays, tr))
	}
	return signals
}

func learningCaseStatusAt(item LearningCase, now, limit time.Time) learningCaseStatus {
	status := learningCaseStatus{}
	if item.Deadline != "" {
		if deadline, perr := ParseUTC(item.Deadline); perr == nil && deadline.Before(now) {
			status.overdue = true
			status.lateDays = max(int(now.Sub(deadline).Seconds()/86400), 1)
		}
	}
	if item.LastActivity == "" {
		status.inactive = true
	} else if activity, perr := ParseUTC(item.LastActivity); perr == nil && !activity.After(limit) {
		status.inactive = true
		days := int(now.Sub(activity).Seconds() / 86400)
		status.idleDays = &days
	}
	return status
}

func learningCaseReasons(item LearningCase, status learningCaseStatus, tr *Translator) []string {
	reasons := []string{}
	if status.overdue {
		deadlineText := item.Deadline
		if len(deadlineText) > 10 {
			deadlineText = deadlineText[:10]
		}
		reasons = append(reasons, tr.T("msg.apprentissage.deadline_passed",
			StringParam("echeance", deadlineText), IntParam("jours", int64(status.lateDays)))) //nolint:misspell // message parameter names, shared with Python
	}
	if status.inactive {
		if status.idleDays != nil {
			reasons = append(reasons, tr.T("msg.apprentissage.inactive_since", IntParam("jours", int64(*status.idleDays)))) //nolint:misspell // message parameter name, shared with Python
		} else {
			reasons = append(reasons, tr.T("msg.apprentissage.no_activity"))
		}
	}
	return reasons
}

func learningCaseScore(status learningCaseStatus, inactiveDays int) int {
	if status.overdue {
		return 60 + minInt(30, status.lateDays)
	}
	inactiveForScore := inactiveDays
	if status.idleDays != nil {
		inactiveForScore = *status.idleDays
	}
	return 25 + minInt(20, inactiveForScore-inactiveDays)
}

func learningCaseSignal(item LearningCase, status learningCaseStatus, inactiveDays int, tr *Translator) LearningSignal {
	stateText := item.State
	if stateText == "" {
		stateText = "ouvert" //nolint:misspell // stored case state, shared with Python
	}
	var deadlinePtr *string
	if item.Deadline != "" {
		deadlinePtr = &item.Deadline
	}
	var statePtr *string
	if item.State != "" {
		statePtr = &item.State
	}
	title := item.Title
	caseID := item.ID
	return LearningSignal{
		Key: fmt.Sprintf("dossier:%d", item.ID), Family: "dossier", Score: learningCaseScore(status, inactiveDays), //nolint:misspell // stored signal key, shared with Python
		Title: tr.T("msg.apprentissage.case_title",
			IntParam("id", item.ID), StringParam("titre", title)), //nolint:misspell // message parameter names, shared with Python
		Reason: tr.T("msg.apprentissage.case_reason",
			StringParam("etat", stateText), StringParam("raisons", strings.Join(learningCaseReasons(item, status, tr), tr.ListSeparator()))), //nolint:misspell // message parameter names, shared with Python
		Action: tr.M("msg.apprentissage.case_action", IntParam("id", item.ID)),
		Target: LearningSignalTarget{CaseID: &caseID, Title: &title, State: statePtr},
		Metrics: LearningSignalMetrics{
			Deadline: deadlinePtr, LateDays: learningIntPtr(status.lateDays), InactiveDays: status.idleDays,
		},
	}
}

type LearningMandateCandidate struct {
	ChannelID     *int64
	ChannelTitle  *string
	PersonID      *int64
	PersonName    *string
	TopicID       *int64
	TopicLabel    *string
	Proposals     int
	ValidatedAsIs int
	// NonCommitting are the as-is approvals whose send declared no commitment: the only ones that suggest (#834).
	NonCommitting  int
	Corrected      int
	Refused        int
	AlreadyCovered bool
}

// Counts only as-is approvals whose send declared no commitment (#834); never a refused candidate.
func DetectLearningMandates(candidates []LearningMandateCandidate, validationThreshold int, tr *Translator) []LearningSignal {
	tr = translatorOrEnglish(tr)
	signals := []LearningSignal{}
	for _, candidate := range candidates {
		if candidate.AlreadyCovered {
			continue
		}
		if candidate.NonCommitting < validationThreshold || candidate.Refused > 0 {
			continue
		}
		if candidate.ChannelID == nil && candidate.PersonID == nil && candidate.TopicID == nil {
			continue
		}
		parts := []string{}
		if candidate.PersonName != nil && *candidate.PersonName != "" {
			parts = append(parts, *candidate.PersonName)
		}
		if candidate.ChannelTitle != nil && *candidate.ChannelTitle != "" {
			parts = append(parts, tr.T("msg.apprentissage.channel_label", StringParam("titre", *candidate.ChannelTitle))) //nolint:misspell // message parameter name, shared with Python
		}
		if candidate.TopicLabel != nil && *candidate.TopicLabel != "" {
			parts = append(parts, tr.T("msg.apprentissage.topic_label", StringParam("libelle", *candidate.TopicLabel))) //nolint:misspell // message parameter name, shared with Python
		}
		label := strings.Join(parts, " / ")
		key := LearningMandateKey(candidate.ChannelID, candidate.PersonID, candidate.TopicID)
		if label == "" {
			label = key
		}
		signals = append(signals, LearningSignal{
			Key: key, Family: "mandat", Score: 4 * candidate.NonCommitting, //nolint:misspell // stored signal family, shared with Python
			Title: tr.T("msg.apprentissage.mandate_title", StringParam("etiquette", label)), //nolint:misspell // message parameter name, shared with Python
			Reason: tr.T("msg.apprentissage.mandate_reason",
				IntParam("validees", int64(candidate.NonCommitting)), IntParam("corrigees", int64(candidate.Corrected))), //nolint:misspell // message parameter names, shared with Python
			Action: tr.M("msg.apprentissage.mandate_action"),
			Target: LearningSignalTarget{
				ChannelID: candidate.ChannelID, PersonID: candidate.PersonID, TopicID: candidate.TopicID,
				PersonName: candidate.PersonName, ChannelTitle: candidate.ChannelTitle, TopicLabel: candidate.TopicLabel,
			},
			Metrics: LearningSignalMetrics{
				Proposals: learningIntPtr(candidate.Proposals), ValidatedAsIs: learningIntPtr(candidate.ValidatedAsIs),
				Corrected: learningIntPtr(candidate.Corrected), Refused: learningIntPtr(candidate.Refused),
			},
		})
	}
	return signals
}
