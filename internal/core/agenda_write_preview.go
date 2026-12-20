// Pure request preview model and guardrail evaluation for calendar writes (ported from `_ecriture` and
// `refus_incertain` of `assistant/services_agenda.py`): assembles every refusal applicable to `agenda create`,
// `modify`, `delete`, `reply`, `meeting`, and `block remove` before any external call or reservation. Pure: all
// stored facts and approvals arrive in the request, the ordered refusals come out.

package core

import "encoding/json"

// CalendarRequestPreview is the HTTP call a calendar write would make (`appel_prevu`), built without network I/O.
type CalendarRequestPreview struct {
	Method string
	Path   string
	Body   Value
}

// Value renders the preview as an ordered JSON object matching Python's `{methode, chemin, corps}`.
func (p CalendarRequestPreview) Value() Value {
	body := p.Body
	if body.Kind == 0 {
		body = NullValue()
	}
	return ObjectValue(NewOrderedObject(
		Field{Key: "methode", Value: StringValue(p.Method)}, //nolint:misspell // internal key, translated at the boundary
		Field{Key: "chemin", Value: StringValue(p.Path)},    //nolint:misspell // internal key, translated at the boundary
		Field{Key: "corps", Value: body},                    //nolint:misspell // internal key, translated at the boundary
	))
}

// CalendarUncertainWrite is a pending calendar write whose outcome is unknown (`envoi` with `http IS NULL`).
type CalendarUncertainWrite struct {
	ID        int64
	Operation string
}

// CalendarWriteFlow holds all facts evaluated by the calendar write guardrails (`_ecriture`).
type CalendarWriteFlow struct {
	HasChannel       bool
	HasPreflight     bool
	DryRun           bool
	Action           ActionRequest
	ExtraGateRefusal []Refusal
	Alerts           []PreflightAlert
	Commitment       CalendarCommitment
	Preflight        *SealedPreflight
	Use              PreflightUse
	Uncertain        *CalendarUncertainWrite
}

// EvaluateCalendarWriteFlow returns every refusal for a calendar write in Python's exact order; an empty slice
// authorizes the write.
func EvaluateCalendarWriteFlow(flow CalendarWriteFlow, tr *Translator) []Refusal {
	refusals := []Refusal{}
	if !flow.HasChannel {
		refusals = append(refusals, Refusal{
			Code:      CodeCalendarChannelMissing,
			Rule:      preflightRule,
			Reason:    tr.M("msg.services_agenda.no_agenda_channel"),
			RuleFirst: true,
		})
		if !flow.HasPreflight {
			refusals = append(refusals, Refusal{
				Code:      CodePreflightMissing,
				Rule:      preflightRule,
				Reason:    tr.M("msg.services_agenda.preflight_missing"),
				RuleFirst: true,
			})
		}
	}
	refusals = append(refusals, EvaluateCalendarWrite(flow.Action, tr)...)
	refusals = append(refusals, flow.ExtraGateRefusal...)
	refusals = append(refusals, CalendarAlertRefusals(flow.Alerts, CommitmentYes, flow.Commitment, tr)...)
	if flow.HasChannel && (flow.HasPreflight || !flow.DryRun) {
		refusals = append(refusals, EvaluatePreflightUse(flow.Preflight, flow.Use, tr)...)
		if flow.Preflight != nil && flow.Commitment.Required == CommitmentYes && flow.Preflight.Commitment != CommitmentYes {
			refusals = append(refusals, Refusal{
				Code:      CodeUndeclaredCommitment,
				Rule:      tr.T("preflight.engagement_regle"),
				Reason:    tr.T("msg.services_agenda.commitment_under_declared", StringParam("reason", flow.Commitment.Reason)),
				RuleFirst: true,
			})
		}
	}
	if flow.Uncertain != nil {
		op := flow.Uncertain.Operation
		if op == "" {
			op = "?"
		}
		refusals = append(refusals, Refusal{
			Code:      CodeAgendaUncertain,
			Rule:      tr.T("regle.envoi_unique"),
			Reason:    tr.T("msg.services_agenda.uncertain_pending", IntParam("id", flow.Uncertain.ID), StringParam("operation", op)),
			RuleFirst: true,
		})
	}
	return refusals
}

// ParsePreflightRecipients decodes the stored JSON recipient list of a pre-flight.
func ParsePreflightRecipients(raw string) []PreflightRecipient {
	if raw == "" {
		return nil
	}
	var rows []struct {
		PersonID *int64 `json:"personne_id"`
		Name     string `json:"nom"`
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil
	}
	out := make([]PreflightRecipient, 0, len(rows))
	for _, r := range rows {
		out = append(out, PreflightRecipient{PersonID: r.PersonID, Name: r.Name})
	}
	return out
}
