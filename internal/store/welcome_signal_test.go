package store

import "testing"

// Pure test of the failed-signal rule of welcome: no database is opened.
func TestSignalFailedWithoutAWakeChannel(t *testing.T) {
	never := map[string]any{"notify_ok": nil}
	refused := map[string]any{"notify_ok": int64(0)}
	delivered := map[string]any{"notify_ok": int64(1)}

	if signalFailed(never, true) {
		t.Error("with no wake channel a wake-up never signalled is open, not failed")
	}
	if !signalFailed(refused, true) {
		t.Error("an explicit refusal stays a failure, even with no wake channel")
	}
	if signalFailed(delivered, true) || signalFailed(delivered, false) {
		t.Error("a delivered signal is never a failure")
	}
	if !signalFailed(never, false) {
		t.Error("with a wake channel, a missing notify_ok still counts as failed, as it always did")
	}
}
