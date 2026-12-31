package main

import (
	"context"
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

type movedMailSource struct{ core.ConnectorRead }

func (movedMailSource) ListAttachments(_ context.Context, ref string) ([]core.SourceFile, error) {
	if ref != "moved-ref" {
		return nil, &core.ConnectorError{Code: core.CodeExternal, StaleReference: true}
	}
	return []core.SourceFile{{Name: "note.txt", Size: 4}}, nil
}

func (movedMailSource) FindMail(context.Context, string) ([]string, error) {
	return []string{"moved-ref"}, nil
}

func (movedMailSource) ReadMail(_ context.Context, ref string) (core.SourceMessage, error) {
	return core.SourceMessage{Ref: ref}, nil
}

func TestForwardDryRunKeepsTheMovedReferenceInMemory(t *testing.T) {
	msg := &store.PreflightMessageRow{ID: 1, RefMessage: "old-ref", InternetMessageID: "<a@example.com>"}
	files, problem, _ := readForwardMailOriginal(context.Background(), pureCapabilityNative(t), movedMailSource{}, msg,
		"imap", true)
	if problem != "" || len(files) != 1 || msg.RefMessage != "moved-ref" {
		t.Errorf("files %v, problem %q, reference %q", files, problem, msg.RefMessage)
	}
}
