package core

import "encoding/json"

type CalendarRequestPreview struct {
	Method string
	Path   string
	Body   Value
}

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

type CalendarUncertainWrite struct {
	ID        int64
	Operation string
}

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

// Refusals in Python's exact order; an empty slice authorizes the write.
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
		id := IntParam("id", flow.Uncertain.ID)
		if flow.Uncertain.ID == 0 { // a write outside the client key's reach is not named (#794)
			id = StringParam("id", "?")
		}
		refusals = append(refusals, UncertainCalendarRefusal(id, flow.Uncertain.Operation, tr))
	}
	return refusals
}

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
