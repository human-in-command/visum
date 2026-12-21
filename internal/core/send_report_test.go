// Tests of the report of an automatic send: its text, its preview, where it went and the link of the send.

package core

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestComposeSendReport(t *testing.T) {
	tr := mustTranslator(t, "en")
	at := time.Date(2026, 10, 16, 9, 42, 0, 0, time.UTC)
	text := ComposeSendReport(SendReportText{SendID: 7, MandateID: 3, Answered: "Could   you\nsend it?",
		Sent: strings.Repeat("x", 600), At: at, Location: time.UTC}, tr)
	lines := strings.Split(text, "\n")
	if len(lines) != 5 {
		t.Fatalf("lines %q", lines)
	}
	if !strings.Contains(lines[1], "To: ? — ? — 2026-10-16T09:42+00:00") {
		t.Errorf("an unknown recipient and channel read ?: %q", lines[1])
	}
	if !strings.Contains(lines[2], `"Could you send it?"`) {
		t.Errorf("the message answered is flattened: %q", lines[2])
	}
	if got := len([]rune(strings.TrimSuffix(strings.TrimPrefix(lines[3], `Sent: "`), `"`))); got != reportSentPreview {
		t.Errorf("the text sent is cut at %d, got %d", reportSentPreview, got)
	}
	if !strings.Contains(lines[4], "mandate revoke 3") {
		t.Errorf("how to stop names the mandate: %q", lines[4])
	}
}

// TestSendPreview: the preview of the send keeps the space before the ellipsis, unlike the memory preview.
func TestSendPreview(t *testing.T) {
	if got := SendPreview("ab cd", 4); got != "ab …" {
		t.Errorf("SendPreview = %q", got)
	}
	if got := PreviewText("ab cd", 4); got != "ab…" {
		t.Errorf("PreviewText = %q", got)
	}
	if got := SendPreview("  short  ", 10); got != "short" {
		t.Errorf("SendPreview = %q", got)
	}
}

func TestSendReportValueSent(t *testing.T) {
	for _, c := range []struct {
		name   string
		report SendReport
		keys   []string
	}{
		{"bridge", SendReport{Phase: "adoption", AfterEach: true, Sent: &SentReport{Bridge: true, Thread: 42,
			ThreadRef: "42", Message: IntValue(9)}},
			[]string{"phase", "apres_chaque", "quotidien", "envoye", "canal_fil", "canal_msg"}},
		{"notes", SendReport{Phase: "adoption", AfterEach: true, Sent: &SentReport{NotesSendID: 5}},
			[]string{"phase", "apres_chaque", "quotidien", "envoye", "notes_envoi"}},
		{"not sent", SendReport{Phase: "adoption", AfterEach: true, Error: "bridge down"},
			[]string{"phase", "apres_chaque", "quotidien", "envoye", "erreur"}},
	} {
		value := SendReportValue(&c.report)
		if got := value.Object.Keys(); !reflect.DeepEqual(got, c.keys) {
			t.Errorf("%s: keys %v", c.name, got)
		}
		if sent, _ := value.Object.Get("envoye"); sent.Bool != (c.report.Sent != nil) {
			t.Errorf("%s: envoye %v", c.name, sent.Bool)
		}
	}
}

func TestSentReportLinkValue(t *testing.T) {
	for want, sent := range map[string]SentReport{
		"0042/9":    {Bridge: true, Thread: 42, ThreadRef: "0042", Message: IntValue(9)},
		"42/m-1":    {Bridge: true, Thread: 42, ThreadRef: "42", Message: StringValue("m-1")},
		"42/None":   {Bridge: true, Thread: 42, ThreadRef: "42", Message: NullValue()},
		"notes/317": {NotesSendID: 317},
	} {
		if got := sent.LinkValue(); got != want {
			t.Errorf("LinkValue = %q, want %q", got, want)
		}
	}
}
