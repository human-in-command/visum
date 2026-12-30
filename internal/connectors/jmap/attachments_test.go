package jmap

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func TestListAndReadAttachment(t *testing.T) {
	em := sampleEmail("M1", "T1", "mb-inbox", "2026-01-15T09:00:00Z", "Invoice")
	em.Attachments = []jmapBodyPart{
		{BlobID: "B1", Name: "quote.pdf", Type: "application/pdf", Size: 5},
	}
	c, _ := openTestConnector(t, baseTestSettings(false), contracttest.NewTape(
		sessionExchange(),
		getEmailsExchange("s1", []jmapEmail{em}),
		getEmailsExchange("s1", []jmapEmail{em}),
		contracttest.Exchange{
			Method: http.MethodGet,
			URL:    "https://api.fastmail.com/jmap/download/acc-1/B1/quote.pdf?type=application%2Fpdf",
			Status: http.StatusOK,
			Header: map[string]string{"Content-Type": "application/pdf"},
			Text:   "hello",
		},
	))

	files, err := c.ListAttachments(context.Background(), "jmap:M1")
	if err != nil {
		t.Fatalf("ListAttachments: %v", err)
	}
	if len(files) != 1 || files[0].ID != "B1" || files[0].Name != "quote.pdf" {
		t.Fatalf("unexpected files: %+v", files)
	}

	att, err := c.ReadAttachment(context.Background(), core.AttachmentQuery{
		MessageRef: "jmap:M1",
		FileID:     "B1",
	})
	if err != nil {
		t.Fatalf("ReadAttachment: %v", err)
	}
	if att.Name != "quote.pdf" || att.Type != "application/pdf" || string(att.Content) != "hello" {
		t.Fatalf("unexpected attachment content: %+v", att)
	}
}

func TestReadAttachmentRejectsMissingOrOversized(t *testing.T) {
	em := sampleEmail("M1", "T1", "mb-inbox", "2026-01-15T09:00:00Z", "Big")
	em.Attachments = []jmapBodyPart{
		{BlobID: "B-BIG", Name: "huge.bin", Type: "application/octet-stream", Size: 30 << 20},
	}
	c, _ := openTestConnector(t, baseTestSettings(false), contracttest.NewTape(
		sessionExchange(),
		getEmailsExchange("s1", []jmapEmail{em}),
		getEmailsExchange("s1", []jmapEmail{em}),
	))

	_, err := c.ReadAttachment(context.Background(), core.AttachmentQuery{
		MessageRef: "jmap:M1",
		FileID:     "B-OTHER",
	})
	var ce *core.ConnectorError
	if !errors.As(err, &ce) || ce.Code != core.CodeExternal || ce.Status != 404 {
		t.Fatalf("expected 404 CodeExternal for missing blobId, got %v", err)
	}

	_, err = c.ReadAttachment(context.Background(), core.AttachmentQuery{
		MessageRef: "jmap:M1",
		FileID:     "B-BIG",
	})
	if !errors.As(err, &ce) || ce.Code != core.CodeExternal {
		t.Fatalf("expected CodeExternal for oversized attachment, got %v", err)
	}
}
