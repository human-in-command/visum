// Owner decisions on meetings (read-only half of `assistant/noyau/agenda.py`): the decision keys, the
// current decision of an event, who it binds, the attendees that count, and whether a linked block is
// to be proposed for removal. Pure: stored rows in, verdicts out. No write path lives here.

package core

import (
	"fmt"
	"strings"
)

// The stored decision values and their sources (`agenda.DECISIONS`).
const (
	AgendaDecisionAttending   = "j_y_vais"                      //nolint:misspell // stored decision value, shared with Python
	AgendaDecisionSkipNoReply = "je_n_y_vais_pas_sans_repondre" //nolint:misspell // stored decision value, shared with Python
	AgendaDecisionDeclining   = "je_decline"                    //nolint:misspell // stored decision value, shared with Python
	AgendaDecisionDelegating  = "je_delegue"                    //nolint:misspell // stored decision value, shared with Python
	AgendaDecisionToDecide    = "a_decider"                     //nolint:misspell // stored decision value, shared with Python
	AgendaDecisionTentative   = "provisoire"                    //nolint:misspell // stored decision value, shared with Python
	AgendaDecisionCalledOff   = "annulee_organisateur"          //nolint:misspell // stored decision value, shared with Python
	AgendaDecisionOwnerSource = "dit_titulaire"                 //nolint:misspell // stored decision source, shared with Python
	AgendaDecisionSeriesScope = "series"
	AgendaDecisionOccurrence  = "occurrence"
)

// AgendaDecisionsWithoutOwner are the decisions that say the owner will not be there;
// AgendaDecisionsWithoutReply those that also forbid any answer leaving.
var (
	AgendaDecisionsWithoutOwner = []string{ //nolint:misspell // stored decision values, shared with Python
		AgendaDecisionDeclining, AgendaDecisionDelegating, AgendaDecisionSkipNoReply, AgendaDecisionCalledOff}
	AgendaDecisionsWithoutReply = []string{ //nolint:misspell // stored decision values, shared with Python
		AgendaDecisionSkipNoReply, AgendaDecisionCalledOff}
)

// AgendaDecision is one stored meeting decision (`reunion_decision`).
type AgendaDecision struct {
	ID         int64
	Key        string
	EventID    *int64
	ICalUID    *string
	Decision   string
	Reason     *string
	Source     string
	ValidFrom  string
	ValidTo    *string
	ApprovalID *int64
}

// AgendaDecisionLabel is the English caption of a stored decision (`LIBELLES_DECISION` renderings): the
// decision value the envelope carries stays the stored one, the label says it in words.
func AgendaDecisionLabel(decision string) string {
	switch decision {
	case AgendaDecisionAttending:
		return "The owner is attending"
	case AgendaDecisionSkipNoReply:
		return "The owner is not attending and will not reply"
	case AgendaDecisionDeclining:
		return "The owner declines"
	case AgendaDecisionDelegating:
		return "The owner delegates"
	case AgendaDecisionToDecide:
		return "to be decided by the owner"
	case AgendaDecisionTentative:
		return "tentative (maybe)"
	case AgendaDecisionCalledOff:
		return "CANCELLED or moved by the organizer"
	default:
		return decision
	}
}

// AgendaDecisionKeys are the keys that may carry a decision for an event, occurrence first
// (`cles_possibles`).
func AgendaDecisionKeys(ev AgendaEvent) []string {
	keys := []string{"evt:" + ev.Ref}
	if ev.ICalUID != nil && strings.TrimSpace(*ev.ICalUID) != "" {
		keys = append(keys, "serie:"+*ev.ICalUID)
	}
	return keys
}

// AgendaDecisionKey is the key of a decision to note: the series by default, the occurrence when the
// event is one occurrence of a series and no series was asked for (`cle_decision`).
func AgendaDecisionKey(ev AgendaEvent, series bool) (string, error) {
	uid := ""
	if ev.ICalUID != nil {
		uid = *ev.ICalUID
	}
	occurrence := ev.EventType != nil && (*ev.EventType == "occurrence" || *ev.EventType == "exception")
	if uid != "" && (series || !occurrence) {
		return "serie:" + uid, nil
	}
	if series && uid == "" {
		return "", fmt.Errorf("this event has no ical_uid: no series decision possible")
	}
	return "evt:" + ev.Ref, nil
}

// CurrentAgendaDecision is the standing decision applying to an event (`decision_courante`): occurrence
// first, then series, the newest row of each. Nil when none stands.
func CurrentAgendaDecision(ev AgendaEvent, decisions []AgendaDecision) *AgendaDecision {
	for _, key := range AgendaDecisionKeys(ev) {
		var best *AgendaDecision
		for i := range decisions {
			d := &decisions[i]
			if d.ValidTo != nil || d.Key != key {
				continue
			}
			if best == nil || d.ID > best.ID {
				copy := *d
				best = &copy
			}
		}
		if best != nil {
			return best
		}
	}
	return nil
}

// DecisionWithoutOwner reports whether a decision says the owner will not be there
// (`sans_le_titulaire`).
func DecisionWithoutOwner(decision *AgendaDecision) bool {
	if decision == nil {
		return false
	}
	return containsString(AgendaDecisionsWithoutOwner, decision.Decision)
}

// OwnerStatedDecision returns the decision only when the owner stated it: an assistant note informs,
// it never binds (`decision_du_titulaire`).
func OwnerStatedDecision(decision *AgendaDecision) *AgendaDecision {
	if decision == nil || decision.Source != AgendaDecisionOwnerSource {
		return nil
	}
	return decision
}

// AgendaBlockToProposeForRemoval is whether a block linked to its official invitation is to be proposed
// for removal (`bloc_a_proposer_au_retrait`), with the remark that says why. `linkRemoved` and
// `linkProposed` are the two link timestamps.
func AgendaBlockToProposeForRemoval(linkRemoved, linkProposed bool, invitationCancelled bool, invitationAnswer *string, blockCancelled bool) (bool, string) {
	if linkRemoved || blockCancelled {
		return false, "block already removed"
	}
	if linkProposed {
		return false, "removal already proposed to the owner"
	}
	if invitationCancelled {
		return false, "the invitation is cancelled: keep the block"
	}
	answer := "?"
	if invitationAnswer != nil && *invitationAnswer != "" {
		answer = *invitationAnswer
	}
	if containsString([]string{agendaAcceptedAnswer, agendaTentativeAnswer, agendaOrganizerAnswer}, answer) {
		return true, "the official invitation is accepted: the block is a duplicate"
	}
	return true, "invitation not yet accepted (" + answer + "): propose the removal to the owner, who decides"
}

// AgendaAttendee is one person at an event, with role, answer and recorded labels.
type AgendaAttendee struct {
	Name       string
	PersonID   *int64
	Role       string
	Answer     *string
	IsOwner    bool
	Labels     []string
	AttachedBy *string
}

// AttendeeLabels is the recorded labels of a person (`etiquettes_personne`): management or client, from
// the stored category or facts only, never deduced from a job title.
func AttendeeLabels(category *string, facts map[string]string) []string {
	labels := []string{}
	if category != nil && *category == "direction" {
		labels = append(labels, "direction")
	}
	if facts != nil && facts["posture_direction"] != "" {
		if !containsString(labels, "direction") {
			labels = append(labels, "direction")
		}
	}
	if category != nil && (*category == "client" || *category == "externe") {
		labels = append(labels, *category)
	}
	return labels
}

// ImportantAttendees are the attendees who count for a decision: management or client, the owner
// excepted (`importantes`).
func ImportantAttendees(attendees []AgendaAttendee) []AgendaAttendee {
	out := []AgendaAttendee{}
	for _, a := range attendees {
		if a.IsOwner {
			continue
		}
		if containsString(a.Labels, "direction") || containsString(a.Labels, "client") {
			out = append(out, a)
		}
	}
	return out
}

// ImportantAttendeeLabels renders the important attendees the way the reads name them:
// "Name (label, label)".
func ImportantAttendeeLabels(attendees []AgendaAttendee) []string {
	out := []string{}
	for _, a := range ImportantAttendees(attendees) {
		out = append(out, fmt.Sprintf("%s (%s)", a.Name, strings.Join(a.Labels, ", ")))
	}
	return out
}
