package main

import (
	"context"
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

type windowReader struct {
	core.ConnectorRead
	query core.ChatQuery
}

func (r *windowReader) ReadChat(_ context.Context, query core.ChatQuery) ([]core.SourceMessage, error) {
	r.query = query
	return []core.SourceMessage{{Ref: "sl:C_1:1"}}, nil
}

func TestReadMessageAtSourceBoundsBothEndsOfTheWindow(t *testing.T) {
	reader := &windowReader{}
	found, err := readMessageAtSource(context.Background(), nativeRead{}, reader,
		&store.PreflightChannel{Ref: "sl:C_1", Type: core.ChannelTypeChat1a1},
		store.MessageSourceRow{MessageRef: "sl:C_1:1", ReceivedAt: "2026-01-15T08:00:00Z"})
	if err != nil || found == nil {
		t.Fatalf("found=%v err=%v", found, err)
	}
	if reader.query.After != "2026-01-15T07:59:59Z" || reader.query.Until != "2026-01-15T08:00:01Z" {
		t.Fatalf("query = %+v", reader.query)
	}
}
