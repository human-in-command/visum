package imap

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/mail"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func scriptedAppend(t *testing.T, when time.Time, atCommand, afterBody string) (string, error) {
	t.Helper()
	clientConn, serverConn := net.Pipe()
	client := &imapClient{conn: clientConn, timeout: 3 * time.Second}
	client.r = client.newReader(clientConn)
	t.Cleanup(client.close)
	command := make(chan string, 1)
	go func() {
		defer func() { _ = serverConn.Close() }()
		r := bufio.NewReader(serverConn)
		line, err := r.ReadString('\n')
		command <- line
		if err != nil || atCommand == "" {
			return
		}
		_, _ = io.WriteString(serverConn, atCommand)
		if !strings.HasPrefix(atCommand, "+") {
			return
		}
		if _, err := r.ReadString('\n'); err != nil {
			return
		}
		_, _ = io.WriteString(serverConn, afterBody)
	}()
	err := client.appendMessage(context.Background(), "Drafts", `\Draft`, when, []byte("body"))
	return <-command, err
}

func TestAppendDateIsRFC3501(t *testing.T) {
	for day, want := range map[int]string{5: `" 5-Jan-2026 10:00:00 +0000"`, 15: `"15-Jan-2026 10:00:00 +0000"`} {
		command, err := scriptedAppend(t, time.Date(2026, 1, day, 10, 0, 0, 0, time.UTC), "+ go\r\n", "A0001 OK done\r\n")
		if err != nil || !strings.Contains(command, want) {
			t.Errorf("day %d: command %q, err %v, want date %s", day, command, err, want)
		}
	}
}

func TestAppendUncertainOnlyOnceTheBodyMayHaveLeft(t *testing.T) {
	when := time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		atCommand string
		afterBody string
		code      string
		refused   bool
	}{
		"lost after body":     {atCommand: "+ go\r\n", code: core.CodeWriteUncertain},
		"lost before body":    {code: core.CodeExternal},
		"NO before body":      {atCommand: "A0001 NO refused\r\n", refused: true},
		"NO after body":       {atCommand: "+ go\r\n", afterBody: "A0001 NO refused\r\n", refused: true},
		"BAD after body":      {atCommand: "+ go\r\n", afterBody: "A0001 BAD refused\r\n", refused: true},
		"cut tagged response": {atCommand: "+ go\r\n", afterBody: "A0001 O", code: core.CodeWriteUncertain},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := scriptedAppend(t, when, tc.atCommand, tc.afterBody)
			if tc.refused {
				if !errors.Is(err, errAppendRefused) {
					t.Fatalf("got %v, want refusal", err)
				}
				return
			}
			var failure *core.ConnectorError
			if !errors.As(err, &failure) || failure.Code != tc.code {
				t.Fatalf("got %v, want %s", err, tc.code)
			}
		})
	}
}

func replyMail(headers ...string) []byte {
	lines := append([]string{
		"From: claire@partner.example",
		"To: owner@company.example",
		"Subject: Contract",
		"Date: Thu, 15 Jan 2026 10:00:00 +0000",
	}, headers...)
	return []byte(strings.Join(append(lines, "", "body", ""), "\r\n"))
}

func draftReply(t *testing.T, original []byte) mail.Header {
	t.Helper()
	srv := seedFakeServer(t)
	srv.mailboxes["INBOX"] = map[int][]byte{10: original}
	encoded, err := json.Marshal(baseIMAPSettings("brouillon"))
	if err != nil {
		t.Fatal(err)
	}
	factory := NewFactory(WithDialer(srv.dial), WithTLSConfig(srv.tlsConfigFor), WithTimeout(3*time.Second))
	conn, err := factory(connectors.Environment{
		Secrets: contracttest.Secrets{Name: string(encoded)},
		Clock:   contracttest.Clock{},
	})
	if err != nil {
		t.Fatal(err)
	}
	writer, ok := conn.(core.ConnectorMailWrite)
	if !ok {
		t.Fatal("adapter cannot write mail")
	}
	auth, err := contracttest.Authorize(core.PreflightActionMail, core.WriteMailRef(core.MailReply))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.WriteMail(context.Background(), auth, core.MailWrite{
		Operation:   core.MailReply,
		OriginalRef: "INBOX:10",
		Recipients:  core.MailRecipients{To: []string{"claire@partner.example"}},
		HTMLBody:    "<p>Reply</p>",
		DraftOnly:   true,
	}); err != nil {
		t.Fatal(err)
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	msg, err := mail.ReadMessage(strings.NewReader(string(srv.appends[len(srv.appends)-1].raw)))
	if err != nil {
		t.Fatal(err)
	}
	return msg.Header
}

func TestReplyKeepsTheReferencesChain(t *testing.T) {
	const root, mid1, mid2 = "<root@example.test>", "<mid1@example.test>", "<mid2@example.test>"
	for name, tc := range map[string]struct {
		headers []string
		want    []string
	}{
		"references":           {[]string{"References: " + root + "  " + mid1, "In-Reply-To: " + mid1}, []string{root, mid1, mid2}},
		"folded references":    {[]string{"References: " + root + "\r\n " + mid1}, []string{root, mid1, mid2}},
		"in-reply-to fallback": {[]string{"In-Reply-To: " + mid1}, []string{mid1, mid2}},
		"message id only":      {nil, []string{mid2}},
		"already last":         {[]string{"References: " + root + " " + mid2}, []string{root, mid2}},
	} {
		t.Run(name, func(t *testing.T) {
			header := draftReply(t, replyMail(append(tc.headers, "Message-ID: "+mid2)...))
			if got := strings.Fields(header.Get("References")); !slices.Equal(got, tc.want) {
				t.Errorf("References = %v, want %v", got, tc.want)
			}
			if got := header.Get("In-Reply-To"); got != mid2 {
				t.Errorf("In-Reply-To = %q, want %q", got, mid2)
			}
		})
	}
}

func TestLongReferencesAreFolded(t *testing.T) {
	ids := make([]string, 60)
	for i := range ids {
		ids[i] = "<message-" + strconv.Itoa(i) + "@example.test>"
	}
	raw, err := BuildMIME(BuildMIMEInput{ExtraHeaders: map[string]string{"References": strings.Join(ids, " ")}})
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(raw), "\r\n") {
		if len(line) > maxHeaderLineBytes {
			t.Fatalf("line of %d bytes", len(line))
		}
	}
	msg, err := mail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Fields(msg.Header.Get("References")); !slices.Equal(got, ids) {
		t.Errorf("References = %v", got)
	}
}
