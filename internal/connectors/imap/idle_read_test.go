// The network delay of a read runs while nothing arrives, not over the whole of an answer. No network: the source and
// its deadline are given.

package imap

import (
	"bufio"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

type trickle struct {
	left     *strings.Reader
	armed    int
	reads    int
	deadline time.Time
}

func (s *trickle) SetReadDeadline(at time.Time) error {
	s.armed, s.deadline = s.armed+1, at
	return nil
}

func (s *trickle) Read(p []byte) (int, error) {
	s.reads++
	return s.left.Read(p[:min(len(p), 3)])
}

func TestEveryReadOfTheWireHasTheWholeDelay(t *testing.T) {
	source := &trickle{left: strings.NewReader(strings.Repeat("x", 300))}
	delay := 30 * time.Second
	read := bufio.NewReader(&idleReader{source: source, delay: func() time.Duration { return delay }})
	got, err := io.ReadAll(read)
	if err != nil || len(got) != 300 || source.reads < 100 || source.armed != source.reads {
		t.Fatalf("got %d bytes, %d reads, %d deadlines, %v", len(got), source.reads, source.armed, err)
	}
	if left := time.Until(source.deadline); left <= 29*time.Second || left > delay {
		t.Errorf("deadline in %s", left)
	}
}

func TestAnEmptyMailIsNotAMail(t *testing.T) {
	a := &Adapter{tr: cutTranslator(t)}
	for _, raw := range []string{"", "\r\n", "\r\n\r\n  "} {
		if _, err := a.parseFetched("INBOX:1", fetchedMail{raw: []byte(raw)}); err == nil {
			t.Errorf("%q entered", raw)
		}
	}
	var mail fetchedMail
	for _, text := range []string{`* 1 FETCH (UID 7 RFC822 "")`, `* 1 FETCH (UID 7 BODY[] NIL)`} {
		if _, err := mail.content(imapLine{text: text}); !errors.Is(err, errMailUnreadable) {
			t.Errorf("%q: %v", text, err)
		}
	}
	if _, err := mail.content(imapLine{text: `* 1 FETCH (FLAGS (\Seen))`}); !errors.Is(err, errUIDStale) {
		t.Errorf("flags alone: %v", err)
	}
}
