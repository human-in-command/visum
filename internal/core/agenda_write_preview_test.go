package core

import (
	"reflect"
	"testing"
)

func allowedCalendarFlow(change func(*CalendarWriteFlow)) CalendarWriteFlow {
	const pfNow = "2026-10-16T09:00:00Z"
	const pfExp = "2026-10-16T09:20:00Z"
	write := CalendarWrite{Operation: CalendarReply, EventRef: "ev-1", Answer: CalendarAnswerDecline}
	seal, _ := SealCalendarWrite(write)
	evID := int64(1)
	flow := CalendarWriteFlow{
		HasChannel:   true,
		HasPreflight: true,
		Action: ActionRequest{
			Mode:     SendMode{Send: SendProposal},
			Approval: ApprovalEvidence{Present: true, CheckStatus: ApprovalStatusVerified},
			Now:      pfNow,
		},
		Commitment: CalendarCommitment{Required: CommitmentNo, Reason: "declining commits nobody"},
		Preflight: &SealedPreflight{
			ID:         7,
			State:      PreflightStateConfirmed,
			ExpiresAt:  pfExp,
			Action:     PreflightActionAgenda,
			ChannelID:  5,
			EventID:    &evID,
			Commitment: CommitmentNo,
			TextSeal:   seal,
		},
		Use: PreflightUse{
			Action:    PreflightActionAgenda,
			ChannelID: 5,
			EventID:   &evID,
			TextSeal:  seal,
			Now:       pfNow,
		},
	}
	if change != nil {
		change(&flow)
	}
	return flow
}

func TestEvaluateCalendarWriteFlow(t *testing.T) {
	tr := mustTranslator(t, "en")
	evID := int64(1)
	otherEvID := int64(2)
	for _, c := range []struct {
		name   string
		change func(*CalendarWriteFlow)
		want   []string
	}{
		{"allowed proposal", nil, []string{}},
		{"dry run without preflight allowed on existing channel", func(f *CalendarWriteFlow) {
			f.DryRun, f.HasPreflight, f.Preflight = true, false, nil
		}, []string{}},
		{"missing calendar channel and preflight", func(f *CalendarWriteFlow) {
			f.HasChannel, f.HasPreflight, f.Preflight = false, false, nil
		}, []string{CodeCalendarChannelMissing, CodePreflightMissing}},
		{"missing calendar channel with preflight", func(f *CalendarWriteFlow) {
			f.HasChannel = false
		}, []string{CodeCalendarChannelMissing}},
		{"approval missing", func(f *CalendarWriteFlow) {
			f.Action.Approval = ApprovalEvidence{}
		}, []string{CodeApprovalMissing}},
		{"approval unverified", func(f *CalendarWriteFlow) {
			f.Action.Approval = ApprovalEvidence{Present: true, Source: ApprovalSourceDeclared}
			f.Action.VerifyMode = ApprovalVerifyNotes
		}, []string{CodeApprovalUnverified}},
		{"mode never", func(f *CalendarWriteFlow) {
			f.Action.Mode.Send = SendNever
		}, []string{CodeModeNever}},
		{"auto suspended without owner approval", func(f *CalendarWriteFlow) {
			f.Action.Mode.Send = SendAuto
			f.Action.Approval = ApprovalEvidence{}
			f.Action.AutoSuspended = true
			f.Action.Mandate = &MandateEvidence{State: MandateStateActive, ApprovalID: ptr(int64(4)), ApprovalStatus: ApprovalStatusVerified}
		}, []string{CodeAutoSuspended}},
		{"preflight missing on real write", func(f *CalendarWriteFlow) {
			f.HasPreflight, f.Preflight = false, nil
		}, []string{CodePreflightMissing}},
		{"preflight consumed", func(f *CalendarWriteFlow) {
			sendID := int64(9)
			f.Preflight.State = PreflightStateConsumed
			f.Preflight.SendID = &sendID
		}, []string{CodePreflightAlreadyUsed}},
		{"preflight expired", func(f *CalendarWriteFlow) {
			f.Preflight.ExpiresAt = "2026-10-16T08:59:00Z"
		}, []string{CodePreflightExpired}},
		{"preflight not confirmed", func(f *CalendarWriteFlow) {
			f.Preflight.State = PreflightStateOpen
		}, []string{CodePreflightNotConfirmed}},
		{"preflight wrong event", func(f *CalendarWriteFlow) {
			f.Use.EventID = &otherEvID
			f.Preflight.EventID = &evID
		}, []string{CodePreflightEventDifferent}},
		{"preflight text different", func(f *CalendarWriteFlow) {
			f.Use.TextSeal = "different"
		}, []string{CodePreflightTextDifferent}},
		{"commitment underdeclared", func(f *CalendarWriteFlow) {
			f.Commitment = CalendarCommitment{Required: CommitmentYes, Reason: "accepting commits the owner"}
		}, []string{CodeUndeclaredCommitment}},
		{"commitment without mandate", func(f *CalendarWriteFlow) {
			f.Commitment = CalendarCommitment{Required: CommitmentYes, Reason: "accepting commits the owner"}
			f.Preflight.Commitment = CommitmentYes
		}, []string{CodeCommitmentWithoutMandate}},
		{"blocking alert", func(f *CalendarWriteFlow) {
			f.Alerts = []PreflightAlert{{Code: alertCodePasUnBloc, Severity: AlertBlocking, Text: "not a block"}}
		}, []string{CodeAgendaNotABlock}},
		{"uncertain pending write", func(f *CalendarWriteFlow) {
			f.Uncertain = &CalendarUncertainWrite{ID: 12, Operation: CalendarReply}
		}, []string{CodeAgendaUncertain}},
	} {
		got := EvaluateCalendarWriteFlow(allowedCalendarFlow(c.change), tr)
		if codes := refusalCodes(got); !reflect.DeepEqual(codes, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, codes, c.want)
		}
	}
}

func TestNewAgendaCodesAreInCatalogue(t *testing.T) {
	for _, code := range []string{CodeCalendarChannelMissing, CodeAgendaUncertain} {
		entry, known := Lookup(code)
		if !known || entry.Public != code {
			t.Errorf("%q is not a public catalogue code", code)
		}
		if got := ExitCode(code); got != 3 {
			t.Errorf("%q exits %d, want 3", code, got)
		}
	}
}
