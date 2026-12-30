package jmap

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func TestCollectFirstPassAndIncrementalChanges(t *testing.T) {
	c, _ := openTestConnector(t, baseTestSettings(false), contracttest.NewTape(
		sessionExchange(),
		mailboxExchange(),
		identityExchange(),
		queryAndGetExchange("state-1", []jmapEmail{sampleEmail("M1", "T1", "mb-inbox", "2026-01-15T09:00:00Z", "Hello")}),
	))
	col, err := c.Collect(context.Background(), core.CollectRequest{
		Now: core.ToUTCISO(contracttest.Now),
	})
	if err != nil {
		t.Fatalf("first Collect: %v", err)
	}
	if !col.FirstPass || len(col.InitialSections) != 1 || col.InitialSections[0] != "mails" {
		t.Fatalf("expected FirstPass mails, got first=%t sections=%v", col.FirstPass, col.InitialSections)
	}
	if len(col.Messages) != 1 || col.Messages[0].Ref != "jmap:M1" {
		t.Fatalf("unexpected messages: %+v", col.Messages)
	}

	c2, _ := openTestConnector(t, baseTestSettings(false), contracttest.NewTape(
		sessionExchange(),
		mailboxExchange(),
		identityExchange(),
		changesExchange("state-2", []string{"M2"}, nil),
		getEmailsExchange("state-2", []jmapEmail{sampleEmail("M2", "T2", "mb-inbox", "2026-01-15T10:00:00Z", "Followup")}),
	))
	col2, err := c2.Collect(context.Background(), core.CollectRequest{
		Cursors: col.Cursors,
		Now:     core.ToUTCISO(contracttest.Now),
	})
	if err != nil {
		t.Fatalf("incremental Collect: %v", err)
	}
	if col2.FirstPass {
		t.Fatalf("expected FirstPass=false on incremental pass")
	}
	if len(col2.Messages) != 1 || col2.Messages[0].Ref != "jmap:M2" {
		t.Fatalf("unexpected incremental messages: %+v", col2.Messages)
	}
}

func TestCollectCannotCalculateChangesFallback(t *testing.T) {
	resumeRaw, _ := json.Marshal(resumeCursor{AccountID: "acc-1", EmailState: "expired-state"})
	seenRaw, _ := json.Marshal([]string{"jmap:M1"})
	c, _ := openTestConnector(t, baseTestSettings(false), contracttest.NewTape(
		sessionExchange(),
		mailboxExchange(),
		identityExchange(),
		jmapErrorExchange("cannotCalculateChanges", "state expired", "chg0"),
		queryAndGetExchange("state-3", []jmapEmail{
			sampleEmail("M1", "T1", "mb-inbox", "2026-01-15T09:00:00Z", "Old"),
			sampleEmail("M2", "T2", "mb-inbox", "2026-01-15T10:00:00Z", "New"),
		}),
	))
	col, err := c.Collect(context.Background(), core.CollectRequest{
		Cursors: core.ConnectorCursors{
			"mails_reprise": resumeRaw,
			"mails_vus":     seenRaw,
		},
		Now: core.ToUTCISO(contracttest.Now),
	})
	if err != nil {
		t.Fatalf("Collect fallback: %v", err)
	}
	if len(col.Warnings) == 0 {
		t.Fatalf("expected warning on expired state fallback")
	}
	if len(col.Messages) != 1 || col.Messages[0].Ref != "jmap:M2" {
		t.Fatalf("expected only unseen M2, got %+v", col.Messages)
	}
}

func TestCollectSkipsChatsAndNotesWithoutNetwork(t *testing.T) {
	c, _ := openTestConnector(t, baseTestSettings(false), contracttest.NewTape())
	for _, scope := range []core.CollectScope{core.CollectChats, core.CollectNotes} {
		col, err := c.Collect(context.Background(), core.CollectRequest{Scope: scope})
		if err != nil {
			t.Fatalf("Collect(%s): %v", scope, err)
		}
		if len(col.Messages) != 0 || len(col.Channels) != 0 {
			t.Fatalf("expected empty collection for scope %s", scope)
		}
	}
}

func jmapErrorExchange(errType, desc, callID string) contracttest.Exchange {
	raw, _ := json.Marshal(map[string]any{
		"methodResponses": [][]any{
			{"error", map[string]string{"type": errType, "description": desc}, callID},
		},
	})
	return contracttest.Exchange{
		Method: http.MethodPost,
		URL:    testAPIURL,
		Status: http.StatusOK,
		Header: map[string]string{"Content-Type": "application/json"},
		JSON:   raw,
	}
}
