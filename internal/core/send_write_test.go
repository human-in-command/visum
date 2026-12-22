// Pure tests of the write of a send: the refusals of the reservation, the journal line, the approval it names, and the
// fate of the reservation after a failed write, certain or not.
package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSendAlreadyReservedIsGuardrail(t *testing.T) {
	entry, known := Lookup(CodeSendAlreadyReserved)
	if !known || entry.Public != CodeSendAlreadyReserved || ExitCode(CodeSendAlreadyReserved) != ExitGuardrail {
		t.Fatalf("%q is no public guardrail code of the catalogue: %+v", CodeSendAlreadyReserved, entry)
	}
}

// onlyRefusal is the one refusal an error carries.
func onlyRefusal(t *testing.T, err error) Refusal {
	t.Helper()
	var refused *RefusalsError
	if !errors.As(err, &refused) || len(refused.Refusals) != 1 {
		t.Fatalf("want one refusal, got %v", err)
	}
	return refused.Refusals[0]
}

func TestReservationRefusal(t *testing.T) {
	tr := mustTranslator(t, "en")
	for _, c := range []struct {
		name     string
		existing ReservedSend
		want     []string
	}{
		{"uncertain", ReservedSend{ID: "7", At: "2026-12-01T10:00:00Z"}, []string{"UNCERTAIN", "#7", "2026-12-01T10:00:00Z"}},
		{"delivered", ReservedSend{ID: "7", Delivered: true, At: "2026-12-01T10:00:00Z"}, []string{"already been sent", "#7"}},
		{"index only", ReservedSend{ID: "?"}, []string{"UNCERTAIN", "#?", "?)"}},
	} {
		refusal := onlyRefusal(t, ReservationRefusal(c.existing, tr))
		if refusal.Code != CodeSendAlreadyReserved || refusal.Rule != tr.T("regle.envoi_unique_proposition") {
			t.Errorf("%s: refusal %+v", c.name, refusal)
		}
		for _, part := range c.want {
			if !strings.Contains(refusal.Reason, part) {
				t.Errorf("%s: reason %q lacks %q", c.name, refusal.Reason, part)
			}
		}
	}
}

func TestReservationRefusalsExitAsGuardrails(t *testing.T) {
	tr := mustTranslator(t, "en")
	for name, err := range map[string]error{
		"reserved":  ReservationRefusal(ReservedSend{ID: "1"}, tr),
		"sent":      MessageAlreadySentAtReservation(tr),
		"preflight": PreflightUsedAtReservation(12, tr),
	} {
		var failure Failure
		if !errors.As(err, &failure) || failure.Exit() != ExitGuardrail {
			t.Errorf("%s: %v does not exit as a guardrail", name, err)
		}
		if WriteMayHaveLeft(err) {
			t.Errorf("%s: a refusal before the write is never uncertain", name)
		}
	}
	if refusal := onlyRefusal(t, MessageAlreadySentAtReservation(tr)); refusal.Code != CodeMessageAlreadySent {
		t.Errorf("message already sent: %+v", refusal)
	}
	refusal := onlyRefusal(t, PreflightUsedAtReservation(12, tr))
	if refusal.Code != CodePreflightAlreadyUsed || !strings.Contains(refusal.Reason, "PF-12") {
		t.Errorf("pre-flight used: %+v", refusal)
	}
}

func TestSendJournalKindAndTarget(t *testing.T) {
	for _, c := range []struct {
		name      string
		connector string
		target    string
		group     bool
		want      string
	}{
		{"m365 mail", "m365", TargetMail, false, SendJournalMail},
		{"m365 mail guarded", "m365", TargetMail, true, SendJournalMail},
		{"m365 group free", "m365", TargetGroup, true, SendJournalGroup},
		{"m365 guarded channel", "m365", TargetGroup, false, SendJournalGuardedChannel},
		{"m365 chat", "m365", TargetChat, false, SendJournalChat},
		{"whatsapp group free", "whatsapp", TargetGroup, true, "whatsapp-groupe"},
		{"whatsapp guarded channel", "whatsapp", TargetGroup, false, "whatsapp-groupe"},
		{"whatsapp chat", "whatsapp", TargetChat, false, "whatsapp-chat"},
		{"sms_gateway chat", "sms_gateway", TargetChat, false, "sms_gateway-chat"},
	} {
		if got := SendJournalKind(c.connector, c.target, c.group); got != c.want {
			t.Errorf("%s: SendJournalKind(%q, %q, %v) = %q, want %q", c.name, c.connector, c.target, c.group, got, c.want)
		}
	}
	if got := SendJournalTarget(TargetMail, "Daniel"); got != "titulaire-seul" { //nolint:misspell // journal value shared with Python
		t.Errorf("a mail names %q", got)
	}
	if got := SendJournalTarget(TargetChat, "Daniel"); got != "Daniel" {
		t.Errorf("a chat names %q", got)
	}
}

func TestSendApprovalReference(t *testing.T) {
	for _, c := range []struct {
		label string
		auto  bool
		want  string
	}{
		{"", false, "- ; PF-4"},
		{"declared: OK", false, "declared: OK ; PF-4"},
		{"declared: OK", true, "mandat 3 (declared: OK) ; PF-4"},
		{"", true, "mandat 3 (-) ; PF-4"},
	} {
		if got := SendApprovalReference(c.label, c.auto, 3, 4); got != c.want {
			t.Errorf("SendApprovalReference(%q, %v) = %q, want %q", c.label, c.auto, got, c.want)
		}
	}
}

func TestSendJournalLine(t *testing.T) {
	line, err := SendJournalLine("2026-12-21T10:11:12.345Z", SendJournalChat, "Daniel\tOkafor", "declared:\r\nOK", "Café")
	if err != nil {
		t.Fatal(err)
	}
	want := "2026-12-21 10:11:12Z\tteams-chat\tDaniel Okafor\tdeclared: OK\t4 car.\n"
	if line != want {
		t.Errorf("line = %q, want %q", line, want)
	}
	if _, err := SendJournalLine("not a date", SendJournalChat, "", "", ""); err == nil {
		t.Error("an unreadable instant must fail")
	}
}

func TestSendHTTPFailure(t *testing.T) {
	tr := mustTranslator(t, "en")
	for _, status := range []int{0, 200, 201, 299} {
		if err := SendHTTPFailure("demo", status, tr); err != nil {
			t.Errorf("HTTP %d fails: %v", status, err)
		}
	}
	for _, c := range []struct {
		status    int
		uncertain bool
	}{{300, false}, {404, false}, {499, false}, {500, true}, {503, true}} {
		err := SendHTTPFailure("demo", c.status, tr)
		var failure *ConnectorError
		if !errors.As(err, &failure) || failure.Exit() != 4 || failure.Status != c.status {
			t.Fatalf("HTTP %d: %v", c.status, err)
		}
		if WriteMayHaveLeft(err) != c.uncertain {
			t.Errorf("HTTP %d: uncertain = %v, want %v", c.status, !c.uncertain, c.uncertain)
		}
		if !strings.Contains(failure.Reason, fmt.Sprintf("demo answered HTTP %d", c.status)) {
			t.Errorf("HTTP %d: reason %q", c.status, failure.Reason)
		}
	}
}

// fakeWrite is a write port that answers what it is told, as a connector would.
type fakeWrite struct {
	receipt WriteReceipt
	err     error
	calls   int
}

func (f *fakeWrite) SendChat(_ context.Context, authorization WriteAuthorization, message ChatMessageWrite) (WriteReceipt, error) {
	f.calls++
	if err := authorization.Permit(PreflightActionMessage, message.ChatRef, nil); err != nil {
		return WriteReceipt{}, err
	}
	return f.receipt, f.err
}

func (f *fakeWrite) SendOwnerMail(_ context.Context, authorization WriteAuthorization, _ OwnerMailWrite) (WriteReceipt, error) {
	f.calls++
	if err := authorization.Permit(PreflightActionMail, WriteOwnerMailRef, nil); err != nil {
		return WriteReceipt{}, err
	}
	return f.receipt, f.err
}

var _ ConnectorWrite = (*fakeWrite)(nil)

// TestSendWriteOutcome walks the write of a send as `cmd_envoyer` settles it: the receipt's status first, then whether
// the failure may have left. A certain failure releases the reservation; any other keeps it.
func TestSendWriteOutcome(t *testing.T) {
	tr := mustTranslator(t, "en")
	preflight := &SealedPreflight{ID: 4, State: PreflightStateConfirmed, Action: PreflightActionMessage,
		ExpiresAt: "2099-01-01T00:00:00Z"}
	authorization, err := AuthorizeWrite(preflight, AuthorizedWrite{Subject: "demo", Action: PreflightActionMessage,
		TargetRef: "chat-daniel"}, "2026-12-21T10:00:00Z", tr)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name     string
		port     *fakeWrite
		chatRef  string
		failed   bool
		released bool
	}{
		{"delivered", &fakeWrite{receipt: WriteReceipt{Status: 201, MessageRef: "m1"}}, "chat-daniel", false, false},
		{"refused by the system", &fakeWrite{receipt: WriteReceipt{Status: 403}}, "chat-daniel", true, true},
		{"server error", &fakeWrite{receipt: WriteReceipt{Status: 502}}, "chat-daniel", true, false},
		{"classified before the request", &fakeWrite{err: &ConnectorError{Reason: "no route"}}, "chat-daniel", true, true},
		{"timeout", &fakeWrite{err: (&ConnectorError{Code: CodeWriteUncertain, Reason: "timed out"}).
			WithContextCause(context.DeadlineExceeded)}, "chat-daniel", true, false},
		{"unclassified", &fakeWrite{err: errors.New("connection reset")}, "chat-daniel", true, false},
		{"another conversation", &fakeWrite{}, "chat-other", true, true},
	} {
		receipt, err := c.port.SendChat(context.Background(), authorization, ChatMessageWrite{ChatRef: c.chatRef, Body: "Hi"})
		if err == nil {
			err = SendHTTPFailure("demo", receipt.Status, tr)
		}
		if (err != nil) != c.failed {
			t.Errorf("%s: failed = %v", c.name, err != nil)
			continue
		}
		if err != nil && !WriteMayHaveLeft(err) != c.released {
			t.Errorf("%s: released = %v, want %v", c.name, !c.released, c.released)
		}
		if c.port.calls != 1 {
			t.Errorf("%s: %d calls, want 1: a write is never replayed", c.name, c.port.calls)
		}
	}
}

func TestUncertainSendFailure(t *testing.T) {
	tr := mustTranslator(t, "en")
	long := strings.Repeat("é", 250)
	for _, c := range []struct {
		cause error
		kind  string
	}{
		{&ConnectorError{Code: CodeWriteUncertain, Reason: long}, "ErreurEnvoiIncertain"},
		{&ConnectorError{Status: 502, Reason: "bad gateway"}, "ErreurConnecteur"},
		{fmt.Errorf("post: %w", context.DeadlineExceeded), "TimeoutError"},
		{errors.New("connection reset"), "Exception"},
	} {
		err := UncertainSendFailure(9, c.cause, tr)
		var failure *ConnectorError
		if !errors.As(err, &failure) || PublicCode(failure.code()) != CodeWriteUncertain || failure.Exit() != 4 {
			t.Fatalf("%v: %v", c.cause, err)
		}
		if !strings.Contains(failure.Reason, "#9") || !strings.Contains(failure.Reason, "("+c.kind+": ") {
			t.Errorf("%v: reason %q", c.cause, failure.Reason)
		}
	}
	err := UncertainSendFailure(9, &ConnectorError{Code: CodeWriteUncertain, Reason: long}, tr)
	if got := strings.Count(err.Error(), "é"); got != sendUncertainDetailRunes {
		t.Errorf("the detail keeps %d characters, want %d", got, sendUncertainDetailRunes)
	}
	if !utf8.ValidString(err.Error()) {
		t.Error("the detail is cut inside a character")
	}
}

// TestJournalKindsKeepTeamsWithoutConnector is the #724 fallback: a channel whose connector is not known writes the
// historical Microsoft 365 kinds, never a kind with an empty name ("-chat").
func TestJournalKindsKeepTeamsWithoutConnector(t *testing.T) {
	if got := SendJournalKind("", TargetChat, false); got != SendJournalChat {
		t.Errorf("chat without connector: %q", got)
	}
	if got := ReactJournalKind(""); got != "teams-reaction" {
		t.Errorf("reaction without connector: %q", got)
	}
	if got := ReactJournalUncertainKind("whatsapp"); got != "whatsapp-reaction-incertain" {
		t.Errorf("uncertain reaction of whatsapp: %q", got)
	}
}
