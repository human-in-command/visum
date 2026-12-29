package core

import (
	"testing"
	"time"
)

func covInt64Ptr(v int64) *int64 { return &v }

func TestCanonicalUTCAndOrderSorting(t *testing.T) {
	if at, ok := canonicalUTC("2024-02-29T12:30:45Z"); !ok || at.Day() != 29 {
		t.Fatalf("leap day 2024: got %v, %t", at, ok)
	}
	for _, bad := range []string{
		"2025-02-29T00:00:00Z",
		"2026-13-01T00:00:00Z",
		"2026-00-01T00:00:00Z",
		"2026-01-01 00:00:00Z",
		"2026-01-01T24:00:00Z",
		"short",
	} {
		if _, ok := canonicalUTC(bad); ok {
			t.Errorf("canonicalUTC(%q) unexpectedly accepted", bad)
		}
	}
	t1, id1 := orderKey(TriageMessage{ID: 5, ReceivedAt: "2026-01-01T00:00:00+00:00"})
	if t1.Year() != 2026 || id1 != 5 {
		t.Errorf("non-canonical RFC3339 fallback failed: %v, %d", t1, id1)
	}
	tu, _ := orderKey(TriageMessage{ID: 6, ReceivedAt: "invalid"})
	if !tu.IsZero() {
		t.Errorf("unparseable timestamp should return zero time, got %v", tu)
	}
	msgs := []TriageMessage{
		{ID: 2, ReceivedAt: "2026-01-01T10:00:00Z"},
		{ID: 1, ReceivedAt: "2026-01-01T10:00:00Z"},
		{ID: 3, ReceivedAt: "2026-01-01T09:00:00Z"},
	}
	sortTriageMessages(msgs)
	if msgs[0].ID != 3 || msgs[1].ID != 1 || msgs[2].ID != 2 {
		t.Errorf("unexpected sorted order: %+v", msgs)
	}
}

func TestReplySenderAndCoverable(t *testing.T) {
	if got := replySender(TriageMessage{HasSender: false, FromOwner: true}); got != "titulaire" {
		t.Errorf("FromOwner fallback: got %q", got)
	}
	if got := replySender(TriageMessage{HasSender: false, FromOwner: false}); got != "" {
		t.Errorf("non-owner without sender: got %q", got)
	}
	if got := replySender(TriageMessage{HasSender: true, Sender: "assistant_presume"}); got != "assistant_presume" {
		t.Errorf("known reply sender: got %q", got)
	}
	if got := replySender(TriageMessage{HasSender: true, Sender: "someone_else"}); got != "" {
		t.Errorf("unknown reply sender: got %q", got)
	}
	open := TriageMessage{Status: "a_repondre", HasSender: true, Sender: "contact"}
	if !coverable(open, "chat_1a1") || !coverable(open, "chat_groupe") {
		t.Error("expected open message in direct/group channel to be coverable")
	}
	if coverable(open, "unsupported") {
		t.Error("unsupported channel should not be coverable")
	}
	closed := TriageMessage{Status: "traite", HasSender: true, Sender: "contact"}
	if coverable(closed, "chat_1a1") {
		t.Error("closed message should not be coverable")
	}
	reply := TriageMessage{Status: "a_repondre", FromOwner: true, HasSender: true, Sender: "titulaire"}
	if coverable(reply, "chat_1a1") {
		t.Error("reply message should not be coverable")
	}
}

func TestCoverageByReplyAndCoverage(t *testing.T) {
	base := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	iso := func(d time.Duration) string { return base.Add(d).Format("2006-01-02T15:04:05Z") }
	incoming := TriageMessage{ID: 1, Status: "a_repondre", ReceivedAt: iso(0), AuthorPersonID: covInt64Ptr(10)}

	quick := TriageMessage{ID: 2, ReceivedAt: iso(10 * time.Minute), FromOwner: true, HasSender: true, Sender: "titulaire"}
	if cause, ok := CoverageByReply(incoming, quick, "chat_1a1", nil); !ok || cause != CoverageOwnerReply {
		t.Errorf("direct owner reply: got %q, %t", cause, ok)
	}
	lateDirect := TriageMessage{ID: 3, ReceivedAt: iso(7 * 24 * time.Hour), FromOwner: true, HasSender: true, Sender: "titulaire"}
	if cause, ok := CoverageByReply(incoming, lateDirect, "conversation_mail", nil); !ok || cause != CoverageLateReply {
		t.Errorf("direct late reply: got %q, %t", cause, ok)
	}
	lateGroup := TriageMessage{ID: 4, ReceivedAt: iso(60 * time.Minute), FromOwner: true, HasSender: true, Sender: "titulaire"}
	if cause, ok := CoverageByReply(incoming, lateGroup, "chat_groupe", nil); !ok || cause != CoverageLateReply {
		t.Errorf("group late reply: got %q, %t", cause, ok)
	}
	other := TriageMessage{ID: 5, Status: "a_lire", ReceivedAt: iso(5 * time.Minute), AuthorPersonID: covInt64Ptr(20)}
	if cause, ok := CoverageByReply(incoming, quick, "canal_equipe", []TriageMessage{incoming, other, quick}); !ok || cause != CoverageGroupInterleaved {
		t.Errorf("group interleaved: got %q, %t", cause, ok)
	}
	presumed := TriageMessage{ID: 6, ReceivedAt: iso(2 * time.Minute), HasSender: true, Sender: "assistant_presume"}
	if cause, ok := CoverageByReply(incoming, presumed, "chat_1a1", nil); !ok || cause != CoverageAgentWithoutSend {
		t.Errorf("assistant_presume: got %q, %t", cause, ok)
	}
	assistant := TriageMessage{ID: 7, ReceivedAt: iso(2 * time.Minute), HasSender: true, Sender: "assistant"}
	if _, ok := CoverageByReply(incoming, assistant, "chat_1a1", nil); ok {
		t.Error("assistant reply should be ignored")
	}

	manual := incoming
	manual.StatusBy = strPtr("owner")
	manual.StatusAt = iso(20 * time.Minute)
	if _, ok := CoverageByReply(manual, quick, "chat_1a1", nil); ok {
		t.Error("manual decision newer than reply should suppress coverage")
	}

	disc := []TriageMessage{incoming, presumed, quick}
	res, ok := Coverage(incoming, disc, "chat_1a1")
	if !ok || res.Cause != CoverageOwnerReply || res.CoveringID != quick.ID {
		t.Errorf("Coverage should prefer owner_reply: got %+v, %t", res, ok)
	}
}
