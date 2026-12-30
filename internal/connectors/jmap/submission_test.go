package jmap

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func responsesExchange(entries ...[]any) contracttest.Exchange {
	if entries == nil {
		entries = [][]any{}
	}
	return jsonEx(http.MethodPost, testAPIURL, true, map[string]any{"methodResponses": entries})
}

func identitiesExchange(identities ...map[string]any) contracttest.Exchange {
	return jsonEx(http.MethodPost, testAPIURL, false, map[string]any{
		"methodResponses": [][]any{{"Identity/get", map[string]any{"list": identities}, "id0"}},
	})
}

func draftCreatedExchange() contracttest.Exchange {
	return jsonEx(http.MethodPost, testAPIURL, false, map[string]any{
		"methodResponses": [][]any{{"Email/set", map[string]any{"created": map[string]any{"d0": map[string]any{"id": "D1"}}}, "s0"}},
	})
}

func sendPlan(t *testing.T, submission contracttest.Exchange) (core.MailReceipt, error) {
	t.Helper()
	c, tape := openTestConnector(t, baseTestSettings(true), contracttest.NewTape(
		sessionExchange(),
		mailboxExchange(),
		identityExchange(),
		identityExchange(),
		draftCreatedExchange(),
		getEmailsExchange("s1", []jmapEmail{{
			ID:         "D1",
			MailboxIDs: map[string]bool{"mb-drafts": true},
			From:       []jmapAddress{{Email: "camille.demo@example.test"}},
			To:         []jmapAddress{{Email: "alex@example.test"}},
			Subject:    "Plan",
		}}),
		submission,
	))
	auth, err := contracttest.Authorize(core.PreflightActionMail, core.WriteMailRef(core.MailCreate))
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	receipt, err := c.WriteMail(context.Background(), auth, core.MailWrite{
		Operation:  core.MailCreate,
		Subject:    "Plan",
		HTMLBody:   "<p>Hello</p>",
		Recipients: core.MailRecipients{To: []string{"alex@example.test"}},
	})
	if problems := tape.Problems(); len(problems) > 0 {
		t.Fatalf("unexpected exchanges: %v", problems)
	}
	return receipt, err
}

func TestSubmissionSucceedsWhenTheFollowUpUpdateFails(t *testing.T) {
	created := []any{"EmailSubmission/set", map[string]any{"created": map[string]any{"sub0": map[string]any{"id": "S1"}}}, "sub0"}
	for name, followUp := range map[string][]any{
		"method error":     {"error", map[string]string{"type": "serverFail"}, "sub0"},
		"partial failure":  {"error", map[string]string{"type": "serverPartialFail"}, "sub0"},
		"unreadable entry": {"Email/set"},
	} {
		t.Run(name, func(t *testing.T) {
			receipt, err := sendPlan(t, responsesExchange(created, followUp))
			if err != nil {
				t.Fatalf("the mail was submitted, got %v", err)
			}
			if receipt.MessageRef != "jmap:D1" || receipt.DraftRef != "jmap:D1" || receipt.Verified.Subject != "Plan" {
				t.Fatalf("unexpected receipt: %+v", receipt)
			}
		})
	}
}

func TestSubmissionWithoutAnOutcomeIsUncertain(t *testing.T) {
	for name, submission := range map[string]contracttest.Exchange{
		"no method response": responsesExchange(),
		"other method only":  responsesExchange([]any{"Email/set", map[string]any{}, "sub0"}),
		"neither outcome":    responsesExchange([]any{"EmailSubmission/set", map[string]any{}, "sub0"}),
		"null creation":      responsesExchange([]any{"EmailSubmission/set", map[string]any{"created": map[string]any{"sub0": nil}}, "sub0"}),
		"empty id": responsesExchange([]any{"EmailSubmission/set",
			map[string]any{"created": map[string]any{"sub0": map[string]any{"id": ""}}}, "sub0"}),
		"no outcome then error": responsesExchange(
			[]any{"EmailSubmission/set", map[string]any{}, "sub0"},
			[]any{"error", map[string]string{"type": "serverFail"}, "sub0"}),
		"partial failure": responsesExchange([]any{"error", map[string]string{"type": "serverPartialFail"}, "sub0"}),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := sendPlan(t, submission)
			var ce *core.ConnectorError
			if !errors.As(err, &ce) || ce.Code != core.CodeWriteUncertain || !core.WriteMayHaveLeft(err) {
				t.Fatalf("expected an uncertain write, got %v", err)
			}
			if ce.Leftover.DraftRef != "jmap:D1" {
				t.Fatalf("expected the draft to be named, got %+v", ce.Leftover)
			}
		})
	}
}

func TestSubmissionRefusalIsCertain(t *testing.T) {
	for name, submission := range map[string]contracttest.Exchange{
		"not created": responsesExchange([]any{"EmailSubmission/set",
			map[string]any{"notCreated": map[string]any{"sub0": map[string]any{"type": "forbiddenFrom"}}}, "sub0"}),
		"method error": responsesExchange([]any{"error", map[string]string{"type": "invalidArguments"}, "sub0"}),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := sendPlan(t, submission)
			var ce *core.ConnectorError
			if !errors.As(err, &ce) || ce.Code != core.CodeExternal || core.WriteMayHaveLeft(err) {
				t.Fatalf("expected a certain refusal, got %v", err)
			}
			if ce.Leftover.DraftRef != "jmap:D1" {
				t.Fatalf("expected the draft to be named, got %+v", ce.Leftover)
			}
		})
	}
}

func TestSetMarkRequiresAnOutcome(t *testing.T) {
	for name, c := range map[string]struct {
		answer    contracttest.Exchange
		uncertain bool
		stale     bool
	}{
		"no method response": {answer: responsesExchange(), uncertain: true},
		"neither outcome":    {answer: responsesExchange([]any{"Email/set", map[string]any{}, "m0"}), uncertain: true},
		"another mail": {answer: responsesExchange([]any{"Email/set",
			map[string]any{"updated": map[string]any{"M2": nil}}, "m0"}), uncertain: true},
		"refused": {answer: responsesExchange([]any{"Email/set",
			map[string]any{"notUpdated": map[string]any{"M1": map[string]any{"type": "forbidden"}}}, "m0"})},
		"not found": {answer: responsesExchange([]any{"Email/set",
			map[string]any{"notUpdated": map[string]any{"M1": map[string]any{"type": "notFound"}}}, "m0"}), stale: true},
	} {
		t.Run(name, func(t *testing.T) {
			connector, _ := openTestConnector(t, baseTestSettings(false), contracttest.NewTape(
				sessionExchange(),
				getEmailsExchange("s1", []jmapEmail{sampleEmail("M1", "T1", "mb-inbox", "2026-01-15T09:00:00Z", "Plan")}),
				c.answer,
			))
			auth, err := core.AuthorizeMark(1, Name, "jmap:M1", connector.tr)
			if err != nil {
				t.Fatalf("AuthorizeMark: %v", err)
			}
			_, err = connector.SetMark(context.Background(), auth, core.MarkWrite{MessageRef: "jmap:M1", Kind: core.MarkFlag})
			var ce *core.ConnectorError
			if !errors.As(err, &ce) || core.WriteMayHaveLeft(err) != c.uncertain || ce.StaleReference != c.stale {
				t.Fatalf("expected uncertain=%t stale=%t, got %v", c.uncertain, c.stale, err)
			}
		})
	}
}
