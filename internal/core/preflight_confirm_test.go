package core

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"testing"
)

// calendarConfirmation is a calendar pre-flight that can be confirmed, as the tests change it.
func calendarConfirmation() AgendaConfirmation {
	return AgendaConfirmation{
		PreflightConfirmation: PreflightConfirmation{Reference: "PF-7", State: PreflightStateOpen, ExpiresAt: "2026-10-16T10:20:00Z",
			Action: PreflightActionAgenda, Commitment: CommitmentNo, Send: SendProposal, Now: preflightNow},
		Text: `agenda:{"operation":"delete"}`,
	}
}

// failureCodes is the codes of a failure, the refusals' own, or the error's.
func failureCodes(t *testing.T, err error) []string {
	t.Helper()
	var refusals *RefusalsError
	if errors.As(err, &refusals) {
		return refusalCodes(refusals.Refusals)
	}
	var failure Failure
	if !errors.As(err, &failure) {
		t.Fatalf("%v is no failure of the application", err)
	}
	return []string{failure.Block().Code}
}

func TestConfirmAgenda(t *testing.T) {
	tr := mustTranslator(t, "en")
	sealed := sha256.Sum256([]byte(`agenda:{"operation":"delete"}`))
	for _, c := range []struct {
		name   string
		change func(*AgendaConfirmation)
		want   []string // empty: confirmed
		exit   int
	}{
		{"open", func(*AgendaConfirmation) {}, nil, ExitSuccess},
		{"confirmed again", func(c *AgendaConfirmation) { c.State = PreflightStateConfirmed }, nil, ExitSuccess},
		{"text with Unix and Windows line ends and outer blanks", func(c *AgendaConfirmation) {
			c.Text = " \u3000\r\nagenda:{\"operation\":\"delete\"}\r\n\u00a0"
		}, nil, ExitSuccess},
		{"committing, under a mandate", func(c *AgendaConfirmation) {
			c.Commitment, c.CommitmentMandate = CommitmentYes, true
		}, nil, ExitSuccess},
		{"known override, nothing to override", func(c *AgendaConfirmation) {
			c.Overrides = []string{"literal_escape, unfilled_placeholder", " "}
		}, nil, ExitSuccess},
		{"over", func(c *AgendaConfirmation) { c.Now = "2026-10-16T10:20:00Z" }, []string{CodePreflightExpired}, ExitConflict},
		{"used", func(c *AgendaConfirmation) { c.State = PreflightStateConsumed }, []string{CodePreflightAlreadyUsed}, ExitGuardrail},
		{"cancelled", func(c *AgendaConfirmation) { c.State = PreflightStateCancelled }, []string{CodePreflightNotConfirmed}, ExitGuardrail},
		{"blocking alert", func(c *AgendaConfirmation) {
			c.Alerts = []PreflightAlert{{Code: CodeAgendaEventCancelled, Severity: AlertBlocking, Text: "the event is cancelled"}}
		}, []string{codeBlockingAlertSubcoded + ":" + CodeAgendaEventCancelled}, ExitGuardrail},
		{"commitment nothing allows", func(c *AgendaConfirmation) { c.Commitment = CommitmentYes }, []string{CodeCommitmentWithoutMandate}, ExitGuardrail},
		{"commitment, mode never, even under a mandate", func(c *AgendaConfirmation) {
			c.Commitment, c.Send, c.CommitmentMandate = CommitmentYes, SendNever, true
		}, []string{CodeCommitmentWithoutMandate}, ExitGuardrail},
		{"commitment in the calendar waits for no agreement", func(c *AgendaConfirmation) {
			c.Commitment, c.Send = CommitmentYes, SendAuto
		}, []string{CodeCommitmentWithoutMandate}, ExitGuardrail},
		{"no text", func(c *AgendaConfirmation) { c.Text = "" }, []string{"usage"}, ExitUsage},
		{"blank text, Unicode spaces included", func(c *AgendaConfirmation) { c.Text = " \u3000\u2003\u00a0\n" }, []string{"usage"}, ExitUsage},
		{"text of another action", func(c *AgendaConfirmation) { c.Text = "+like" }, []string{"usage"}, ExitUsage},
		{"prefix with another case", func(c *AgendaConfirmation) { c.Text = "Agenda:{}" }, []string{"usage"}, ExitUsage},
		{"unknown override", func(c *AgendaConfirmation) { c.Overrides = []string{"literal_escape,nonsense"} }, []string{"usage"}, ExitUsage},
		{"override of a warning", func(c *AgendaConfirmation) { c.Overrides = []string{"truncated_text"} }, []string{"usage"}, ExitUsage},
		{"over, before the text is read", func(c *AgendaConfirmation) {
			c.Now, c.Text, c.Overrides = "2026-10-16T10:20:00Z", "", []string{"x"}
		}, []string{CodePreflightExpired}, ExitConflict},
		{"alert, before the commitment and the text", func(c *AgendaConfirmation) {
			c.Alerts, c.Commitment, c.Text = []PreflightAlert{{Code: "a", Severity: AlertBlocking, Text: "no"}}, CommitmentYes, ""
		}, []string{codeBlockingAlertSubcoded + ":a"}, ExitGuardrail},
		{"commitment, before the text", func(c *AgendaConfirmation) { c.Commitment, c.Text = CommitmentYes, "" }, []string{CodeCommitmentWithoutMandate}, ExitGuardrail},
	} {
		confirmation := calendarConfirmation()
		c.change(&confirmation)
		bound, err := ConfirmAgenda(confirmation, tr)
		if len(c.want) == 0 {
			if err != nil {
				t.Errorf("%s: refused: %v", c.name, err)
			} else if bound.Text != `agenda:{"operation":"delete"}` || bound.Seal != hex.EncodeToString(sealed[:]) || bound.Size != 29 {
				t.Errorf("%s: bound %+v", c.name, bound)
			}
			continue
		}
		if err == nil {
			t.Errorf("%s: confirmed, want %q", c.name, c.want)
			continue
		}
		var failure Failure
		if !errors.As(err, &failure) {
			t.Errorf("%s: %v is no failure of the application", c.name, err)
			continue
		}
		if codes := failureCodes(t, err); !slices.Equal(codes, c.want) || failure.Exit() != c.exit {
			t.Errorf("%s: refused as %q (exit %d), want %q (exit %d)", c.name, codes, failure.Exit(), c.want, c.exit)
		}
		if bound != (BoundText{}) {
			t.Errorf("%s: a refusal binds %+v", c.name, bound)
		}
		checkSentence(t, c.name, err.Error())
	}
}

func TestConfirmAgendaReasons(t *testing.T) {
	tr := mustTranslator(t, "en")
	confirmation := calendarConfirmation()
	confirmation.Text = "hello"
	_, err := ConfirmAgenda(confirmation, tr)
	if err == nil || !strings.Contains(err.Error(), "PF-7") || !strings.Contains(err.Error(), "agenda confirm") {
		t.Errorf("the text of another action is not told with its reference: %v", err)
	}
	confirmation = calendarConfirmation()
	confirmation.Overrides = []string{"nonsense, other"}
	_, err = ConfirmAgenda(confirmation, tr)
	if err == nil || !strings.Contains(err.Error(), "nonsense, other") || !strings.Contains(err.Error(), "literal_escape, unfilled_placeholder") {
		t.Errorf("the unknown overrides are not told with the valid ones: %v", err)
	}
	confirmation = calendarConfirmation()
	confirmation.Alerts = []PreflightAlert{{Code: "a", Severity: AlertBlocking, Text: "first"}, {Code: "b", Severity: AlertBlocking, Text: "second"}}
	_, err = ConfirmAgenda(confirmation, tr)
	var refusals *RefusalsError
	if !errors.As(err, &refusals) || len(refusals.Refusals) != 2 || err.Error() != "first" || refusals.Refusals[1].Reason != "second" {
		t.Errorf("every blocking alert is not told, the first one first: %v", err)
	}
}

func TestConfirmsNatively(t *testing.T) {
	good := ConfirmFacts{Action: PreflightActionAgenda, ChannelType: ChannelAgenda, Text: "agenda:{}", Readable: true}
	for _, c := range []struct {
		name   string
		change func(*ConfirmFacts)
		want   bool
	}{
		{"calendar", func(*ConfirmFacts) {}, true},
		{"calendar, channel not in the database", func(f *ConfirmFacts) { f.ChannelType = "" }, true},
		{"calendar, a seen note", func(f *ConfirmFacts) { f.Seen = "read the invitation" }, true},
		{"message", func(f *ConfirmFacts) { f.Action = PreflightActionMessage }, false},
		{"reaction", func(f *ConfirmFacts) { f.Action = PreflightActionReaction }, false},
		{"mail", func(f *ConfirmFacts) { f.Action = PreflightActionMail }, false},
		{"no action", func(f *ConfirmFacts) { f.Action = "" }, false},
		{"a mail operation", func(f *ConfirmFacts) { f.MailOperation = MailReply }, false},
		{"a file to read", func(f *ConfirmFacts) { f.FilePath = "note.txt" }, true},
		{"a file path that is no UTF-8", func(f *ConfirmFacts) { f.FilePath = "\xff" }, false},
		{"a mode or a context Python reads differently", func(f *ConfirmFacts) { f.Readable = false }, false},
		{"a one-to-one chat to read again", func(f *ConfirmFacts) { f.ChannelType = "chat_1a1" }, false},
		{"a group chat to read again", func(f *ConfirmFacts) { f.ChannelType = "chat_groupe" }, false},
		{"a mail conversation to read again", func(f *ConfirmFacts) { f.ChannelType = ChannelMail }, false},
		{"a text that is no UTF-8", func(f *ConfirmFacts) { f.Text = "agenda:\xff" }, false},
		{"a text with a NUL", func(f *ConfirmFacts) { f.Text = "agenda:\x00" }, false},
		{"a seen note that is no UTF-8", func(f *ConfirmFacts) { f.Seen = "\xc3" }, false},
		{"a seen note with a NUL", func(f *ConfirmFacts) { f.Seen = "a\x00b" }, false},
	} {
		facts := good
		c.change(&facts)
		if got := ConfirmsNatively(facts); got != c.want {
			t.Errorf("%s: native %v, want %v", c.name, got, c.want)
		}
	}
	if ConfirmsNatively(ConfirmFacts{}) {
		t.Error("nothing known is answered natively")
	}
}

func TestParsePreflightMode(t *testing.T) {
	seven := int64(7)
	for _, c := range []struct {
		stored string
		want   PreflightModeFacts
		ok     bool
	}{
		{"", PreflightModeFacts{}, true},
		{"null", PreflightModeFacts{}, true},
		{"{}", PreflightModeFacts{}, true},
		{`{"envoi": "proposition", "mandat_id": 7}`, PreflightModeFacts{Send: SendProposal, CommitmentMandateID: &seven}, true},
		{`{"envoi": "auto", "mandat_id": 3, "engagement_mandat_id": 7}`, PreflightModeFacts{Send: SendAuto, CommitmentMandateID: &seven}, true},
		{`{"envoi": "auto", "mandat_id": 3, "engagement_mandat_id": null}`, PreflightModeFacts{Send: SendAuto}, true},
		{`{"envoi": "auto", "mandat_id": 0}`, PreflightModeFacts{Send: SendAuto}, true},
		{`{"envoi": "jamais", "mandat_id": 7}`, PreflightModeFacts{Send: SendNever}, true},
		{`{"envoi": null}`, PreflightModeFacts{}, true},
		{`[]`, PreflightModeFacts{}, false},
		{`{"envoi": 3}`, PreflightModeFacts{}, false},
		{`{"mandat_id": "7"}`, PreflightModeFacts{}, false},
		{`{"mandat_id": 7.5}`, PreflightModeFacts{}, false},
		{`{`, PreflightModeFacts{}, false},
	} {
		got, ok := ParsePreflightMode(c.stored)
		same := got.Send == c.want.Send && (got.CommitmentMandateID == nil) == (c.want.CommitmentMandateID == nil) &&
			(got.CommitmentMandateID == nil || *got.CommitmentMandateID == *c.want.CommitmentMandateID)
		if ok != c.ok || (ok && !same) {
			t.Errorf("%q: %+v %v, want %+v %v", c.stored, got, ok, c.want, c.ok)
		}
	}
}

func TestParseConfirmContext(t *testing.T) {
	for _, c := range []struct {
		stored string
		alerts []string
		ok     bool
	}{
		{"", nil, true},
		{"null", nil, true},
		{"{}", nil, true},
		{`{"other": 1}`, nil, true},
		{`{"alertes": []}`, nil, true},
		{`{"alertes": [{"code": "a", "gravite": "bloquant", "texte": "no"}, {"code": "b", "gravite": "info", "texte": "ok"}]}`,
			[]string{"a bloquant no", "b info ok"}, true},
		{`[]`, nil, false},
		{`"text"`, nil, false},
		{`{"alertes": null}`, nil, false},
		{`{"alertes": {}}`, nil, false},
		{`{"alertes": [3]}`, nil, false},
		{`{"alertes": [{"code": "a", "gravite": "bloquant"}]}`, nil, false},
		{`{"alertes": [{"code": "a", "gravite": 1, "texte": "t"}]}`, nil, false},
		{`{`, nil, false},
	} {
		_, alerts, ok := ParseConfirmContext(c.stored)
		var got []string
		for _, a := range alerts {
			got = append(got, a.Code+" "+a.Severity+" "+a.Text)
		}
		if ok != c.ok || (ok && !slices.Equal(got, c.alerts)) {
			t.Errorf("%q: %q %v, want %q %v", c.stored, got, ok, c.alerts, c.ok)
		}
	}
}

func TestStoredContextIsWrittenAsPythonWritesIt(t *testing.T) {
	stored := `{"alertes": [{"code": "a", "gravite": "info", "texte": "é <b> \u2028 \u0001"}], "n": 1.0, "k": [1, 2, {}], "z": null}`
	object, _, ok := ParseConfirmContext(stored)
	if !ok {
		t.Fatal("context not read")
	}
	got, err := PythonJSON(ObjectValue(WithSeenByAgent(object, `he said "ok"`)))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"alertes": [{"code": "a", "gravite": "info", "texte": "é <b> ` + "\u2028" + ` \u0001"}], "n": 1.0, "k": [1, 2, {}], "z": null, ` +
		`"vu_par_l_agent": "he said \"ok\""}`
	if got != want {
		t.Errorf("context written as\n%s\nwant\n%s", got, want)
	}
	if again, _ := PythonJSON(ObjectValue(WithSeenByAgent(object, ""))); strings.Contains(again, "vu_par_l_agent") {
		t.Error("an empty summary is recorded")
	}
	if empty, _ := PythonJSON(ObjectValue(NewOrderedObject())); empty != "{}" {
		t.Errorf("an empty context is written %q", empty)
	}
	replaced, _, _ := ParseConfirmContext(`{"vu_par_l_agent": "old", "b": 2}`)
	if got, _ := PythonJSON(ObjectValue(WithSeenByAgent(replaced, "new"))); got != `{"vu_par_l_agent": "new", "b": 2}` {
		t.Errorf("a summary already there is not replaced in place: %s", got)
	}
	if object.Len() != 4 {
		t.Error("the stored context was changed in place")
	}
}

func TestCancelConflictAndRace(t *testing.T) {
	tr := mustTranslator(t, "en")
	err := CancelConflict("PF-3", PreflightStateConsumed, tr)
	var failure Failure
	if !errors.As(err, &failure) || failure.Block().Code != "state_conflict" || failure.Exit() != ExitConflict ||
		!strings.Contains(err.Error(), "PF-3") || !strings.Contains(err.Error(), PreflightStateConsumed) {
		t.Errorf("a pre-flight that cannot be cancelled: %v", err)
	}
	err = PreflightAlreadyConsumed(tr)
	if codes := failureCodes(t, err); !slices.Equal(codes, []string{CodePreflightAlreadyUsed}) || !errors.As(err, &failure) ||
		failure.Exit() != ExitGuardrail {
		t.Errorf("a pre-flight used in the meantime: %v", err)
	}
	checkSentence(t, "race", err.Error())
	if !strings.Contains(ConfirmedNext("PF-7", tr), "--preflight PF-7") {
		t.Error("the next step does not name the pre-flight")
	}
	msgID := int64(42)
	if next := ConfirmedReactionNext(&msgID, "PF-3", tr); !strings.Contains(next, "react --message 42") || !strings.Contains(next, "--preflight PF-3") {
		t.Errorf("reaction next step: %q", next)
	}
	if next := ConfirmedReactionNext(nil, "PF-3", tr); !strings.Contains(next, "react --message None") {
		t.Errorf("reaction next step without message id: %q", next)
	}
}

func TestConfirmsNativelyMessage(t *testing.T) {
	good := ConfirmFacts{Action: PreflightActionMessage, ChannelType: ChannelTypeChat1a1, Text: "Hello, see you at 3pm.",
		Readable: true, SourceNative: true}
	for _, c := range []struct {
		name   string
		change func(*ConfirmFacts)
		want   bool
	}{
		{"a message on a chat Go reads", func(*ConfirmFacts) {}, true},
		{"a source Python answers for", func(f *ConfirmFacts) { f.SourceNative = false }, false},
		{"a group chat", func(f *ConfirmFacts) { f.ChannelType = ChannelTypeGroupChat }, true},
		{"a team channel", func(f *ConfirmFacts) { f.ChannelType = ChannelTypeTeam }, false},
		{"a notes channel", func(f *ConfirmFacts) { f.ChannelType = ChannelNotes }, true},
		{"a mail conversation", func(f *ConfirmFacts) { f.ChannelType = ChannelMail }, false},
		{"a channel not in the database", func(f *ConfirmFacts) { f.ChannelType = "" }, false},
		{"a file to read", func(f *ConfirmFacts) { f.FilePath = "note.txt" }, true},
		{"a mail operation", func(f *ConfirmFacts) { f.MailOperation = MailReply }, false},
		{"a disclaimer in plain ASCII", func(f *ConfirmFacts) { f.Text = "Je suis un assistant." }, true},
		{"a boundary that depends on the reading of a letter", func(f *ConfirmFacts) { f.Text = "modèle de langageé" }, false},
		{"a text that is no UTF-8", func(f *ConfirmFacts) { f.Text = "a\xff" }, false},
	} {
		facts := good
		c.change(&facts)
		if got := ConfirmsNatively(facts); got != c.want {
			t.Errorf("%s: native %v, want %v", c.name, got, c.want)
		}
	}
}

func TestConfirmsNativelyReaction(t *testing.T) {
	good := ConfirmFacts{Action: PreflightActionReaction, ChannelType: ChannelTypeChat1a1, Text: "like",
		Readable: true, SourceNative: true, ReactionNative: true}
	for _, c := range []struct {
		name   string
		change func(*ConfirmFacts)
		want   bool
	}{
		{"a reaction on a 1:1 chat Go reads", func(*ConfirmFacts) {}, true},
		{"a reaction on a group chat Go reads", func(f *ConfirmFacts) { f.ChannelType = ChannelTypeGroupChat }, true},
		{"a reaction on notes", func(f *ConfirmFacts) { f.ChannelType = ChannelNotes }, true},
		{"a reaction on a team channel", func(f *ConfirmFacts) { f.ChannelType = ChannelTypeTeam }, false},
		{"a reaction on a mail conversation", func(f *ConfirmFacts) { f.ChannelType = ChannelMail }, false},
		{"a reaction whose active connector is Python's", func(f *ConfirmFacts) { f.ReactionNative = false }, false},
		{"a reaction whose channel source is Python's", func(f *ConfirmFacts) { f.SourceNative = false }, false},
		{"a reaction from a file", func(f *ConfirmFacts) { f.FilePath = "react.txt" }, true},
		{"a reaction with non-UTF-8 text", func(f *ConfirmFacts) { f.Text = "\xff" }, false},
		{"a reaction with unreadable context", func(f *ConfirmFacts) { f.Readable = false }, false},
	} {
		facts := good
		c.change(&facts)
		if got := ConfirmsNatively(facts); got != c.want {
			t.Errorf("%s: native %v, want %v", c.name, got, c.want)
		}
	}
}

func TestConfirmsNativelyMail(t *testing.T) {
	good := ConfirmFacts{Action: PreflightActionMail, MailOperation: MailCreate, ChannelType: ChannelMail,
		ChannelRef: NewMailChannelRef, Text: "Hello", Readable: true}
	for _, c := range []struct {
		name   string
		change func(*ConfirmFacts)
		want   bool
	}{
		{"new mail on mail-nouveau even without native source", func(*ConfirmFacts) {}, true},
		{"reply mail with native mail source", func(f *ConfirmFacts) { f.MailOperation, f.ChannelRef, f.MailSourceNative = MailReply, "conv-1", true }, true},
		{"reply mail with Python source", func(f *ConfirmFacts) { f.MailOperation, f.ChannelRef, f.MailSourceNative = MailReply, "conv-1", false }, false},
		{"owner mail with native mail source", func(f *ConfirmFacts) { f.MailOperation, f.ChannelRef, f.MailSourceNative = "", "conv-1", true }, true},
		{"owner mail with Python source", func(f *ConfirmFacts) { f.MailOperation, f.ChannelRef, f.MailSourceNative = "", "conv-1", false }, false},
		{"mail with boundary-dependent disclaimer", func(f *ConfirmFacts) { f.Text = "modèle de langageé" }, false},
		{"unreadable context", func(f *ConfirmFacts) { f.Readable = false }, false},
	} {
		facts := good
		c.change(&facts)
		if got := ConfirmsNatively(facts); got != c.want {
			t.Errorf("%s: native %v, want %v", c.name, got, c.want)
		}
	}
}
