// Wake-up paces (ported from `assistant/services_rythme.py`, the pure decision in
// `assistant/noyau/suivi.py` and the rhythm parsing of `assistant/noyau/regles.py`): how often a group
// wakes the agent, at most. A pace is the agent's own choice — no approval. Pure: the current instant
// and the zone are parameters.

package core

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// The bounds of a pace (`RYTHME_MIN`, `RYTHME_MAX`, `RYTHME_JOURS`): at least five minutes between
// wake-ups, at most four hours, and a pace always ends within seven days.
const (
	PaceMinMinutes = 5
	PaceMaxMinutes = 240
	PaceMaxDays    = 7
)

// PaceAxes are the axes a pace can target (`services_rythme.OPTIONS_AXE`).
var PaceAxes = []string{"conversation", "team", "topic", "account"}

// WakePace is one stored wake-up pace (`wake_pace`).
type WakePace struct {
	ID        int64
	Axis      string
	Target    string
	ChannelID *int64
	TopicID   *int64
	AccountID *int64
	Minutes   int
	Reason    string
	By        string
	EndsAt    string // fin_le
	StoppedAt string // arrete_le, "" while the pace stands
}

// FollowRule is the pace read as a follow-up rule, for the shared touch test (`rythme_de` reads a pace
// with `suivi.touche`).
func (p WakePace) FollowRule() FollowRule {
	id := p.ID
	return FollowRule{
		ID: &id, Axis: p.Axis, Target: p.Target,
		ConversationID: p.ChannelID, TopicID: p.TopicID, AccountID: p.AccountID,
	}
}

// PaceIsActive says whether a pace stands at nowISO: not stopped, and not past its end (`actifs`).
func PaceIsActive(pace WakePace, nowISO string) bool {
	return pace.StoppedAt == "" && pace.EndsAt > nowISO
}

// PaceForChannel is the pace in force for a channel (`rythme_de`): the most specific one that targets
// it, the latest at equal axis; nil when none does. Only active paces count (the caller filters with
// PaceIsActive, or hands in the active set as the Python store does).
func PaceForChannel(paces []WakePace, m FollowMessageFeatures) *WakePace {
	var best *WakePace
	bestRank := len(FollowAxes)
	for i := range paces {
		pace := paces[i]
		if !FollowRuleTouches(pace.FollowRule(), m) {
			continue
		}
		rank := indexOfString(FollowAxes, pace.Axis)
		if rank < 0 {
			rank = len(FollowAxes)
		}
		if best == nil || rank < bestRank || (rank == bestRank && pace.ID > best.ID) {
			best = &paces[i]
			bestRank = rank
		}
	}
	return best
}

var paceMinutesPattern = regexp.MustCompile(`^(?:(\d{1,2})h(\d{2})?|(\d{1,3})\s*m(?:in)?)$`)

// ParsePaceMinutes reads a shortest time between wake-ups (`minutes_rythme`): "2h", "90m", "1h30",
// "45min". An unreadable text, or minutes outside the bounds, is refused.
func ParsePaceMinutes(text string) (int, error) {
	cleaned := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(text)), " ", "")
	match := paceMinutesPattern.FindStringSubmatch(cleaned)
	minutes := 0
	if match != nil {
		if match[3] != "" {
			minutes = atoiSmall(match[3])
		} else {
			minutes = atoiSmall(match[1])*60 + atoiSmall(match[2])
		}
	}
	if minutes < PaceMinMinutes || minutes > PaceMaxMinutes {
		return 0, fmt.Errorf("pace minutes must be unreadable or outside %d minutes to %d hours", PaceMinMinutes, PaceMaxMinutes/60)
	}
	return minutes, nil
}

func atoiSmall(text string) int {
	value := 0
	for _, r := range text {
		value = value*10 + int(r-'0')
	}
	return value
}

var paceHourPattern = regexp.MustCompile(`^(\d{1,2})(?::(\d{2})|h(\d{2})?)$`)
var paceDatePattern = regexp.MustCompile(`^\d{4}-?\d{2}-?\d{2}$`)

// PaceEnd is the end of a pace in UTC ISO (`fin_rythme`): no text ends at the end of the local day; a
// date alone runs to the end of that day; an hour alone is the next such hour ahead; anything else is
// the instant given. A date past the seven-day limit is brought back to it. An unreadable, past or
// too-far end is refused.
func PaceEnd(text, nowISO string, loc *time.Location) (string, error) {
	now, err := ParseUTC(nowISO)
	if err != nil {
		return "", fmt.Errorf("read the current instant for the pace end: %w", err)
	}
	zone := locOrLocal(loc)
	limit := now.AddDate(0, 0, PaceMaxDays)
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		trimmed = LocalDay(now, zone)
	}
	if hourMatch := paceHourPattern.FindStringSubmatch(strings.ToLower(trimmed)); hourMatch != nil {
		hour := atoiSmall(hourMatch[1])
		minuteText := hourMatch[2]
		if minuteText == "" {
			minuteText = hourMatch[3]
		}
		minute := atoiSmall(minuteText)
		local := now.In(zone)
		end := dateFirstOccurrence(local.Year(), local.Month(), local.Day(), hour, minute, 0, 0, zone)
		if !end.After(now) {
			next := local.AddDate(0, 0, 1)
			end = dateFirstOccurrence(next.Year(), next.Month(), next.Day(), hour, minute, 0, 0, zone)
		}
		return ToUTCISO(end), nil
	}
	candidate := trimmed
	if len(candidate) == 8 && paceDatePattern.MatchString(candidate) {
		candidate = candidate[:4] + "-" + candidate[4:6] + "-" + candidate[6:]
	}
	start, err := ParseHuman(candidate, zone)
	if err != nil {
		return "", fmt.Errorf("pace end must be within %d days", PaceMaxDays)
	}
	end := start
	if paceDatePattern.MatchString(trimmed) {
		localStart := start.In(zone)
		nextDay := time.Date(localStart.Year(), localStart.Month(), localStart.Day(), 0, 0, 0, 0, zone).AddDate(0, 0, 1)
		end = dateFirstOccurrence(nextDay.Year(), nextDay.Month(), nextDay.Day(), 0, 0, 0, 0, zone)
		if !start.After(limit) && end.After(limit) {
			end = limit
		}
	}
	if !now.Before(end) || end.After(limit) {
		return "", fmt.Errorf("pace end must be within %d days", PaceMaxDays)
	}
	return ToUTCISO(end), nil
}

// SelectPaceAxis checks that exactly one pace target flag was given (`_cible`) and returns its
// internal axis name and trimmed value.
func SelectPaceAxis(conversation, team, topic, account string) (string, string, bool) {
	candidates := []struct {
		axis  string
		value string
	}{
		{"conversation", conversation},
		{"team", team},
		{"topic", topic},
		{"account", account},
	}
	var chosenAxis, chosenVal string
	count := 0
	for _, c := range candidates {
		if c.value != "" {
			chosenAxis = c.axis
			chosenVal = strings.TrimSpace(c.value)
			count++
		}
	}
	if count != 1 {
		return "", "", false
	}
	return chosenAxis, chosenVal, true
}

// NormalizePaceReason collapses whitespace in a pace reason and reports whether it is non-empty.
func NormalizePaceReason(reason string) (string, bool) {
	cleaned := strings.Join(strings.Fields(reason), " ")
	return cleaned, cleaned != ""
}

// ValidatePaceStopChoice checks that `wakeup pace stop` received either an id or --all, never both
// or neither.
func ValidatePaceStopChoice(id *int64, all bool) bool {
	return (id == nil) != !all
}

// SignalsMentions reports whether a connector flags owner mentions on group messages
// (`registre.signale_mentions`). The catalog says which (only `m365` today).
func SignalsMentions(system string) bool {
	descriptor, _ := ConnectorDescriptorOf(system)
	return descriptor.Mentions
}

// CountBlindGroups counts how many touched groups use a connector that cannot signal mentions.
func CountBlindGroups(systems []string) int {
	blind := 0
	for _, sys := range systems {
		if !SignalsMentions(sys) {
			blind++
		}
	}
	return blind
}
