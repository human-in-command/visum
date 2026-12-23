// One mail never stops an account: a mail too large to fetch whole enters cut, an unreadable one is set aside as a gap,
// and only a failure of the exchange stops the pass. No network, no server: the answers are given.

package imap

import (
	"bufio"
	"context"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"

	"github.com/human-in-command/visum/internal/core"
)

type scriptedIMAP struct {
	asked   []string
	answers []scriptedAnswer
}

type scriptedAnswer struct {
	kind  string
	lines []imapLine
	err   error
}

func (s *scriptedIMAP) run(args ...imapArg) (imapStatus, []imapLine, error) {
	s.asked = append(s.asked, renderArgs(args))
	answer := s.answers[0]
	s.answers = s.answers[1:]
	return imapStatus{kind: answer.kind}, answer.lines, answer.err
}

func sizeAnswer(size int) scriptedAnswer {
	return scriptedAnswer{kind: "OK", lines: []imapLine{{text: `* 1 FETCH (UID 7 FLAGS (\Flagged) INTERNALDATE ` +
		`"02-Jan-2026 10:00:00 +0000" RFC822.SIZE ` + strconv.Itoa(size) + `)`}}}
}

func bodyAnswer(body string) scriptedAnswer {
	return scriptedAnswer{kind: "OK", lines: []imapLine{{text: `* 1 FETCH (UID 7 BODY[]<0> {1})`,
		literals: [][]byte{[]byte(body)}}}}
}

var oversizeAnswer = scriptedAnswer{kind: "OK", lines: []imapLine{{text: `* 1 FETCH (UID 7 BODY[] {99})`, oversize: true}}}

var refusedAnswer = scriptedAnswer{kind: "NO"}

func TestFetchBounded(t *testing.T) {
	const size, whole, start, header = "UID FETCH 7 (FLAGS INTERNALDATE RFC822.SIZE)", "UID FETCH 7 (FLAGS RFC822)",
		"UID FETCH 7 (FLAGS BODY.PEEK[]<0.1048576>)", "UID FETCH 7 (FLAGS BODY.PEEK[HEADER])"
	large := maxIMAPLiteralBytes + 1
	cases := []struct {
		name    string
		answers []scriptedAnswer
		asked   []string
		body    string
		cut     bool
		fails   error
	}{
		{"small", []scriptedAnswer{sizeAnswer(10), bodyAnswer("whole")}, []string{size, whole}, "whole", false, nil},
		{"large", []scriptedAnswer{sizeAnswer(large), bodyAnswer("start")}, []string{size, start}, "start", true, nil},
		{"no partial fetch", []scriptedAnswer{sizeAnswer(large), refusedAnswer, bodyAnswer("headers")},
			[]string{size, start, header}, "headers", true, nil},
		{"partial ignored", []scriptedAnswer{sizeAnswer(large), oversizeAnswer, bodyAnswer("headers")},
			[]string{size, start, header}, "headers", true, nil},
		{"size understated", []scriptedAnswer{sizeAnswer(10), oversizeAnswer, bodyAnswer("start")},
			[]string{size, whole, start}, "start", true, nil},
		{"headers too large", []scriptedAnswer{sizeAnswer(large), oversizeAnswer, oversizeAnswer},
			[]string{size, start, header}, "", true, errMailUnreadable},
		{"expunged", []scriptedAnswer{{kind: "OK"}}, []string{size}, "", false, errUIDStale},
		{"refused", []scriptedAnswer{refusedAnswer, refusedAnswer}, []string{size, "UID FETCH 7 (INTERNALDATE)"}, "", false,
			errFetchRefused},
		{"cut off", []scriptedAnswer{sizeAnswer(large), {err: io.ErrUnexpectedEOF}}, []string{size, start}, "", true,
			io.ErrUnexpectedEOF},
	}
	for _, c := range cases {
		server := &scriptedIMAP{answers: c.answers}
		got, err := fetchBounded(server.run, "7", fetchMailArgs("7"))
		if !errors.Is(err, c.fails) || string(got.raw) != c.body || got.cut != c.cut ||
			!slices.Equal(server.asked, c.asked) {
			t.Errorf("%s: got %q cut=%v err=%v asked=%q", c.name, got.raw, got.cut, err, server.asked)
		}
		if c.cut && !slices.Equal(got.flags, []string{`\Flagged`}) {
			t.Errorf("%s: flags %v", c.name, got.flags)
		}
	}
}

// The literal over the limit is dropped and the exchange stays in step.
func TestAnOversizeLiteralIsDiscarded(t *testing.T) {
	n := maxIMAPLiteralBytes + 1
	stream := "* 1 FETCH (UID 7 RFC822 {" + strconv.Itoa(n) + "}\r\n" + strings.Repeat("x", n) + ")\r\nA0001 OK done\r\n"
	cli := &imapClient{r: bufio.NewReader(strings.NewReader(stream))}
	status, lines, err := cli.collectUntilTag(context.Background(), "A0001")
	if err != nil || status.kind != "OK" || len(lines) != 1 || !lines[0].oversize || len(lines[0].literals) != 0 {
		t.Fatalf("status %v lines %d err %v", status, len(lines), err)
	}
}

const cutHead = "From: ida@example.com\r\nSubject: big\r\nContent-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\n"

func TestACutMailKeepsItsStartAndSaysSo(t *testing.T) {
	a := &Adapter{tr: cutTranslator(t), clock: contracttest.Clock{}}
	cases := map[string]string{
		"plain":            "Content-Type: text/plain\r\n\r\nfirst words",
		"base64":           "Content-Type: text/plain\r\nContent-Transfer-Encoding: base64\r\n\r\nZmlyc3Qgd29yZHMgb2YgaXQ",
		"quoted-printable": "Content-Type: text/plain\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\nfirst words=C",
	}
	for name, part := range cases {
		msg, err := a.parseFetched("INBOX:7", fetchedMail{raw: []byte(cutHead + part), cut: true, size: 30 << 20})
		if err != nil || !strings.HasPrefix(msg.Body, "first words") || msg.Subject != "big" {
			t.Errorf("%s: %q %v", name, msg.Body, err)
		}
		if notice := a.cutNotice(30 << 20); !strings.HasSuffix(msg.Body, notice) {
			t.Errorf("%s: the body does not say it is cut: %q", name, msg.Body)
		}
	}
	headers, err := a.parseFetched("INBOX:7", fetchedMail{raw: []byte("Subject: big\r\n\r\n"), cut: true, size: 30 << 20})
	if err != nil || headers.Body != a.cutNotice(30<<20) {
		t.Errorf("headers only: %q %v", headers.Body, err)
	}
}

func TestOneMailDoesNotStopTheFolder(t *testing.T) {
	a := &Adapter{tr: cutTranslator(t), clock: contracttest.Clock{}}
	good := []byte("From: ida@example.com\r\nSubject: s\r\n\r\nhello")
	fetch := func(uid int) (fetchedMail, error) {
		switch uid {
		case 1:
			return fetchedMail{internal: "02-Jan-2026 10:00:00 +0000"}, errMailUnreadable
		case 2:
			return fetchedMail{raw: []byte("not a mail")}, nil
		}
		return fetchedMail{raw: good}, nil
	}
	read, err := a.readFolderMails("INBOX", "INBOX;UIDVALIDITY=1", []int{1, 2, 3}, fetch)
	if err != nil {
		t.Fatal(err)
	}
	if len(read.messages) != 1 || !slices.Equal(read.seen, []int{1, 2, 3}) || len(read.warnings) != 2 ||
		!strings.Contains(read.warnings[0], "INBOX;UIDVALIDITY=1:1") {
		t.Fatalf("got %+v", read)
	}
	want := core.CollectionGap{Channel: "INBOX", Reason: core.GapUnreadableMessage,
		From: "2026-01-02T10:00:00Z", To: "2026-01-02T10:00:00Z"}
	if len(read.gaps) != 2 || read.gaps[0] != want || !core.ValidGapReason(read.gaps[1].Reason) {
		t.Fatalf("gaps %+v", read.gaps)
	}
	lost := func(int) (fetchedMail, error) { return fetchedMail{}, io.ErrUnexpectedEOF }
	if _, err := a.readFolderMails("INBOX", "INBOX", []int{1}, lost); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("a lost connection must stop the pass: %v", err)
	}
}

func cutTranslator(t *testing.T) *core.Translator {
	t.Helper()
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

// A mail the server refuses to give is a gap of its own, and the pass goes on to the next ones.
func TestARefusedMailIsSetAsideAsAGap(t *testing.T) {
	a := &Adapter{tr: cutTranslator(t), clock: contracttest.Clock{}}
	fetch := func(uid int) (fetchedMail, error) {
		if uid < 3 {
			return fetchedMail{internal: "02-Jan-2026 10:00:00 +0000"}, errFetchRefused
		}
		return fetchedMail{raw: []byte("Subject: s\r\n\r\nhello")}, nil
	}
	read, err := a.readFolderMails("INBOX", "INBOX", []int{1, 2, 3}, fetch)
	if err != nil {
		t.Fatal(err)
	}
	if len(read.messages) != 1 || !slices.Equal(read.seen, []int{1, 2, 3}) || len(read.gaps) != 2 ||
		read.gaps[0].Reason != core.GapUnreadableMessage {
		t.Fatalf("got %+v", read)
	}
	if strings.Contains(read.warnings[0], a.tr.T("msg.imap_connecteur.uid_stale")) ||
		!strings.Contains(read.warnings[0], "refused") {
		t.Errorf("warning: %q", read.warnings[0])
	}
}

// A refused mail is still dated, so that its gap covers it.
func TestARefusedMailIsDated(t *testing.T) {
	dated := scriptedAnswer{kind: "OK", lines: []imapLine{{text: `* 1 FETCH (UID 7 INTERNALDATE ` +
		`"02-Jan-2026 10:00:00 +0000")`}}}
	server := &scriptedIMAP{answers: []scriptedAnswer{refusedAnswer, dated}}
	got, err := fetchBounded(server.run, "7", fetchMailArgs("7"))
	if !errors.Is(err, errFetchRefused) || got.internal != "02-Jan-2026 10:00:00 +0000" ||
		server.asked[1] != "UID FETCH 7 (INTERNALDATE)" {
		t.Errorf("got %+v %v %q", got, err, server.asked)
	}
}
