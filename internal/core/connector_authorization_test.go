package core

import (
	"errors"
	"testing"
)

const authorizationNow = "2026-01-15T09:30:00Z"

func authorizablePreflight() *SealedPreflight {
	return &SealedPreflight{ID: 7, State: PreflightStateConfirmed, ExpiresAt: "2026-01-15T09:50:00Z", Action: PreflightActionMessage}
}

func TestAuthorizeWriteIssuesForTheConfirmedWriteOnly(t *testing.T) {
	write := AuthorizedWrite{Subject: "work", Action: PreflightActionMessage, TargetRef: "chat-1"}
	issued, err := AuthorizeWrite(authorizablePreflight(), write, authorizationNow, nil)
	if err != nil {
		t.Fatalf("a confirmed pre-flight is refused: %v", err)
	}
	if issued.PreflightID() != "PF-7" || issued.Subject() != "work" {
		t.Errorf("issued %s", issued)
	}
	if err := issued.Permit(PreflightActionMessage, "chat-1", nil); err != nil {
		t.Errorf("the authorized write is refused: %v", err)
	}
}

func TestAuthorizeWriteRefuses(t *testing.T) {
	sendID := int64(3)
	good := AuthorizedWrite{Subject: "work", Action: PreflightActionMessage, TargetRef: "chat-1"}
	cases := []struct {
		name  string
		alter func(*SealedPreflight, *AuthorizedWrite)
		code  string
		exit  int
	}{
		{"no id", func(p *SealedPreflight, _ *AuthorizedWrite) { p.ID = 0 }, CodePreflightMissing, ExitGuardrail},
		{"open", func(p *SealedPreflight, _ *AuthorizedWrite) { p.State = PreflightStateOpen }, CodePreflightNotConfirmed, ExitGuardrail},
		{"cancelled", func(p *SealedPreflight, _ *AuthorizedWrite) { p.State = PreflightStateCancelled }, CodePreflightNotConfirmed, ExitGuardrail},
		{"unknown state", func(p *SealedPreflight, _ *AuthorizedWrite) { p.State = "" }, CodePreflightNotConfirmed, ExitGuardrail},
		{"consumed", func(p *SealedPreflight, _ *AuthorizedWrite) { p.State = PreflightStateConsumed }, CodePreflightAlreadyUsed, ExitGuardrail},
		{"already sent", func(p *SealedPreflight, _ *AuthorizedWrite) { p.SendID = &sendID }, CodePreflightAlreadyUsed, ExitGuardrail},
		{"expired", func(p *SealedPreflight, _ *AuthorizedWrite) { p.ExpiresAt = authorizationNow }, CodePreflightExpired, ExitConflict},
		{"unreadable end", func(p *SealedPreflight, _ *AuthorizedWrite) { p.ExpiresAt = "soon" }, CodePreflightExpired, ExitConflict},
		{"another action", func(_ *SealedPreflight, w *AuthorizedWrite) { w.Action = PreflightActionMail }, CodePreflightActionDifferent, ExitGuardrail},
		{"no action", func(p *SealedPreflight, w *AuthorizedWrite) { p.Action, w.Action = "", "" }, CodePreflightActionDifferent, ExitGuardrail},
		{"no target", func(_ *SealedPreflight, w *AuthorizedWrite) { w.TargetRef = " " }, CodePreflightMissing, ExitGuardrail},
		{"no subject", func(_ *SealedPreflight, w *AuthorizedWrite) { w.Subject = "" }, CodePreflightMissing, ExitGuardrail},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			preflight, write := authorizablePreflight(), good
			c.alter(preflight, &write)
			issued, err := AuthorizeWrite(preflight, write, authorizationNow, nil)
			expectRefusal(t, err, c.code, c.exit)
			if issued.Valid() {
				t.Error("a refused write has a valid authorization")
			}
		})
	}
	_, err := AuthorizeWrite(nil, good, authorizationNow, nil)
	expectRefusal(t, err, CodePreflightMissing, ExitGuardrail)
}

func TestPermitRefusesEveryOtherWrite(t *testing.T) {
	issued, err := AuthorizeWrite(authorizablePreflight(),
		AuthorizedWrite{Subject: "work", Action: PreflightActionMessage, TargetRef: "chat-1"}, authorizationNow, nil)
	if err != nil {
		t.Fatal(err)
	}
	expectRefusal(t, WriteAuthorization{}.Permit(PreflightActionMessage, "chat-1", nil), CodePreflightMissing, ExitGuardrail)
	expectRefusal(t, WriteAuthorization{}.Permit("", "", nil), CodePreflightMissing, ExitGuardrail)
	expectRefusal(t, issued.Permit(PreflightActionReaction, "chat-1", nil), CodePreflightActionDifferent, ExitGuardrail)
	expectRefusal(t, issued.Permit(PreflightActionMessage, "chat-2", nil), CodePreflightChannelDifferent, ExitGuardrail)
	expectRefusal(t, issued.Permit(PreflightActionMessage, "", nil), CodePreflightChannelDifferent, ExitGuardrail)
}

func expectRefusal(t *testing.T, err error, code string, exit int) {
	t.Helper()
	var refusal *RefusalsError
	if !errors.As(err, &refusal) {
		t.Fatalf("got %v, want a refusal", err)
	}
	if block := refusal.Block(); block.Code != code || block.Exit != exit {
		t.Errorf("got %s (exit %d), want %s (exit %d)", block.Code, block.Exit, code, exit)
	}
}

func TestWriteRefs(t *testing.T) {
	for got, want := range map[string]string{
		WriteMailRef(MailCreate): "mail:creer",
		WriteCalendarRef(""):     "agenda:creation",
		WriteCalendarRef("ev-1"): "agenda:ev-1",
	} {
		if got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}
