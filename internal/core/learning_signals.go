package core

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

var LearningFamilies = []string{"confiance", "fiche", "style", "sujet", "dossier", "mandat", "rule"} //nolint:misspell // stored family names, shared with Python

const (
	LearningWindowDays               = 30
	LearningPersonMessageThreshold   = 5
	LearningPersonPreflightThreshold = 3
	LearningTopicPreflightThreshold  = 3
	LearningTopicDayThreshold        = 2
	LearningCaseInactiveDays         = 30
	LearningMandateValidations       = 5
	LearningDefaultCap               = 5
	LearningCooldownDays             = 14
	LearningMaintenanceIntervalDays  = 3
)

var LearningSignalOrder = []string{
	"rule:misfollowed", "rule:correction", "confiance", "rule:ended", "rule:too_many", "fiche", "sujet", "mandat",
	"rule:pointless", "style", "rule:unconfirmed", "dossier", "rule:duplicate", "rule:unused", "rule:to_sort",
}

type LearningSignalTarget struct {
	PersonID      *int64  `json:"person_id,omitempty"`
	Slug          *string `json:"slug,omitempty"`
	Name          *string `json:"name,omitempty"`
	TopicText     *string `json:"topic_text,omitempty"`
	SuggestedSlug *string `json:"suggested_slug,omitempty"`
	CaseID        *int64  `json:"case_id,omitempty"`
	Title         *string `json:"title,omitempty"`
	State         *string `json:"state,omitempty"`
	ChannelID     *int64  `json:"channel_id,omitempty"`
	TopicID       *int64  `json:"topic_id,omitempty"`
	PersonName    *string `json:"person_name,omitempty"`
	ChannelTitle  *string `json:"channel_title,omitempty"`
	TopicLabel    *string `json:"topic_label,omitempty"`
	RuleID        *int64  `json:"rule_id,omitempty"`
	OtherRuleID   *int64  `json:"other_rule_id,omitempty"`
}

// Counted fields are present even at zero, absent ones are left out.
type LearningSignalMetrics struct {
	Messages      *int     `json:"messages,omitempty"`
	Preflights    *int     `json:"preflights,omitempty"`
	Days          *int     `json:"days,omitempty"`
	FactCount     *int     `json:"fact_count,omitempty"`
	AssumedFacts  []string `json:"assumed_facts,omitempty"`
	StyleStatus   *string  `json:"style_status,omitempty"`
	StyleIDs      []int64  `json:"style_ids,omitempty"`
	Deadline      *string  `json:"deadline,omitempty"`
	LateDays      *int     `json:"late_days,omitempty"`
	InactiveDays  *int     `json:"inactive_days,omitempty"`
	Proposals     *int     `json:"proposals,omitempty"`
	ValidatedAsIs *int     `json:"validated_as_is_count,omitempty"`
	Corrected     *int     `json:"corrected,omitempty"`
	Refused       *int     `json:"refused,omitempty"`
}

type LearningSignalTracking struct {
	State    string  `json:"state"`
	Until    *string `json:"until"`
	Reason   *string `json:"reason"`
	IssuedAt *string `json:"issued_at"`
}

// Tracking is nil when the signal was never tracked.
type LearningSignal struct {
	Key      string                  `json:"key"`
	Family   string                  `json:"family"`
	Score    int                     `json:"score"`
	Title    string                  `json:"title"`
	Reason   string                  `json:"reason"`
	Action   string                  `json:"action"`
	Target   LearningSignalTarget    `json:"target"`
	Metrics  LearningSignalMetrics   `json:"metrics"`
	Tracking *LearningSignalTracking `json:"follow_up_status"`
}

func learningIntPtr(value int) *int          { return &value }
func learningStringPtr(value string) *string { return &value }

func LearningSignalKind(key string) string {
	parts := strings.Split(key, ":")
	if len(parts) > 0 && parts[0] == "rule" {
		if len(parts) >= 2 {
			return parts[0] + ":" + parts[1]
		}
		return parts[0]
	}
	if len(parts) == 0 {
		return ""
	}
	return parts[0]
}

const (
	LearningStateIssued    = "emis"    //nolint:misspell // stored state value, shared with Python
	LearningStatePostponed = "reporte" //nolint:misspell // stored state value, shared with Python
	LearningStateIgnored   = "ignore"
)

func LearningFamilyFromKey(key string) (string, bool) {
	if key == "" || !strings.Contains(key, ":") {
		return "", false
	}
	prefix := strings.TrimSpace(strings.ToLower(strings.SplitN(key, ":", 2)[0]))
	if containsString(LearningFamilies, prefix) {
		return prefix, true
	}
	return "", false
}

func ValidateLearningSignalKey(key string) (string, string, bool) {
	trimmed := strings.TrimSpace(key)
	family, ok := LearningFamilyFromKey(trimmed)
	if !ok {
		return "", "", false
	}
	return trimmed, family, true
}

func ValidateLearningPostponeDays(days int64) bool {
	return days > 0
}

func ValidateLearningCooldownDays(days int64) bool {
	return days >= 0
}

func LearningMandateKey(channelID, personID, topicID *int64) string {
	value := func(id *int64) int64 {
		if id == nil {
			return 0
		}
		return *id
	}
	return fmt.Sprintf("mandat:%d:%d:%d", value(channelID), value(personID), value(topicID))
}

// days is a count of days; the result is UTC ISO.
func LearningUntil(nowISO string, days int) (string, error) {
	now, err := ParseUTC(nowISO)
	if err != nil {
		return "", err
	}
	return ToUTCISO(now.AddDate(0, 0, days)), nil
}

func learningBefore(nowISO string, delta time.Duration) (string, error) {
	now, err := ParseUTC(nowISO)
	if err != nil {
		return "", err
	}
	return ToUTCISO(now.Add(-delta)), nil
}

// An unreadable until-instant never masks.
func LearningSignalMasked(tracking *LearningSignalTracking, nowISO string) bool {
	if tracking == nil {
		return false
	}
	switch tracking.State {
	case "ignore":
		return true
	case "emis", "reporte":
		if tracking.Until == nil || *tracking.Until == "" {
			return false
		}
		until, err := ParseUTC(*tracking.Until)
		if err != nil {
			return false
		}
		now, err := ParseUTC(nowISO)
		if err != nil {
			return false
		}
		return until.After(now)
	default:
		return false
	}
}

type LearningSelection struct {
	Active    []LearningSignal
	Masked    []LearningSignal
	Selection []LearningSignal
	ByFamily  map[string]int
}

// Scores are not compared across families: each family is varied on its own.
func VaryLearningSignals(signals []LearningSignal) []LearningSignal {
	rankByKind := map[string]int{}
	type ranked struct {
		rank   int
		signal LearningSignal
	}
	rankedSignals := make([]ranked, 0, len(signals))
	for _, signal := range signals {
		kind := LearningSignalKind(signal.Key)
		rankedSignals = append(rankedSignals, ranked{rank: rankByKind[kind], signal: signal})
		rankByKind[kind]++
	}
	orderOf := func(kind string) int {
		if idx := indexOfString(LearningSignalOrder, kind); idx >= 0 {
			return idx
		}
		return len(LearningSignalOrder)
	}
	sort.SliceStable(rankedSignals, func(i, j int) bool {
		if rankedSignals[i].rank != rankedSignals[j].rank {
			return rankedSignals[i].rank < rankedSignals[j].rank
		}
		return orderOf(LearningSignalKind(rankedSignals[i].signal.Key)) < orderOf(LearningSignalKind(rankedSignals[j].signal.Key))
	})
	out := make([]LearningSignal, 0, len(rankedSignals))
	for _, entry := range rankedSignals {
		out = append(out, entry.signal)
	}
	return out
}

// A limit of zero or less selects everything.
func SelectLearningSignals(signals []LearningSignal, trackingByKey map[string]LearningSignalTracking, nowISO string, limit int, family string, includeMasked bool) LearningSelection {
	active := []LearningSignal{}
	masked := []LearningSignal{}
	for _, signal := range signals {
		if family != "" && signal.Family != family {
			continue
		}
		item := signal
		if tracking, ok := trackingByKey[signal.Key]; ok {
			copyTracking := tracking
			item.Tracking = &copyTracking
		}
		if LearningSignalMasked(item.Tracking, nowISO) {
			masked = append(masked, item)
		} else {
			active = append(active, item)
		}
	}
	byScore := func(list []LearningSignal) {
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].Score != list[j].Score {
				return list[i].Score > list[j].Score
			}
			if list[i].Family != list[j].Family {
				return list[i].Family < list[j].Family
			}
			return list[i].Key < list[j].Key
		})
	}
	byScore(active)
	byScore(masked)
	byFamily := map[string]int{}
	for _, signal := range active {
		byFamily[signal.Family]++
	}
	base := VaryLearningSignals(active)
	if includeMasked {
		base = append(base, VaryLearningSignals(masked)...)
	}
	selection := base
	if limit > 0 && len(base) > limit {
		selection = base[:limit]
	}
	return LearningSelection{Active: active, Masked: masked, Selection: selection, ByFamily: byFamily}
}

// Never done is due; an unreadable instant is never due.
func LearningMaintenanceDue(lastISO, nowISO string, intervalDays int) bool {
	if lastISO == "" {
		return true
	}
	last, err := ParseUTC(lastISO)
	if err != nil {
		return false
	}
	now, err := ParseUTC(nowISO)
	if err != nil {
		return false
	}
	return !now.Before(last.AddDate(0, 0, intervalDays))
}

type LearningProactiveBlock struct {
	Due                  bool             `json:"due"`
	LastMaintenanceLocal *string          `json:"last_maintenance_local"`
	IntervalDays         int              `json:"interval_days"`
	SignalCount          int              `json:"signal_count"`
	MaskedCount          int              `json:"masked_count"`
	ByFamily             map[string]int   `json:"by_family"`
	Signals              []LearningSignal `json:"signals"`
	Instruction          *string          `json:"instruction"`
	See                  string           `json:"show"`
}

// Signals are presented only when the review is due.
func LearningProactiveBlockFor(selection LearningSelection, lastISO string, lastLocal *string, nowISO string, intervalDays int, tr *Translator) LearningProactiveBlock {
	tr = translatorOrEnglish(tr)
	due := len(selection.Active) > 0 && LearningMaintenanceDue(lastISO, nowISO, intervalDays)
	shown := []LearningSignal{}
	if due {
		shown = append(shown, selection.Selection...)
	}
	var instruction *string
	if due {
		text := tr.AdviseText(tr.M("msg.apprentissage.review_due",
			IntParam("actifs", int64(len(selection.Active))), IntParam("presentes", int64(len(shown))))) //nolint:misspell // message parameter names, shared with Python
		instruction = &text
	}
	byFamily := selection.ByFamily
	if byFamily == nil {
		byFamily = map[string]int{}
	}
	return LearningProactiveBlock{
		Due: due, LastMaintenanceLocal: lastLocal, IntervalDays: intervalDays,
		SignalCount: len(selection.Active), MaskedCount: len(selection.Masked),
		ByFamily: byFamily, Signals: shown, Instruction: instruction,
		See: tr.AdviseText(tr.M("msg.apprentissage.see_signals")),
	}
}

func learningActivitySummary(person LearningPerson, windowDays int, tr *Translator) string {
	parts := []string{}
	if person.Messages != 0 {
		parts = append(parts, tr.T("msg.apprentissage.n_messages", IntParam("n", int64(person.Messages))))
	}
	if person.Preflights != 0 {
		parts = append(parts, tr.T("msg.apprentissage.n_preflights", IntParam("n", int64(person.Preflights))))
	}
	activity := strings.Join(parts, tr.T("msg.apprentissage.and"))
	if activity == "" {
		activity = tr.T("msg.apprentissage.active")
	}
	return tr.T("msg.apprentissage.activity_over",
		StringParam("activite", activity), IntParam("jours", int64(windowDays))) //nolint:misspell // message parameter names, shared with Python
}
