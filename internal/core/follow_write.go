// Pure validation and guardrails for `follow set` and `follow remove` (ported from
// `assistant/services_suivi.py`): single-axis selection, target normalization and validation, level
// validation, and removal state checks. No I/O, no clock reads, no database calls.

package core

import "strings"

// FollowEventChangeTargets are the valid targets for the `event_change` axis, in the order
// `suivi.CHANGEMENTS` declares them.
var FollowEventChangeTargets = []string{"cancelled", "modified", "any"}

// FollowTarget is the resolved target of a `follow_rule` row: one axis, an optional text target,
// and at most one entity id (person, conversation, topic, or account).
type FollowTarget struct {
	Axis           string
	Target         *string
	PersonID       *int64
	ConversationID *int64
	TopicID        *int64
	AccountID      *int64
}

// SelectFollowAxis checks that exactly one follow-up axis is given and answers `(axis, trimmedValue)`.
// Zero or multiple axes are refused as a usage error.
func SelectFollowAxis(axes map[string]string, tr *Translator) (string, string, error) {
	selectedAxis := ""
	selectedVal := ""
	count := 0
	for _, axis := range FollowAxes {
		val := axes[axis]
		if val == "" {
			continue
		}
		count++
		selectedAxis = axis
		selectedVal = strings.TrimSpace(val)
	}
	if count != 1 {
		return "", "", &AppError{Reason: tr.T("msg.services_suivi.one_axis")}
	}
	return selectedAxis, selectedVal, nil
}

// ValidateFollowTargetValue validates and normalizes the target value for non-entity axes
// (`event_change`, `source_type`, `domain`, `team`) and returns the trimmed value for entity axes.
func ValidateFollowTargetValue(axis, value string, tr *Translator) (string, error) {
	trimmed := strings.TrimSpace(value)
	switch axis {
	case "event_change":
		if !containsString(FollowEventChangeTargets, trimmed) {
			return "", &AppError{Reason: tr.T("msg.services_suivi.bad_target",
				StringParam("axe", axis),
				StringParam("valeurs", strings.Join(FollowEventChangeTargets, ", ")))} //nolint:misspell // locale param names shared with Python
		}
		return trimmed, nil
	case "source_type":
		if !containsString(FollowSourceTypes, trimmed) {
			return "", &AppError{Reason: tr.T("msg.services_suivi.bad_target",
				StringParam("axe", axis),
				StringParam("valeurs", strings.Join(FollowSourceTypes, ", ")))} //nolint:misspell // locale param names shared with Python
		}
		return trimmed, nil
	case "domain":
		return strings.TrimLeft(strings.ToLower(trimmed), "@"), nil
	default:
		return trimmed, nil
	}
}

// ValidateFollowLevel checks that `level` is one of `FollowLevels`.
func ValidateFollowLevel(level string, tr *Translator) error {
	if !containsString(FollowLevels, level) {
		return &AppError{Reason: tr.T("msg.services_suivi.bad_level",
			StringParam("valeurs", strings.Join(FollowLevels, ", ")))} //nolint:misspell // locale param name shared with Python
	}
	return nil
}

// CanConfirmFollowRule refuses anything but an active converted rule nobody confirmed (visum#960).
func CanConfirmFollowRule(found bool, validTo *string, origin string, id int64, tr *Translator) error {
	if err := CanRemoveFollowRule(found, validTo, id, tr); err != nil {
		return err
	}
	if origin != FollowOriginDefault {
		return &AppError{
			Code:   "etat_conflit", //nolint:misspell // internal error code
			Reason: tr.T("msg.services_suivi.not_to_confirm", IntParam("id", id)),
		}
	}
	return nil
}

// CanRemoveFollowRule enforces the pure guardrails of `follow remove`: an unknown rule is refused
// with exit 5 (not found), and a rule already closed is refused with exit 6 (state conflict).
func CanRemoveFollowRule(found bool, validTo *string, id int64, tr *Translator) error {
	if !found {
		return &AppError{
			Code:   "introuvable", //nolint:misspell // internal error code
			Reason: tr.T("msg.services_suivi.not_found", IntParam("id", id)),
		}
	}
	if validTo != nil && *validTo != "" {
		return &AppError{
			Code:   "etat_conflit", //nolint:misspell // internal error code
			Reason: tr.T("msg.services_suivi.already_removed", IntParam("id", id)),
		}
	}
	return nil
}
