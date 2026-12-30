//nolint:misspell // the internal keys and stored values are French, byte for byte
package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

type acceptedChat struct{ err error }

func (a acceptedChat) OpenChat(context.Context, core.WriteAuthorization, core.NewChatWrite) (core.NewChatReceipt, error) {
	return core.NewChatReceipt{WriteReceipt: core.WriteReceipt{Status: 201}, ChatRef: "chat-new"}, a.err
}

func deliveredNative(t *testing.T) (nativeRead, string) {
	t.Helper()
	journal := filepath.Join(t.TempDir(), "writes.log")
	t.Setenv("ASSISTANT_ECRITURES_LOG", journal)
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.OpenDepot(context.Background(), filepath.Join(t.TempDir(), "visum.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return nativeRead{rt: runtimeConfig{tr: tr, loc: time.UTC}, db: db, conf: core.DefaultINI(core.SystemLinux),
		now: time.Now()}, journal
}

func deliveredSendRun(native nativeRead, out io.Writer) (*sendRun, *sendCheck, *sendDelivery) {
	run := &sendRun{native: native, v: &leafValues{}, wantJSON: true, stdout: out, stderr: out,
		connector: &demo.Connector{}, declared: &store.PreflightFacts{},
		target: store.SendTarget{Channel: map[string]any{"id": int64(1), "systeme": "teams", "type": "chat_1a1"}}}
	return run, &sendCheck{markedText: "hello"}, &sendDelivery{kind: "teams-chat", target: "Example One",
		approval: "PF-1", reserved: store.SendReserved{SendID: 77, ProposalID: 5}}
}

func requireUncertain(t *testing.T, code int, out, reservation string) {
	t.Helper()
	got, reason := errorReason(t, decodeEnvelope(t, out))
	if code != core.ExitExternal || got != core.CodeWriteUncertain || !strings.Contains(reason, reservation) {
		t.Fatalf("exit %d code %q reason %q", code, got, reason)
	}
}

func requireJournal(t *testing.T, path, kind string) {
	t.Helper()
	text, err := os.ReadFile(path)
	if err != nil || strings.Count(string(text), "\n") != 1 || !strings.Contains(string(text), "\t"+kind+"\t") {
		t.Fatalf("one %s line expected: %q (%v)", kind, text, err)
	}
}

func TestDeliveredWriteNotRecordedIsUncertain(t *testing.T) {
	ctx := context.Background()
	for name, deliver := range map[string]func(native nativeRead, out io.Writer) int{
		"message": func(native nativeRead, out io.Writer) int {
			run, c, d := deliveredSendRun(native, out)
			run.journalAccepted(c, d)
			return run.complete(ctx, c, d, core.WriteReceipt{Status: 201}, sendReportPlan{})
		},
		"mail": func(native nativeRead, out io.Writer) int {
			run := &mailWriteRun{native: native, v: &leafValues{}, operation: core.MailCreate, wantJSON: true,
				stdout: out, stderr: out}
			d := &mailDelivery{summary: mailWriteSummary{pf: &store.MailPreflightRecord{}}}
			d.plan.channel = &store.PreflightChannelFull{ID: 1}
			return run.completeMail(ctx, d, 77, core.MailReceipt{})
		},
		"reaction": func(native nativeRead, out io.Writer) int {
			run := &reactRun{native: native, v: &leafValues{}, wantJSON: true, stdout: out, stderr: out}
			return run.completeReact(ctx, reactFacts{reaction: "like"}, &reactDelivery{sendID: 77},
				core.WriteReceipt{}, nil, false)
		},
		"calendar": func(native nativeRead, out io.Writer) int {
			call := &agendaWriteCall{agendaCall: agendaCall{native: native, v: &leafValues{}, wantJSON: true,
				stdout: out, stderr: out}, op: core.CalendarCreate}
			return call.completeCalendarWrite(ctx, &agendaDelivery{sendID: 77,
				flow: core.CalendarWriteFlow{Preflight: &core.SealedPreflight{}}}, core.CalendarReceipt{})
		},
	} {
		t.Run(name, func(t *testing.T) {
			native, journal := deliveredNative(t)
			var out bytes.Buffer
			requireUncertain(t, deliver(native, &out), out.String(), "#77")
			if _, err := os.Stat(journal); err != nil {
				t.Fatalf("the journal line comes first: %v", err)
			}
		})
	}
}

func TestFirstMessageIsJournaledBeforeItsChatIsAttached(t *testing.T) {
	for name, c := range map[string]struct {
		cause error
		kind  string
	}{
		"accepted":  {nil, "teams-chat"},
		"uncertain": {errors.New("connection lost"), "teams-chat" + core.SendJournalUncertainSuffix},
	} {
		t.Run(name, func(t *testing.T) {
			native, journal := deliveredNative(t)
			var out bytes.Buffer
			run, check, d := deliveredSendRun(native, &out)
			run.first = &firstSend{names: "Example One", people: []store.PreflightPersonRow{{ID: 2, Name: "Example One"}},
				pairTarget: &core.ChatTarget{}}
			if err := native.db.Close(); err != nil {
				t.Fatal(err)
			}
			cause := c.cause
			if cause != nil {
				cause = &core.ConnectorError{Code: core.CodeWriteUncertain, Reason: cause.Error(),
					Leftover: core.ConnectorLeftover{ChatRef: "chat-new"}}
			}
			code := run.deliverNew(context.Background(), acceptedChat{cause}, core.WriteAuthorization{}, check, d,
				sendReportPlan{})
			requireUncertain(t, code, out.String(), "#77")
			requireJournal(t, journal, c.kind)
		})
	}
}

func TestUnreadCommitmentIsOnlyAWarning(t *testing.T) {
	native, _ := deliveredNative(t)
	if err := native.db.Close(); err != nil {
		t.Fatal(err)
	}
	var warnings []string
	if sendCommitment(context.Background(), native, 77, &warnings) {
		t.Fatal("an unread commitment is not announced")
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "commitment") {
		t.Fatalf("warnings %q", warnings)
	}
}

func TestMailDeliveredWithAFailingDatabaseExitsFour(t *testing.T) {
	approvalTestEnv(t)
	body := filepath.Join(t.TempDir(), "body.txt")
	if err := os.WriteFile(body, []byte("Hello one"), 0o600); err != nil {
		t.Fatal(err)
	}
	setupCall(t, "--json", "preflight", "open", "--action", "mail", "--mail-operation", "create", "--to",
		"one@example.com", "--topic", "test", "--commitment", "no")
	setupCall(t, "--json", "preflight", "confirm", "PF-1", "--subject", "one", "--file", body)
	path := os.Getenv("ASSISTANT_DB")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(context.Background(), "CREATE TRIGGER failing_completion BEFORE UPDATE OF http ON envoi "+
		"BEGIN SELECT RAISE(ABORT, 'injected failure'); END")
	if err = errors.Join(err, db.Close()); err != nil {
		t.Fatal(err)
	}
	doc := mustCall(t, core.ExitExternal, "--json", "mail", "create", "--to", "one@example.com", "--subject", "one",
		"--file", body, "--preflight", "PF-1", "--approval", "notes 108")
	code, reason := errorReason(t, doc)
	if code != core.CodeWriteUncertain || !strings.Contains(reason, "injected failure") {
		t.Fatalf("code %q reason %q", code, reason)
	}
	if n := writeCount(t, path, "SELECT COUNT(*) FROM envoi WHERE type='mail' AND http IS NULL AND ref_message IS NULL"); n != 1 {
		t.Fatalf("the reservation is kept: %d", n)
	}
}
