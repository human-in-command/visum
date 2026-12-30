package imap

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func TestUnclosedMultipartAndRawControlByteKeepTheirParts(t *testing.T) {
	const boundary = "b1"
	for name, tc := range map[string]struct{ raw, want string }{
		"no closing boundary": {
			"--b1\r\nContent-Type: text/plain\r\n\r\nLast words", "Last words",
		},
		"raw control byte in quoted-printable": {
			"--b1\r\nContent-Type: text/plain\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\nbefore\x01after\r\n--b1--",
			"before\x01after",
		},
	} {
		got := extractMIMEParts("multipart/mixed; boundary="+boundary, "", "", []byte(tc.raw), false)
		if got.body != tc.want {
			t.Errorf("%s: body %q, want %q", name, got.body, tc.want)
		}
	}
}

type countedDeadlines struct {
	net.Conn
	writes, armed, largest int
}

func (c *countedDeadlines) SetDeadline(at time.Time) error {
	c.armed++
	return c.Conn.SetDeadline(at)
}

func (c *countedDeadlines) Write(p []byte) (int, error) {
	c.writes++
	c.largest = max(c.largest, len(p))
	return c.Conn.Write(p)
}

func TestEveryChunkOfAnAppendHasTheWholeDelay(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	conn := &countedDeadlines{Conn: clientConn}
	client := &imapClient{conn: conn, timeout: 3 * time.Second}
	client.r = client.newReader(conn)
	t.Cleanup(client.close)
	body := []byte(strings.Repeat("x", 5*imapWriteChunkBytes))
	go func() {
		defer func() { _ = serverConn.Close() }()
		r := bufio.NewReader(serverConn)
		if _, err := r.ReadString('\n'); err != nil {
			return
		}
		_, _ = io.WriteString(serverConn, "+ go\r\n")
		if _, err := io.CopyN(io.Discard, r, int64(len(body)+2)); err != nil {
			return
		}
		_, _ = io.WriteString(serverConn, "A0001 OK done\r\n")
	}()
	if err := client.appendMessage(context.Background(), "Drafts", `\Draft`, time.Unix(0, 0), body); err != nil {
		t.Fatal(err)
	}
	if conn.largest > imapWriteChunkBytes || conn.writes < 6 || conn.armed < conn.writes {
		t.Errorf("%d writes, %d deadlines, largest %d", conn.writes, conn.armed, conn.largest)
	}
}

func TestMailboxNamesAreModifiedUTF7OnTheWire(t *testing.T) {
	for name, want := range map[string]string{
		"INBOX":         "INBOX",
		"Sent Items":    "Sent Items",
		"Envoyés":       "Envoy&AOk-s",
		"Éléments":      "&AMk-l&AOk-ments",
		"~peter/台北/日本語": "~peter/&U,BTFw-/&ZeVnLIqe-",
		"Mail 📬":        "Mail &2D3c7A-",
		"R&D":           "R&-D",
		"Q&A-docs":      "Q&-A-docs",
		"Tom & Jerry":   "Tom &- Jerry",
		"R&-D":          "R&-D",
		"Envoy&AOk-s":   "Envoy&AOk-s",
		"Envoyés &AOk-": "Envoy&AOk-s &-AOk-",
	} {
		if got := encodeMailboxName(name); got != want {
			t.Errorf("%q: got %q, want %q", name, got, want)
		}
	}
	if got := examineArgs("Envoyés")[1].value; got != "Envoy&AOk-s" {
		t.Errorf("EXAMINE %q", got)
	}
}

func TestAFailedSentCopyIsAWarningOnASentMail(t *testing.T) {
	srv := seedFakeServer(t)
	srv.rejectAppend = true
	encoded, _ := json.Marshal(baseIMAPSettings("direct"))
	factory := NewFactory(WithDialer(srv.dial), WithTLSConfig(srv.tlsConfigFor), WithTimeout(3*time.Second))
	conn, err := factory(connectors.Environment{
		Secrets:    contracttest.Secrets{Name: string(encoded)},
		Clock:      contracttest.Clock{},
		Translator: cutTranslator(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	auth, _ := contracttest.Authorize(core.PreflightActionMail, core.WriteMailRef(core.MailCreate))
	receipt, err := conn.(core.ConnectorMailWrite).WriteMail(context.Background(), auth, core.MailWrite{
		Operation:  core.MailCreate,
		Recipients: core.MailRecipients{To: []string{"claire@partner.example"}},
		Subject:    "Sent copy",
		HTMLBody:   "<p>Body</p>",
	})
	if err != nil {
		t.Fatalf("a mail that left is not a failure: %v", err)
	}
	srv.mu.Lock()
	sent := len(srv.sent)
	srv.mu.Unlock()
	if sent != 1 || !slices.ContainsFunc(receipt.Warnings, func(w string) bool { return strings.Contains(w, "Sent") }) {
		t.Errorf("sent %d, warnings %q", sent, receipt.Warnings)
	}
}

func TestInternalDateComesBeforeTheDateHeader(t *testing.T) {
	a := &Adapter{tr: cutTranslator(t), clock: contracttest.Clock{}}
	readAt := core.ToUTCISO(a.clock.Now())
	const internal = "15-Jan-2026 10:00:00 +0100"
	for name, tc := range map[string]struct{ header, internal, want string }{
		"backdated header":   {"Date: Mon, 1 Jan 2001 00:00:00 +0000\r\n", internal, "2026-01-15T09:00:00"},
		"future header":      {"Date: Fri, 1 Jan 2100 00:00:00 +0000\r\n", internal, "2026-01-15T09:00:00"},
		"no internal date":   {"Date: Mon, 1 Jan 2001 00:00:00 +0000\r\n", "", "2001-01-01T00:00:00"},
		"unreadable":         {"Date: Mon, 1 Jan 2001 00:00:00 +0000\r\n", "yesterday", "2001-01-01T00:00:00"},
		"neither of the two": {"", "", strings.TrimSuffix(readAt, "Z")},
	} {
		msg, err := a.parseFetched("INBOX:1", fetchedMail{raw: []byte(tc.header + "Subject: s\r\n\r\nbody"), internal: tc.internal})
		if err != nil || !strings.HasPrefix(msg.ReceivedAt, tc.want) {
			t.Errorf("%s: %q, want %q, %v", name, msg.ReceivedAt, tc.want, err)
		}
	}
}
