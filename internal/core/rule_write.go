// The pure guardrails of the rule writes (ported from `_trouver`, `_exiger_en_place`, `cmd_confirmer` and
// `cmd_retirer` of `assistant/services_rule.py`): an unknown rule, a rule already removed or replaced, and a rule
// the owner already stated are refused before anything is written.

//nolint:misspell // the error codes and message keys are shared with Python, byte for byte
package core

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
