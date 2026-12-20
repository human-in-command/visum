// The pure guardrails of the rule writes (ported from `_trouver`, `_exiger_en_place`, `cmd_ajouter`,
// `cmd_confirmer` and `cmd_retirer` of `assistant/services_rule.py`): an unknown rule, a rule already
// removed or replaced, an empty text, a past end date, and a rule the owner already stated are refused
// before anything is written.

//nolint:misspell // the error codes and message keys are shared with Python, byte for byte
package core

import "time"

// RuleNotFound is the refusal of a rule id that is not there (exit 5).
func RuleNotFound(id int64, tr *Translator) error {
	return &AppError{
		Code:   "introuvable",
		Reason: tr.T("msg.services_rule.not_found", IntParam("id", id)),
	}
}

// CheckRuleInPlace refuses a rule already removed or replaced (exit 6): nothing about it can change.
func CheckRuleInPlace(rule StoredRule, tr *Translator) error {
	if rule.WithdrawnAt != "" {
		return &AppError{
			Code:   "etat_conflit",
			Reason: tr.T("msg.services_rule.already_removed", IntParam("id", rule.ID)),
		}
	}
	return nil
}

// CheckRuleConfirmable refuses confirming a rule that is gone or that the owner already stated (exit 6).
func CheckRuleConfirmable(rule StoredRule, tr *Translator) error {
	if err := CheckRuleInPlace(rule, tr); err != nil {
		return err
	}
	if RuleRequiresApproval(rule) {
		return &AppError{
			Code:   "etat_conflit",
			Reason: tr.T("msg.services_rule.already_confirmed", IntParam("id", rule.ID)),
		}
	}
	return nil
}

// RuleRemovalReason is the reason the journal keeps for a removal: the one given, else a dash (`raison or "-"`).
func RuleRemovalReason(reason string) string {
	if reason == "" {
		return "-"
	}
	return reason
}

// RuleAddText trims and validates the text of a new rule (`cmd_ajouter`): blank text is refused as usage.
func RuleAddText(raw string, tr *Translator) (string, error) {
	text := pythonStrip(raw)
	if text == "" {
		return "", usageError(tr.T("msg.services_memoire.empty_text"))
	}
	return text, nil
}

// RuleAddInput is the pure input of `rule add` once target references are resolved.
type RuleAddInput struct {
	Text       string
	Moments    []string
	Targets    RuleTargetSet
	EndText    *string
	Rank       *int64
	Quote      *string
	Ticket     *string
	ReplaceIDs []int64
	Existing   []StoredRule
	Now        string
	Loc        *time.Location
}

// RuleAddPlan is what `rule add` decides purely before the approval gate and transaction:
// normalized fields, whether owner approval is required, same-target rules, and exclusions for
// similar-rule search.
type RuleAddPlan struct {
	Text            string
	Moments         []string
	EndsAt          string
	Rank            *int64
	Quote           *string
	Ticket          *string
	ReplaceIDs      []int64
	NeedsApproval   bool
	SameTargets     []StoredRule
	SimilarExcluded map[int64]bool
	Advice          string
}

// PlanRuleAdd checks all pure `rule add` invariants in Python's order (`cmd_ajouter`): text, end
// date, replacements (all-or-nothing), approval requirement, same-target rules, and similarity
// exclusions.
func PlanRuleAdd(in RuleAddInput, tr *Translator) (RuleAddPlan, error) {
	text, err := RuleAddText(in.Text, tr)
	if err != nil {
		return RuleAddPlan{}, err
	}
	moments := dedupeStrings(in.Moments)
	endsAt := ""
	if in.EndText != nil {
		endsAt, err = RuleEndInstant(*in.EndText, in.Now, in.Loc, tr)
		if err != nil {
			return RuleAddPlan{}, err
		}
	}
	var quote *string
	if in.Quote != nil {
		if q := pythonStrip(*in.Quote); q != "" {
			quote = &q
		}
	}
	replaceIDs := dedupeInt64s(in.ReplaceIDs)
	byID := map[int64]StoredRule{}
	for _, r := range in.Existing {
		byID[r.ID] = r
	}
	replaceNeedsApproval, replacedSet, err := checkRuleReplacements(replaceIDs, byID, tr)
	if err != nil {
		return RuleAddPlan{}, err
	}
	others := make([]StoredRule, 0, len(in.Existing))
	for _, r := range in.Existing {
		if !replacedSet[r.ID] {
			others = append(others, r)
		}
	}
	sameTargets := SameTargetRules(others, in.Targets, moments, in.Now)
	excluded := similarExcludedRuleIDs(in.Existing, sameTargets, replacedSet, in.Now)
	return RuleAddPlan{
		Text:            text,
		Moments:         moments,
		EndsAt:          endsAt,
		Rank:            in.Rank,
		Quote:           quote,
		Ticket:          in.Ticket,
		ReplaceIDs:      replaceIDs,
		NeedsApproval:   quote != nil || replaceNeedsApproval,
		SameTargets:     sameTargets,
		SimilarExcluded: excluded,
		Advice:          RuleLengthAdvice(text, tr),
	}, nil
}

// checkRuleReplacements verifies every replaced rule exists and stands in place before anything is written.
func checkRuleReplacements(replaceIDs []int64, byID map[int64]StoredRule, tr *Translator) (bool, map[int64]bool, error) {
	needsApproval := false
	replacedSet := make(map[int64]bool, len(replaceIDs))
	for _, rid := range replaceIDs {
		r, ok := byID[rid]
		if !ok {
			return false, nil, RuleNotFound(rid, tr)
		}
		if err := CheckRuleInPlace(r, tr); err != nil {
			return false, nil, err
		}
		if RuleRequiresApproval(r) {
			needsApproval = true
		}
		replacedSet[rid] = true
	}
	return needsApproval, replacedSet, nil
}

// similarExcludedRuleIDs collects rule ids excluded from `_ressemblantes`: same-target rules,
// replaced rules, and rules inactive at now.
func similarExcludedRuleIDs(existing, sameTargets []StoredRule, replacedSet map[int64]bool, now string) map[int64]bool {
	excluded := make(map[int64]bool, len(sameTargets)+len(replacedSet))
	for _, r := range sameTargets {
		excluded[r.ID] = true
	}
	for id := range replacedSet {
		excluded[id] = true
	}
	for _, r := range existing {
		if !RuleIsActive(r, now) {
			excluded[r.ID] = true
		}
	}
	return excluded
}

// RuleReplaceHint formats the merge/replacement hint when same-target or similar rules exist.
func RuleReplaceHint(id int64, tr *Translator) string {
	return tr.M("msg.services_rule.replace_hint", IntParam("id", id))
}

// RuleLengthAdvice returns the length advice when a rule exceeds RuleAdvisedWords, else "".
func RuleLengthAdvice(text string, tr *Translator) string {
	words := RuleWords(text)
	if words <= RuleAdvisedWords {
		return ""
	}
	return tr.T("msg.services_rule.long_text",
		IntParam("mots", int64(words)),
		IntParam("conseilles", RuleAdvisedWords))
}

func dedupeInt64s(in []int64) []int64 {
	seen := map[int64]bool{}
	out := make([]int64, 0, len(in))
	for _, id := range in {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
