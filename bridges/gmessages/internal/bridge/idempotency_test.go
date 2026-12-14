package bridge

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestIdempotencyStoreLifecycleAndZeroPII(t *testing.T) {
	now := time.Date(2026, 12, 14, 21, 0, 0, 0, time.UTC)
	storePath := filepath.Join(t.TempDir(), "state", "idempotency.json")
	store, err := NewIdempotencyStore(storePath, func() time.Time { return now })
	if err != nil {
		t.Fatalf("NewIdempotencyStore: %v", err)
	}

	req := SendRequest{
		Phone: "+33639980199",
		Text:  "CANARY_SECRET_MESSAGE_BODY_NEVER_ON_DISK",
	}
	h := HashSendPayload(req)

	outcome, rec, err := store.Begin("visum-PF-1-abc", h, "tmp-001")
	if err != nil || outcome != BeginAcquired || rec.TmpID != "tmp-001" {
		t.Fatalf("Begin = (%v, %+v, %v), want BeginAcquired", outcome, rec, err)
	}

	// Same key while in flight -> BeginInFlight.
	if out2, _, err := store.Begin("visum-PF-1-abc", h, "tmp-002"); err != nil || out2 != BeginInFlight {
		t.Fatalf("in-flight Begin = (%v, %v), want BeginInFlight", out2, err)
	}

	// Same key with different payload -> BeginConflict.
	otherHash := HashSendPayload(SendRequest{Phone: "+33639980199", Text: "Different text"})
	if out3, _, err := store.Begin("visum-PF-1-abc", otherHash, "tmp-003"); err != nil || out3 != BeginConflict {
		t.Fatalf("conflict Begin = (%v, %v), want BeginConflict", out3, err)
	}

	msgID := "5099"
	if err := store.CompleteSuccess("visum-PF-1-abc", 200, SendResult{
		ConversationID: "101",
		MessageID:      &msgID,
		TmpID:          "tmp-001",
		Status:         "sent",
		MessageStatus:  "OUTGOING_COMPLETE",
		Timestamp:      now.Format(time.RFC3339),
		Pending:        false,
	}); err != nil {
		t.Fatalf("CompleteSuccess: %v", err)
	}

	// Verify 0600 permissions and zero content/phone leakage on disk.
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(storePath)
		if err != nil {
			t.Fatalf("stat store: %v", err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("store mode = %04o, want 0600", fi.Mode().Perm())
		}
	}
	diskBytes, err := os.ReadFile(storePath)
	if err != nil {
		t.Fatalf("read store file: %v", err)
	}
	diskText := string(diskBytes)
	if strings.Contains(diskText, req.Text) || strings.Contains(diskText, req.Phone) {
		t.Errorf("idempotency store leaked message body or phone number on disk")
	}

	// Subsequent Begin replays cached result without re-acquiring.
	out4, rec4, err := store.Begin("visum-PF-1-abc", h, "tmp-004")
	if err != nil || out4 != BeginReplay || rec4.SendResult == nil || *rec4.SendResult.MessageID != "5099" {
		t.Fatalf("replay Begin = (%v, %+v, %v)", out4, rec4, err)
	}
}

func TestIdempotencyCrashRecoveryPromotesInFlightToUncertain(t *testing.T) {
	now := time.Date(2026, 12, 14, 21, 0, 0, 0, time.UTC)
	storePath := filepath.Join(t.TempDir(), "idempotency.json")

	s1, err := NewIdempotencyStore(storePath, func() time.Time { return now })
	if err != nil {
		t.Fatalf("NewIdempotencyStore s1: %v", err)
	}
	h := HashSendPayload(SendRequest{ConversationID: "101", Text: "Pending message"})
	if outcome, _, err := s1.Begin("visum-PF-2-crash", h, "tmp-crash"); err != nil || outcome != BeginAcquired {
		t.Fatalf("s1.Begin = (%v, %v)", outcome, err)
	}

	// Simulate bridge restart while key was still in_flight.
	s2, err := NewIdempotencyStore(storePath, func() time.Time { return now.Add(time.Minute) })
	if err != nil {
		t.Fatalf("NewIdempotencyStore s2: %v", err)
	}
	outcome, rec, err := s2.Begin("visum-PF-2-crash", h, "tmp-retry")
	if err != nil {
		t.Fatalf("s2.Begin: %v", err)
	}
	if outcome != BeginReplay {
		t.Fatalf("after restart outcome = %v, want BeginReplay (must never re-acquire)", outcome)
	}
	if rec.State != IdempotencyUncertain || rec.HTTPStatus != 502 || rec.ErrorBody == nil || rec.ErrorBody.Certain {
		t.Fatalf("expected uncertain state after crash recovery, got %+v", rec)
	}
}

func TestIdempotencyLookupAndRelease(t *testing.T) {
	now := time.Date(2026, 12, 14, 21, 0, 0, 0, time.UTC)
	storePath := filepath.Join(t.TempDir(), "idempotency.json")
	store, err := NewIdempotencyStore(storePath, func() time.Time { return now })
	if err != nil {
		t.Fatalf("NewIdempotencyStore: %v", err)
	}
	h := HashSendPayload(SendRequest{ConversationID: "101", Text: "Retryable pre-send"})
	if _, _, found := store.Lookup("visum-PF-rel", h); found {
		t.Fatal("expected Lookup not found for fresh key")
	}
	if outcome, _, err := store.Begin("visum-PF-rel", h, "tmp-rel"); err != nil || outcome != BeginAcquired {
		t.Fatalf("Begin = (%v, %v)", outcome, err)
	}
	if outcome, _, found := store.Lookup("visum-PF-rel", h); !found || outcome != BeginInFlight {
		t.Fatalf("Lookup in_flight = (%v, %v), want (BeginInFlight, true)", outcome, found)
	}
	if err := store.Release("visum-PF-rel"); err != nil {
		t.Fatalf("Release: %v", err)
	}
	if _, _, found := store.Lookup("visum-PF-rel", h); found {
		t.Fatal("expected key removed after Release")
	}
	if outcome, _, err := store.Begin("visum-PF-rel", h, "tmp-rel-2"); err != nil || outcome != BeginAcquired {
		t.Fatalf("Begin after Release = (%v, %v), want BeginAcquired", outcome, err)
	}
}
