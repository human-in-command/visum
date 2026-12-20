// The pure part of `rule attach` (ported from `cmd_rattacher`, `_fin` and `_rattachement` of
// `assistant/services_rule.py`): merging the axes given over the rule's own, settling moments, end and rank,
// the end date the owner's approval guards, and the one readable line the journal keeps.

//nolint:misspell // the axis names, error codes and message keys are shared with Python, byte for byte
package core

import (
	"fmt"
	"strings"
	"time"
)

// RuleAttachAxisOrder is the order the target options are read in (`OPTIONS_AXE`).
var RuleAttachAxisOrder = []string{"personne", "groupe", "sujet", "discussion", "type_discussion", "compte", "espace"}

// RuleClearable maps what `--clear` empties to its axis, or to `fin_le` (the end) and `rang` (the rank).
var RuleClearable = map[string]string{
	"person": "personne", "group": "groupe", "topic": "sujet", "conversation": "discussion",
	"conversation-type": "type_discussion", "account": "compte", "space": "espace", "case": "dossier",
	"message": "message", "until": "fin_le", "rank": "rang",
}

// RuleClearChoices is the closed list of `--clear` values, in the order Python declares them.
var RuleClearChoices = []string{"person", "group", "topic", "conversation", "conversation-type", "account", "space",
	"case", "message", "until", "rank"}

// RuleAxisColumns is the column of `rule_target` each axis fills (`TOUTES_COLONNES`).
var RuleAxisColumns = map[string]string{
	"discussion": "canal_id", "personne": "personne_id", "groupe": "groupe_id", "sujet": "sujet_id",
	"type_discussion": "canal_type", "compte": "compte_id", "espace": "espace_id", "dossier": "dossier_id",
	"message": "message_id",
}

// RuleAxis is the values of one axis of a rule: row ids, or stored conversation types for `type_discussion`.
type RuleAxis struct {
	Axis  string
	IDs   []int64
	Types []string
}

// RuleAxisNames is the readable names of one axis, under the English name of the axis.
type RuleAxisNames struct {
	Axis  string
	Names []string
}

// RuleAxisOf reads one axis of a target set, empty when the set holds nothing on it.
func RuleAxisOf(set RuleTargetSet, axis string) RuleAxis {
	out := RuleAxis{Axis: axis}
	switch axis {
	case "personne":
		out.IDs = set.Person
	case "groupe":
		out.IDs = set.Group
	case "sujet":
		out.IDs = set.Topic
	case "discussion":
		out.IDs = set.Discussion
	case "type_discussion":
		out.Types = set.ConversationType
	case "compte":
		out.IDs = set.Account
	case "espace":
		out.IDs = set.Space
	case "dossier":
		out.IDs = set.Case
	case "message":
		out.IDs = set.Message
	}
	return out
}

// Len is how many values the axis holds.
func (a RuleAxis) Len() int { return len(a.IDs) + len(a.Types) }

// RuleAxesInOrder lists the filled axes of a set in the given order.
func RuleAxesInOrder(set RuleTargetSet, order []string) []RuleAxis {
	var out []RuleAxis
	for _, axis := range order {
		if a := RuleAxisOf(set, axis); a.Len() > 0 {
			out = append(out, a)
		}
	}
	return out
}

// MergeRuleAxes keeps the axes the rule has but `cleared`, in their order, replaces the axes given and appends the
// new ones (`cibles = {...}; cibles.update(donnees)`): each axis given replaces that axis, the rest stays.
func MergeRuleAxes(current []RuleAxis, cleared map[string]bool, given []RuleAxis) []RuleAxis {
	givenBy := map[string]RuleAxis{}
	for _, a := range given {
		givenBy[a.Axis] = a
	}
	out := []RuleAxis{}
	seen := map[string]bool{}
	for _, a := range current {
		if cleared[a.Axis] {
			continue
		}
		seen[a.Axis] = true
		if g, ok := givenBy[a.Axis]; ok {
			a = g
		}
		out = append(out, a)
	}
	for _, a := range given {
		if !seen[a.Axis] {
			out = append(out, a)
		}
	}
	return out
}

// RuleAttachInput is what `rule attach` settles besides the targets.
type RuleAttachInput struct {
	Rule      StoredRule
	Moments   []string // the moments given, empty when none
	EndText   *string  // `--until`, as typed
	ClearEnd  bool
	Rank      *int64 // `--rank`
	ClearRank bool
	Now       string // UTC ISO
	Loc       *time.Location
}

// RuleAttachPlan is the moments, end and rank the rule ends up with; EndChanged says the end date moves, which is
// what takes the owner's approval on a rule the owner stated.
type RuleAttachPlan struct {
	Moments    []string
	EndsAt     string // "" for no end
	Rank       *int64
	EndChanged bool
}

// PlanRuleAttach settles moments, end and rank in the order Python checks them: a rule left without a moment is
// refused (usage), then the end date is read and must lie ahead.
func PlanRuleAttach(in RuleAttachInput, tr *Translator) (RuleAttachPlan, error) {
	moments := dedupeStrings(in.Moments)
	if len(moments) == 0 {
		moments = dedupeStrings(in.Rule.Moments)
	}
	if len(moments) == 0 {
		return RuleAttachPlan{}, usageError(tr.T("msg.services_rule.moment_required",
			IntParam("id", in.Rule.ID), StringParam("moments", strings.Join(RuleMoments, ", "))))
	}
	ends := in.Rule.EndsAt
	if in.ClearEnd {
		ends = ""
	}
	if in.EndText != nil {
		end, err := RuleEndInstant(*in.EndText, in.Now, in.Loc, tr)
		if err != nil {
			return RuleAttachPlan{}, err
		}
		ends = end
	}
	rank := in.Rule.Rank
	if in.ClearRank {
		rank = nil
	}
	if in.Rank != nil {
		rank = in.Rank
	}
	return RuleAttachPlan{Moments: moments, EndsAt: ends, Rank: rank, EndChanged: ends != in.Rule.EndsAt}, nil
}

// RuleEndInstant is `_fin`: a day runs to the end of that day, local time; any other text is an instant. The
// answer is UTC ISO and must lie after now.
func RuleEndInstant(text, now string, loc *time.Location, tr *Translator) (string, error) {
	trimmed := pythonStrip(text)
	end, err := DeadlineInstant(trimmed, loc)
	if err != nil {
		return "", usageError(tr.T("msg.services_memoire.bad_date", StringParam("texte", trimmed)))
	}
	if dateOnlyPattern.MatchString(trimmed) {
		day, perr := time.ParseInLocation("2006-01-02", trimmed, locOrLocal(loc))
		if perr != nil {
			return "", usageError(tr.T("msg.services_memoire.bad_date", StringParam("texte", trimmed)))
		}
		end = ToUTCISO(time.Date(day.Year(), day.Month(), day.Day()+1, 0, 0, 0, 0, locOrLocal(loc)))
	}
	if end <= now {
		return "", usageError(tr.T("msg.services_rule.end_past", StringParam("texte", text)))
	}
	return end, nil
}

// RuleAttachmentLine is `_rattachement`: where a rule is attached, in one readable line, what the journal keeps.
// endsLocal is the end in local time ("" for none).
func RuleAttachmentLine(moments []string, axes []RuleAxisNames, endsLocal string, rank *int64, toSort bool) string {
	moment := "-"
	if len(moments) > 0 {
		moment = strings.Join(moments, ", ")
	}
	parts := []string{"moments: " + moment}
	for _, a := range axes {
		parts = append(parts, a.Axis+": "+strings.Join(a.Names, ", "))
	}
	if endsLocal != "" {
		parts = append(parts, "until: "+endsLocal)
	}
	if rank != nil {
		parts = append(parts, fmt.Sprintf("rank: %d", *rank))
	}
	if toSort {
		parts = append(parts, "to sort")
	}
	return strings.Join(parts, "; ")
}

func dedupeStrings(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
