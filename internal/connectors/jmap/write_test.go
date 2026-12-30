package jmap

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func TestWriteMailDraftModeAndForbiddenRecipient(t *testing.T) {
	tape := contracttest.NewTape()
	c, _ := openTestConnector(t, baseTestSettings(false), tape)
	auth, err := contracttest.Authorize(core.PreflightActionMail, core.WriteMailRef(core.MailCreate))
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}

	_, err = c.WriteMail(context.Background(), auth, core.MailWrite{
		Operation:  core.MailCreate,
		Subject:    "Plan",
		Recipients: core.MailRecipients{To: []string{"alex@example.test"}},
		DraftOnly:  false,
	})
	var ce *core.ConnectorError
	if !errors.As(err, &ce) || ce.Code != core.CodeExternal {
		t.Fatalf("expected CodeExternal in draft-only mode, got %v", err)
	}
	if len(tape.Requests()) != 0 {
		t.Fatalf("expected 0 HTTP requests when draft-only mode blocks direct send")
	}

	_, err = c.WriteMail(context.Background(), auth, core.MailWrite{
		Operation:  core.MailCreate,
		Subject:    "Plan",
		Recipients: core.MailRecipients{To: []string{}},
		DraftOnly:  true,
	})
	if !errors.As(err, &ce) || ce.Code != core.CodeExternal {
		t.Fatalf("expected CodeExternal for empty primary recipient, got %v", err)
	}
	if len(tape.Requests()) != 0 {
		t.Fatalf("expected 0 HTTP requests for empty primary recipient")
	}

	_, err = c.WriteMail(context.Background(), auth, core.MailWrite{
		Operation:  core.MailCreate,
		Subject:    "Plan",
		Recipients: core.MailRecipients{To: []string{"blocked@example.test"}},
		Forbidden:  []string{"blocked@example.test"},
		DraftOnly:  true,
	})
	if !errors.As(err, &ce) || ce.Code != core.CodeExternal {
		t.Fatalf("expected CodeExternal for forbidden recipient, got %v", err)
	}
	if len(tape.Requests()) != 0 {
		t.Fatalf("expected 0 HTTP requests for forbidden recipient")
	}
}

func TestWriteMailDraftCreationAndVerificationMismatch(t *testing.T) {
	draftOK := jmapEmail{
		ID:         "D1",
		MailboxIDs: map[string]bool{"mb-drafts": true},
		From:       []jmapAddress{{Email: "camille.demo@example.test"}},
		To:         []jmapAddress{{Email: "alex@example.test"}},
		Subject:    "Plan",
	}
	c, _ := openTestConnector(t, baseTestSettings(false), contracttest.NewTape(
		sessionExchange(),
		mailboxExchange(),
		identityExchange(),
		jsonEx(http.MethodPost, testAPIURL, false, map[string]any{
			"methodResponses": [][]any{{"Email/set", map[string]any{"created": map[string]any{"d0": map[string]any{"id": "D1"}}}, "s0"}},
		}),
		getEmailsExchange("s1", []jmapEmail{draftOK}),
	))
	auth, _ := contracttest.Authorize(core.PreflightActionMail, core.WriteMailRef(core.MailCreate))
	receipt, err := c.WriteMail(context.Background(), auth, core.MailWrite{
		Operation:  core.MailCreate,
		Subject:    "Plan",
		HTMLBody:   "<p>Hello</p>",
		Recipients: core.MailRecipients{To: []string{"alex@example.test"}},
		DraftOnly:  true,
	})
	if err != nil {
		t.Fatalf("WriteMail draft: %v", err)
	}
	if receipt.DraftRef != "jmap:D1" || receipt.Verified.Subject != "Plan" {
		t.Fatalf("unexpected draft receipt: %+v", receipt)
	}

	draftMismatch := jmapEmail{
		ID:         "D2",
		MailboxIDs: map[string]bool{"mb-drafts": true},
		From:       []jmapAddress{{Email: "camille.demo@example.test"}},
		To:         []jmapAddress{{Email: "wrong@example.test"}},
		Subject:    "Plan",
	}
	c2, _ := openTestConnector(t, baseTestSettings(true), contracttest.NewTape(
		sessionExchange(),
		mailboxExchange(),
		identityExchange(),
		identityExchange(),
		jsonEx(http.MethodPost, testAPIURL, false, map[string]any{
			"methodResponses": [][]any{{"Email/set", map[string]any{"created": map[string]any{"d0": map[string]any{"id": "D2"}}}, "s0"}},
		}),
		getEmailsExchange("s1", []jmapEmail{draftMismatch}),
	))
	_, err = c2.WriteMail(context.Background(), auth, core.MailWrite{
		Operation:  core.MailCreate,
		Subject:    "Plan",
		HTMLBody:   "<p>Hello</p>",
		Recipients: core.MailRecipients{To: []string{"alex@example.test"}},
		DraftOnly:  false,
	})
	var ce *core.ConnectorError
	if !errors.As(err, &ce) || ce.Code != core.CodeExternal || ce.Leftover.DraftRef != "jmap:D2" || ce.Leftover.DraftDeleted {
		t.Fatalf("expected certain error with DraftRef=jmap:D2 and DraftDeleted=false on recipient mismatch, got %v", err)
	}
}
