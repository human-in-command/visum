// Pure tests of the write of a reaction: the HTTP classification, the uncertain answer, the journal lines, and the
// fields a reaction that went out adds to its summary.
package core

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestReactHTTPFailure(t *testing.T) {
	tr := mustTranslator(t, "en")
	for _, status := range []int{0, 200, 201, 204, 299} {
		if err := ReactHTTPFailure("demo", status, tr); err != nil {
			t.Errorf("HTTP %d fails: %v", status, err)
		}
	}
	for _, c := range []struct {
		status    int
		uncertain bool
	}{{300, false}, {404, false}, {499, false}, {500, true}, {503, true}} {
		err := ReactHTTPFailure("demo", c.status, tr)
		var failure *ConnectorError
		if !errors.As(err, &failure) || failure.Exit() != 4 || failure.Status != c.status {
			t.Fatalf("HTTP %d: %v", c.status, err)
		}
		if WriteMayHaveLeft(err) != c.uncertain {
			t.Errorf("HTTP %d: uncertain = %v, want %v", c.status, !c.uncertain, c.uncertain)
		}
		if !strings.Contains(failure.Reason, fmt.Sprintf("demo answered HTTP %d to the reaction", c.status)) {
			t.Errorf("HTTP %d: reason %q", c.status, failure.Reason)
		}
	}
}

func TestUncertainReactionFailure(t *testing.T) {
	tr := mustTranslator(t, "en")
	long := strings.Repeat("é", 250)
	for _, c := range []struct {
		cause error
		kind  string
	}{
		{&ConnectorError{Code: CodeWriteUncertain, Reason: long}, "ErreurEnvoiIncertain"},
		{ReactHTTPFailure("Graph", 502, tr), "ErreurEnvoiIncertain"},
		{&ConnectorError{Status: 502, Reason: "bad gateway"}, "ErreurConnecteur"},
		{fmt.Errorf("post: %w", context.DeadlineExceeded), "TimeoutError"},
		{errors.New("connection reset"), "Exception"},
	} {
		err := UncertainReactionFailure(9, c.cause, tr)
		var failure *ConnectorError
		if !errors.As(err, &failure) || PublicCode(failure.code()) != CodeWriteUncertain || failure.Exit() != 4 {
			t.Fatalf("%v: %v", c.cause, err)
		}
		if !strings.Contains(failure.Reason, "uncertain reaction") || !strings.Contains(failure.Reason, "#9") ||
			!strings.Contains(failure.Reason, "("+c.kind+": ") {
			t.Errorf("%v: reason %q", c.cause, failure.Reason)
		}
	}
	err := UncertainReactionFailure(9, &ConnectorError{Code: CodeWriteUncertain, Reason: long}, tr)
	if got := strings.Count(err.Error(), "é"); got != sendUncertainDetailRunes {
		t.Errorf("the detail keeps %d characters, want %d", got, sendUncertainDetailRunes)
	}
	if !utf8.ValidString(err.Error()) {
		t.Error("the detail is cut inside a character")
	}
}

func TestReactJournalLine(t *testing.T) {
	if got := ReactJournalKind("m365"); got != "teams-reaction" {
		t.Fatalf("m365 reaction kind = %q, want %q", got, "teams-reaction")
	}
	if got := ReactJournalUncertainKind("m365"); got != "teams-reaction-incertain" {
		t.Fatalf("m365 uncertain reaction kind = %q, want %q", got, "teams-reaction-incertain")
	}
	if got := ReactJournalKind("whatsapp"); got != "whatsapp-reaction" {
		t.Fatalf("whatsapp reaction kind = %q, want %q", got, "whatsapp-reaction")
	}
	if got := ReactJournalUncertainKind("whatsapp"); got != "whatsapp-reaction-incertain" {
		t.Fatalf("whatsapp uncertain reaction kind = %q, want %q", got, "whatsapp-reaction-incertain")
	}
	line, err := SendJournalLine("2026-12-21T10:11:12.345Z", ReactJournalKind("m365"), "Daniel\tOkafor",
		"declared: ok ; PF-4", "\U0001F44D")
	if err != nil {
		t.Fatal(err)
	}
	want := "2026-12-21 10:11:12Z\tteams-reaction\tDaniel Okafor\tdeclared: ok ; PF-4\t1 car.\n"
	if line != want {
		t.Errorf("line = %q, want %q", line, want)
	}
	uncertain, err := SendJournalLine("2026-12-21T10:11:12Z", ReactJournalUncertainKind("m365"), "Daniel", "- ; PF-4", "like")
	if err != nil {
		t.Fatal(err)
	}
	want = "2026-12-21 10:11:12Z\tteams-reaction-incertain\tDaniel\t- ; PF-4\t4 car.\n"
	if uncertain != want {
		t.Errorf("uncertain line = %q, want %q", uncertain, want)
	}
}

func TestReactDoneFields(t *testing.T) {
	tr := mustTranslator(t, "en")
	bare := NewOrderedObject(ReactDoneFields(ReactDone{SendID: 7, Approval: "- ; PF-4", Journal: "/j"})...)
	want := []string{"envoye", "envoi_id", "http", "parole", "journal", "message_statut"}
	if got := bare.Keys(); !reflect.DeepEqual(got, want) {
		t.Fatalf("keys %v, want %v", got, want)
	}
	if status, _ := bare.Get("http"); status.Kind != ValueNull {
		t.Errorf("no status is null, got %v", status.Kind)
	}
	if sent, _ := bare.Get("envoye"); !sent.Bool {
		t.Error("a reaction that went out is sent")
	}
	if id, _ := bare.Get("envoi_id"); id.Int != 7 {
		t.Errorf("envoi_id %d", id.Int)
	}
	if state, _ := bare.Get("message_statut"); state.Text != "inchange" { //nolint:misspell // stored value shared with Python
		t.Errorf("message_statut %q", state.Text)
	}
	full := NewOrderedObject(ReactDoneFields(ReactDone{SendID: 7, Status: 204, Approval: "declared: ok ; PF-4",
		Journal: "/j",
		Deferred: QualificationReminder([]DeferredQualification{{Kind: DeferredTopic, Identifier: "budget"}}, nil,
			tr)})...)
	want = append(want, "qualification_differee")
	if got := full.Keys(); !reflect.DeepEqual(got, want) {
		t.Fatalf("keys %v, want %v", got, want)
	}
	if status, _ := full.Get("http"); status.Int != 204 {
		t.Errorf("http %d", status.Int)
	}
}

// fakeReact is a reaction port that answers what it is told, as a connector would.
type fakeReact struct {
	receipt WriteReceipt
	err     error
	calls   int
}

func (f *fakeReact) React(_ context.Context, authorization WriteAuthorization,
	write ReactionWrite) (WriteReceipt, error) {
	f.calls++
	if err := authorization.Permit(PreflightActionReaction, write.ChatRef, nil); err != nil {
		return WriteReceipt{}, err
	}
	return f.receipt, f.err
}

var _ ConnectorReactions = (*fakeReact)(nil)

// TestReactWriteOutcome walks the write of a reaction as `cmd_reagir` settles it: the receipt's status first, then
// whether the failure may have left. A certain failure releases the reservation; any other keeps it.
func TestReactWriteOutcome(t *testing.T) {
	tr := mustTranslator(t, "en")
	preflight := &SealedPreflight{ID: 4, State: PreflightStateConfirmed, Action: PreflightActionReaction,
		ExpiresAt: "2099-01-01T00:00:00Z"}
	authorization, err := AuthorizeWrite(preflight, AuthorizedWrite{Subject: "demo", Action: PreflightActionReaction,
		TargetRef: "chat-daniel"}, "2026-12-21T10:00:00Z", tr)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name     string
		port     *fakeReact
		chatRef  string
		failed   bool
		released bool
	}{
		{"delivered", &fakeReact{receipt: WriteReceipt{Status: 204}}, "chat-daniel", false, false},
		{"no status", &fakeReact{}, "chat-daniel", false, false},
		{"refused by the system", &fakeReact{receipt: WriteReceipt{Status: 403}}, "chat-daniel", true, true},
		{"server error", &fakeReact{receipt: WriteReceipt{Status: 502}}, "chat-daniel", true, false},
		{"classified before the request", &fakeReact{err: &ConnectorError{Reason: "no route"}}, "chat-daniel", true, true},
		{"timeout", &fakeReact{err: (&ConnectorError{Code: CodeWriteUncertain, Reason: "timed out"}).
			WithContextCause(context.DeadlineExceeded)}, "chat-daniel", true, false},
		{"unclassified", &fakeReact{err: errors.New("connection reset")}, "chat-daniel", true, false},
		{"another conversation", &fakeReact{}, "chat-other", true, true},
	} {
		receipt, err := c.port.React(context.Background(), authorization,
			ReactionWrite{ChatRef: c.chatRef, MessageRef: "m-1", Reaction: "like"})
		if err == nil {
			err = ReactHTTPFailure("demo", receipt.Status, tr)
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
