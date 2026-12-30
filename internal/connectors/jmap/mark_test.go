package jmap

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func TestSetMarkAlreadyAndToggle(t *testing.T) {
	emFlagged := sampleEmail("M1", "T1", "mb-inbox", "2026-01-15T09:00:00Z", "Flagged")
	emFlagged.Keywords["$flagged"] = true
	tapeAlready := contracttest.NewTape(
		sessionExchange(),
		getEmailsExchange("s1", []jmapEmail{emFlagged}),
	)
	c, _ := openTestConnector(t, baseTestSettings(false), tapeAlready)
	auth, err := core.AuthorizeMark(1, Name, "jmap:M1", c.tr)
	if err != nil {
		t.Fatalf("AuthorizeMark: %v", err)
	}
	receipt, err := c.SetMark(context.Background(), auth, core.MarkWrite{
		MessageRef: "jmap:M1",
		Kind:       core.MarkFlag,
	})
	if err != nil || !receipt.Already {
		t.Fatalf("expected Already=true without write, got %+v, %v", receipt, err)
	}
	if len(tapeAlready.Requests()) != 2 {
		t.Fatalf("expected only 2 read requests, got %d", len(tapeAlready.Requests()))
	}

	c2, _ := openTestConnector(t, baseTestSettings(false), contracttest.NewTape(
		sessionExchange(),
		getEmailsExchange("s1", []jmapEmail{emFlagged}),
		jsonEx(http.MethodPost, testAPIURL, true, map[string]any{
			"methodResponses": [][]any{{"Email/set", map[string]any{"updated": map[string]any{"M1": nil}}, "m0"}},
		}),
	))
	receipt2, err := c2.SetMark(context.Background(), auth, core.MarkWrite{
		MessageRef: "jmap:M1",
		Kind:       core.MarkFlag,
		Clear:      true,
	})
	if err != nil || receipt2.Already {
		t.Fatalf("expected Clear to write, got %+v, %v", receipt2, err)
	}
}

func TestSetMarkRejectsUnauthorizedUnsupportedAndUncertain(t *testing.T) {
	tapeNoAuth := contracttest.NewTape()
	c, _ := openTestConnector(t, baseTestSettings(false), tapeNoAuth)
	_, err := c.SetMark(context.Background(), core.WriteAuthorization{}, core.MarkWrite{
		MessageRef: "jmap:M1",
		Kind:       core.MarkFlag,
	})
	if err == nil || len(tapeNoAuth.Requests()) != 0 {
		t.Fatalf("expected refusal with 0 HTTP calls without authorization, got err=%v calls=%d", err, len(tapeNoAuth.Requests()))
	}

	auth, err := core.AuthorizeMark(1, Name, "jmap:M1", c.tr)
	if err != nil {
		t.Fatalf("AuthorizeMark: %v", err)
	}
	_, err = c.SetMark(context.Background(), auth, core.MarkWrite{
		MessageRef: "jmap:M1",
		Kind:       core.MarkStar,
	})
	var ce *core.ConnectorError
	if !errors.As(err, &ce) || ce.Code != core.CodeUnsupportedCapability {
		t.Fatalf("expected CodeUnsupportedCapability, got %v", err)
	}

	emUnflagged := sampleEmail("M1", "T1", "mb-inbox", "2026-01-15T09:00:00Z", "Unflagged")
	c503, _ := openTestConnector(t, baseTestSettings(false), contracttest.NewTape(
		sessionExchange(),
		getEmailsExchange("s1", []jmapEmail{emUnflagged}),
		contracttest.Exchange{
			Method: http.MethodPost,
			URL:    testAPIURL,
			Status: http.StatusServiceUnavailable,
			Text:   "service unavailable",
		},
	))
	_, err = c503.SetMark(context.Background(), auth, core.MarkWrite{
		MessageRef: "jmap:M1",
		Kind:       core.MarkFlag,
	})
	if !errors.As(err, &ce) || ce.Code != core.CodeWriteUncertain {
		t.Fatalf("expected CodeWriteUncertain on 503, got %v", err)
	}
}
