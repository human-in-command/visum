package core

import (
	"strings"
	"testing"
)

func TestVerifyBridgeApproval(t *testing.T) {
	message := func(change func(*BridgeMessage)) *BridgeMessage {
		m := &BridgeMessage{ThreadID: ptr("10"), Author: "owner", Content: "ok, go", CreatedAt: guardNow}
		if change != nil {
			change(m)
		}
		return m
	}
	for _, c := range []struct {
		name            string
		msg             *BridgeMessage
		channel, author string
		want            ApprovalCheck
	}{
		{"verified", message(nil), "10", "owner", ApprovalCheck{Status: ApprovalStatusVerified, Author: "owner", SaidAt: guardNow, Quote: "ok, go"}},
		{"case and blanks aside", message(func(m *BridgeMessage) { m.Author, m.ThreadID = " Owner", ptr(" 10 ") }), "10", "OWNER", ApprovalCheck{Status: ApprovalStatusVerified, Author: " Owner", SaidAt: guardNow, Quote: "ok, go"}},
		{"no message", nil, "10", "owner", ApprovalCheck{Status: ApprovalStatusNotFound}},
		{"another channel", message(func(m *BridgeMessage) { m.ThreadID = ptr("11") }), "10", "owner", ApprovalCheck{Status: ApprovalStatusNotFound}},
		{"the channel wins over the thread", message(func(m *BridgeMessage) { m.Channel = ptr("11") }), "10", "owner", ApprovalCheck{Status: ApprovalStatusNotFound}},
		{"an empty channel is another one", message(func(m *BridgeMessage) { m.Channel = ptr("") }), "10", "owner", ApprovalCheck{Status: ApprovalStatusNotFound}},
		{"no channel told", message(func(m *BridgeMessage) { m.ThreadID = nil }), "10", "owner", ApprovalCheck{Status: ApprovalStatusVerified, Author: "owner", SaidAt: guardNow, Quote: "ok, go"}},
		{"another author", message(func(m *BridgeMessage) { m.Author = "agent" }), "10", "owner", ApprovalCheck{Status: ApprovalStatusWrongAuthor, Author: "agent", SaidAt: guardNow, Quote: "ok, go"}},
		{"no author", message(func(m *BridgeMessage) { m.Author = "" }), "10", "owner", ApprovalCheck{Status: ApprovalStatusWrongAuthor, SaidAt: guardNow, Quote: "ok, go"}},
		{"nobody expected", message(func(m *BridgeMessage) { m.Author = "" }), "10", "", ApprovalCheck{Status: ApprovalStatusWrongAuthor, SaidAt: guardNow, Quote: "ok, go"}},
		{"look-alike author", message(func(m *BridgeMessage) { m.Author = "İda" }), "10", "ida", ApprovalCheck{Status: ApprovalStatusWrongAuthor, Author: "İda", SaidAt: guardNow, Quote: "ok, go"}},
	} {
		if got := VerifyBridgeApproval(c.msg, c.channel, c.author); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
	for _, c := range []struct {
		msg  BridgeMessage
		want string
	}{
		{BridgeMessage{Text: "a", Content: "b", Body: "c"}, "a"},
		{BridgeMessage{Content: "b", Body: "c"}, "b"},
		{BridgeMessage{Body: "c"}, "c"},
		{BridgeMessage{}, ""},
		{BridgeMessage{Text: strings.Repeat("é", 1000)}, strings.Repeat("é", 300)},
	} {
		if got := VerifyBridgeApproval(&c.msg, "10", "owner").Quote; got != c.want {
			t.Errorf("quote of %d characters, want %d", len([]rune(got)), len([]rune(c.want)))
		}
	}
}

func TestParseApprovalReference(t *testing.T) {
	thread := func(thread, message int64) ApprovalReference {
		return ApprovalReference{Thread: thread, Message: message}
	}
	for text, want := range map[string]ApprovalReference{
		"fil 10 msg 42":                  thread(10, 42), //nolint:misspell // reference typed in French
		"« Fil 10 msgs 44 »":             thread(10, 44), //nolint:misspell // reference typed in French
		"see thread #10, message #42":    thread(10, 42),
		"channel 10; message42 and more": thread(10, 42),
		"10/42":                          thread(10, 42),
		" 10 / 42 ":                      thread(10, 42),
		"notes 1792147841937":            {Notes: true, NotesID: "1792147841937"},
		"my Notes #42, today":            {Notes: true, NotesID: "42"},
		"notes 42 thread 10 msg 11":      thread(10, 11),
		"f\u0131l 10 msg 42, notes 7":    thread(10, 42),
	} {
		if got, ok := ParseApprovalReference(text); !ok || got != want {
			t.Errorf("ParseApprovalReference(%q) = %+v, %v, want %+v", text, got, ok, want)
		}
	}
	for _, text := range []string{
		"fil 10 msg 42\u0663", "thread 1\u0663 msg 42", "10/4\u0662", "notes 42\u0663", "thread 10 msg 42\u0663, thread 11 msg 12", "notes 7, room \u0663",
		"", "nothing", "on 16/10 around noon", "16/10/2026", "10/", "/42", "thread 10", "subthread 10 msg 42", "keynotes 42", "notes 42nd",
		"notes", "yes, go", "thread ten msg two", "99999999999999999999/1", "thread 10 message 99999999999999999999",
	} {
		if got, ok := ParseApprovalReference(text); ok {
			t.Errorf("ParseApprovalReference(%q) = %+v, want none", text, got)
		}
	}
}

func TestVerifyNotesApproval(t *testing.T) {
	note := func(change func(*NotesMessage)) *NotesMessage {
		m := &NotesMessage{ChannelType: ChannelNotes, FromOwner: true, Text: "yes, go", ReceivedAt: guardNow}
		if change != nil {
			change(m)
		}
		return m
	}
	tr := mustTranslator(t, "en")
	for _, c := range []struct {
		name   string
		msg    *NotesMessage
		status string
		reason string
	}{
		{"verified", note(nil), ApprovalStatusVerified, ""},
		{"the mark later in the text", note(func(m *NotesMessage) { m.Text = "ok " + DefaultMarkText }), ApprovalStatusVerified, ""},
		{"no message", nil, ApprovalStatusNotFound, "msg.regles.notes_no_such_message"},
		{"another channel", note(func(m *NotesMessage) { m.ChannelType = ChannelTypeChat1a1 }), ApprovalStatusWrongAuthor, "msg.regles.notes_not_in_notes_chat"},
		{"no channel", note(func(m *NotesMessage) { m.ChannelType = "" }), ApprovalStatusWrongAuthor, "msg.regles.notes_not_in_notes_chat"},
		{"not the owner", note(func(m *NotesMessage) { m.FromOwner = false }), ApprovalStatusWrongAuthor, "msg.regles.notes_not_from_owner"},
		{"sent by the application", note(func(m *NotesMessage) { m.SentByApplication = true }), ApprovalStatusWrongAuthor, "msg.regles.notes_marked_or_sent_by_app"},
		{"marked", note(func(m *NotesMessage) { m.Text = DefaultMarkText + "\nyes, go" }), ApprovalStatusWrongAuthor, "msg.regles.notes_marked_or_sent_by_app"},
		{"marked, blanks and case aside", note(func(m *NotesMessage) { m.Text = "\n \u00a0🤖  ASSISTANT yes" }), ApprovalStatusWrongAuthor, "msg.regles.notes_marked_or_sent_by_app"},
		{"marked, capital i with a dot", note(func(m *NotesMessage) { m.Text = "🤖 ASS\u0130STANT yes" }), ApprovalStatusWrongAuthor, "msg.regles.notes_marked_or_sent_by_app"},
		{"marked, small i without a dot", note(func(m *NotesMessage) { m.Text = "🤖 Ass\u0131stant ok" }), ApprovalStatusWrongAuthor, "msg.regles.notes_marked_or_sent_by_app"},
		{"marked, long s", note(func(m *NotesMessage) { m.Text = "🤖 A\u017f\u017fistant ok" }), ApprovalStatusWrongAuthor, "msg.regles.notes_marked_or_sent_by_app"},
		{"marked without a blank", note(func(m *NotesMessage) { m.Text = "🤖assistantyes" }), ApprovalStatusWrongAuthor, "msg.regles.notes_marked_or_sent_by_app"},
	} {
		got := VerifyNotesApproval(c.msg, tr)
		want := ""
		if c.reason != "" {
			want = tr.T(c.reason)
		}
		if got.Status != c.status || got.Reason != want {
			t.Errorf("%s: %q (%q), want %q (%q)", c.name, got.Status, got.Reason, c.status, want)
		}
		if c.msg != nil && (got.SaidAt != guardNow || got.Quote != c.msg.Text) {
			t.Errorf("%s: evidence lost: %+v", c.name, got)
		}
	}
}

func TestNotesAuthor(t *testing.T) {
	for _, c := range []struct {
		text string
		sent bool
		want string
	}{
		{"hi", false, notesAuthorOwner},
		{"", false, notesAuthorOwner},
		{"🤖 something else", false, notesAuthorOwner},
		{"Assistant", false, notesAuthorOwner},
		{DefaultMarkText, false, notesAuthorAssistant},
		{"hi", true, notesAuthorAssistant},
	} {
		if got := NotesAuthor(c.text, c.sent); got != c.want {
			t.Errorf("NotesAuthor(%q, %v) = %q, want %q", c.text, c.sent, got, c.want)
		}
	}
}

func TestVerifyBridgeApprovalStrict(t *testing.T) {
	bare := &BridgeMessage{Author: "owner", Content: "ok", CreatedAt: guardNow}
	if got := VerifyBridgeApprovalStrict(bare, "10", "owner", false).Status; got != ApprovalStatusVerified {
		t.Errorf("owner thread, no channel told: %s", got)
	}
	if got := VerifyBridgeApprovalStrict(bare, "11", "owner", true); got != (ApprovalCheck{Status: ApprovalStatusNotFound}) {
		t.Errorf("another thread, no channel told: %+v", got)
	}
	named := &BridgeMessage{ThreadID: ptr("11"), Author: "owner", Content: "ok", CreatedAt: guardNow}
	if got := VerifyBridgeApprovalStrict(named, "11", "owner", true).Status; got != ApprovalStatusVerified {
		t.Errorf("another thread, channel told: %s", got)
	}
}
