package core

import "strings"

var FollowEventChangeTargets = []string{"cancelled", "modified", "any"}

type FollowTarget struct {
	Axis           string
	Target         *string
	PersonID       *int64
	ConversationID *int64
	TopicID        *int64
	AccountID      *int64
}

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

func ValidateFollowLevel(level string, tr *Translator) error {
	if !containsString(FollowLevels, level) {
		return &AppError{Reason: tr.T("msg.services_suivi.bad_level",
			StringParam("valeurs", strings.Join(FollowLevels, ", ")))} //nolint:misspell // locale param name shared with Python
	}
	return nil
}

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
