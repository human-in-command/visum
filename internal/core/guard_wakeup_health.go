// The health wake-up: what tells the agent that the collection does not work, which account and connector it is about,
// the stable error code and the exact fix. Pure: the caller reads the state.

package core

import (
	"strings"
)

// healthFailureThreshold is the number of failed passes in a row that makes a collection count as failing.
const healthFailureThreshold = 3

// teamsLabelSuffix is the suffix of the label of a Teams or notes pass (see PassLabel).
const teamsLabelSuffix = ":teams"

// CollectionDead says that the collection brings nothing in any more (a token that no longer works, passes failing in
// a row): that is the one trouble told outside working hours, because nobody else will notice it before morning.
func (h CollectionHealth) CollectionDead() bool {
	return h.TokenInvalid || h.ConsecutiveFailures >= healthFailureThreshold
}

// ConnectorOfPassLabel is the connector a stored pass label stands for ("m365:teams" is "m365").
func ConnectorOfPassLabel(label string) string {
	return strings.TrimSuffix(label, teamsLabelSuffix)
}

// PassErrorCode is the public error code of a stored pass error ("ECHEC : ErreurAuth: ..."), "" when the error names
// no known class.
func PassErrorCode(status string) string {
	text, ok := strings.CutPrefix(status, passErrorPrefix)
	if !ok {
		return ""
	}
	class, _, found := strings.Cut(text, ":")
	if !found {
		return ""
	}
	switch strings.TrimSpace(class) {
	case "ErreurAuth": //nolint:misspell // stored class name shared with Python
		return CodeAuthRequired
	case "ErreurEnvoiIncertain": //nolint:misspell // stored class name shared with Python
		return CodeWriteUncertain
	case "ErreurConnecteur": //nolint:misspell // stored class name shared with Python
		return CodeExternal
	default:
		return ""
	}
}

// healthWhere names the account and the connector a health wake-up is about.
func healthWhere(h CollectionHealth, tr *Translator) string {
	switch {
	case h.Account != "" && h.Connector != "":
		return tr.T("msg.regles.health_where_account", StringParam("account", h.Account), StringParam("connector", h.Connector))
	case h.Connector != "":
		return tr.T("msg.regles.health_where_connector", StringParam("connector", h.Connector))
	default:
		return ""
	}
}

// healthCommand is the `visum connection` command aimed at the failing account, or connector.
func healthCommand(h CollectionHealth, state bool) string {
	command := "visum connection"
	if state {
		command += " --state"
	}
	switch {
	case h.Account != "":
		return command + " --account " + h.Account
	case h.Connector != "":
		return command + " --connector " + h.Connector
	default:
		return command
	}
}

// healthFixes lists the exact fix of each trouble told, without repeating one.
func healthFixes(h CollectionHealth, code string, bridge bool, tr *Translator) []string {
	fixes := []string{}
	switch {
	case code == CodeAuthRequired || h.TokenInvalid:
		fixes = append(fixes, tr.T("msg.regles.health_fix_signin", StringParam("command", healthCommand(h, false))))
	case h.ConsecutiveFailures >= healthFailureThreshold:
		fixes = append(fixes, tr.T("msg.regles.health_fix_state", StringParam("command", healthCommand(h, true))))
	}
	if bridge {
		fixes = append(fixes, tr.T("msg.regles.health_fix_bridge"))
	}
	return fixes
}

// healthWakeup tells that the collection does not work: once per local day, a repeated warning aside. Outside working
// hours only a dead collection is told.
func healthWakeup(state WakeupState, tr *Translator) (*PlannedWakeup, error) {
	h := state.Health
	if state.OutsideHours && !h.CollectionDead() {
		return nil, nil
	}
	troubles := []string{}
	if h.ConsecutiveFailures >= healthFailureThreshold {
		troubles = append(troubles, tr.T("msg.regles.health_collect_failures", IntParam("n", h.ConsecutiveFailures)))
	}
	if h.TokenInvalid {
		troubles = append(troubles, tr.T("msg.regles.health_invalid_token"))
	}
	bridge := h.SignalRefused && !state.OutsideHours
	if bridge {
		troubles = append(troubles, tr.T("msg.regles.health_bridge_signal_refused"))
	}
	if len(h.UnreadableChats) > 0 && !state.OutsideHours {
		troubles = append(troubles, tr.T("msg.regles.health_chats_unreadable", StringParam("chats", strings.Join(h.UnreadableChats, ", "))))
	}
	if h.LastAlertAt != "" {
		alerted, err := ParseUTC(h.LastAlertAt)
		if err != nil {
			return nil, err
		}
		now, err := ParseUTC(state.Now)
		if err != nil {
			return nil, err
		}
		if LocalDay(alerted, state.Zone) == LocalDay(now, state.Zone) {
			troubles = []string{}
			bridge = false
		}
	}
	if !state.OutsideHours {
		for _, w := range h.RepeatedWarnings {
			troubles = append(troubles, tr.T("msg.regles.health_repeated_warning", IntParam("n", w.Passes), StringParam("texte", w.Text))) //nolint:misspell // catalogue parameter shared with Python
		}
	}
	if len(troubles) == 0 {
		return nil, nil
	}
	return &PlannedWakeup{Reason: WakeupHealth, MessageIDs: []int64{}, MergeInto: cloneInt64Ptr(state.OpenWakeupID),
		Detail: healthDetail(h, troubles, bridge, tr)}, nil
}

// healthDetail writes the wake-up: where, what, the error code and what to do.
func healthDetail(h CollectionHealth, troubles []string, bridge bool, tr *Translator) string {
	code := h.ErrorCode
	if code == "" && h.TokenInvalid {
		code = CodeAuthRequired
	}
	detail := healthWhere(h, tr) + strings.Join(troubles, ", ")
	if code != "" {
		detail += tr.T("msg.regles.health_code", StringParam("code", code))
	}
	if fixes := healthFixes(h, code, bridge, tr); len(fixes) > 0 {
		detail += tr.T("msg.regles.health_fixes", StringParam("fixes", strings.Join(fixes, " ; ")))
	}
	return detail
}
