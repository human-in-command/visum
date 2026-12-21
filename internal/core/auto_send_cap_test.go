// Pure unit tests for optional hourly/daily automatic-send caps (#674): default off, below cap,
// at cap, rolling window expiry (61 min ago), clearing, and the approval rule on cap changes.

package core

import (
	"strings"
	"testing"
	"time"
)

func TestCapChangeRequiresApproval(t *testing.T) {
	cases := []struct {
		name   string
		oldCap int
		newCap int
		want   bool
	}{
		{"off stays off", 0, 0, false},
		{"set from off", 0, 10, false},
		{"lower active cap", 10, 5, false},
		{"unchanged active cap", 10, 10, false},
		{"raise active cap", 10, 20, true},
		{"clear active cap to zero", 10, 0, true},
		{"clear negative behaves as zero", 5, -1, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := CapChangeRequiresApproval(tc.oldCap, tc.newCap); got != tc.want {
				t.Errorf("CapChangeRequiresApproval(%d, %d) = %v, want %v", tc.oldCap, tc.newCap, got, tc.want)
			}
		})
	}
}

func TestAutoSendCapsDefaultOff(t *testing.T) {
	now := time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC)
	tr := mustTranslator(t, "en")
	var times []string
	for i := 0; i < 50; i++ {
		times = append(times, ToUTCISO(now.Add(-time.Duration(i)*time.Minute)))
	}
	if refusals := EvaluateAutoSendCaps(AutoSendCaps{}, times, now, time.UTC, tr); len(refusals) != 0 {
		t.Fatalf("default off should never refuse, got %+v", refusals)
	}
}

func TestAutoSendCapsBelowAtAndRollingWindow(t *testing.T) {
	now := time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC)
	en := mustTranslator(t, "en")
	fr := mustTranslator(t, "fr")
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		paris = time.UTC
	}

	// Below hourly cap (2/3) and daily cap (2/10): allowed.
	twoRecent := []string{
		ToUTCISO(now.Add(-45 * time.Minute)),
		ToUTCISO(now.Add(-10 * time.Minute)),
	}
	caps := AutoSendCaps{Hourly: 3, Daily: 10}
	if refusals := EvaluateAutoSendCaps(caps, twoRecent, now, paris, en); len(refusals) != 0 {
		t.Fatalf("below cap should be allowed, got %+v", refusals)
	}

	// At hourly cap (3/3): refused with auto_send_cap_reached and local next-slot time.
	atHourly := []string{
		ToUTCISO(now.Add(-50 * time.Minute)), // oldest in 1h: frees at 14:10+1h = 15:10 UTC = 16:10+01:00
		ToUTCISO(now.Add(-30 * time.Minute)),
		ToUTCISO(now.Add(-5 * time.Minute)),
	}
	refusals := EvaluateAutoSendCaps(caps, atHourly, now, paris, en)
	if len(refusals) != 1 {
		t.Fatalf("expected 1 refusal at hourly cap, got %+v", refusals)
	}
	if refusals[0].Code != CodeAutoSendCapReached {
		t.Errorf("code = %q, want %q", refusals[0].Code, CodeAutoSendCapReached)
	}
	if ExitCode(refusals[0].Code) != ExitGuardrail {
		t.Errorf("exit = %d, want %d", ExitCode(refusals[0].Code), ExitGuardrail)
	}
	if !strings.Contains(refusals[0].Reason, "3/3") || !strings.Contains(refusals[0].Reason, "hourly") {
		t.Errorf("unexpected EN hourly reason: %q", refusals[0].Reason)
	}
	wantLocal := LocalISO(now.Add(-50*time.Minute).Add(time.Hour), paris)
	if !strings.Contains(refusals[0].Reason, wantLocal) {
		t.Errorf("EN reason %q does not contain next free slot %q", refusals[0].Reason, wantLocal)
	}

	frRefusals := EvaluateAutoSendCaps(caps, atHourly, now, paris, fr)
	if len(frRefusals) != 1 || !strings.Contains(frRefusals[0].Reason, "plafond horaire") ||
		!strings.Contains(frRefusals[0].Reason, wantLocal) {
		t.Errorf("unexpected FR hourly reason: %+v", frRefusals)
	}

	// Rolling window: a send 61 minutes ago no longer counts in the hourly window,
	// though it still counts in the 24-hour daily window.
	withExpiredHourly := []string{
		ToUTCISO(now.Add(-61 * time.Minute)),
		ToUTCISO(now.Add(-30 * time.Minute)),
		ToUTCISO(now.Add(-5 * time.Minute)),
	}
	if refusals := EvaluateAutoSendCaps(caps, withExpiredHourly, now, paris, en); len(refusals) != 0 {
		t.Fatalf("send 61 min ago should not count in hourly window, got %+v", refusals)
	}
	status := ComputeAutoSendCapStatus(caps, withExpiredHourly, now)
	if status.Hourly.Used != 2 || status.Hourly.Remaining != 1 || status.Daily.Used != 3 || status.Daily.Remaining != 7 {
		t.Errorf("unexpected rolling window status: %+v", status)
	}

	// Daily cap reached while hourly cap is still open.
	dailyTimes := []string{
		ToUTCISO(now.Add(-20 * time.Hour)),
		ToUTCISO(now.Add(-10 * time.Hour)),
		ToUTCISO(now.Add(-2 * time.Hour)),
	}
	dailyOnlyCap := AutoSendCaps{Hourly: 5, Daily: 3}
	dailyRefusals := EvaluateAutoSendCaps(dailyOnlyCap, dailyTimes, now, time.UTC, en)
	if len(dailyRefusals) != 1 || !strings.Contains(dailyRefusals[0].Reason, "daily") ||
		!strings.Contains(dailyRefusals[0].Reason, "3/3") {
		t.Fatalf("expected daily cap refusal, got %+v", dailyRefusals)
	}
	wantDailyFree := LocalISO(now.Add(-20*time.Hour).Add(24*time.Hour), time.UTC)
	if !strings.Contains(dailyRefusals[0].Reason, wantDailyFree) {
		t.Errorf("daily reason %q missing next free slot %q", dailyRefusals[0].Reason, wantDailyFree)
	}

	// Clearing caps (back to 0/off) lifts the block immediately.
	if refusals := EvaluateAutoSendCaps(AutoSendCaps{}, atHourly, now, paris, en); len(refusals) != 0 {
		t.Fatalf("cleared caps should allow sends, got %+v", refusals)
	}
}

func TestAutoSendCapLoweredBelowCurrentCount(t *testing.T) {
	now := time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC)
	tr := mustTranslator(t, "en")
	// 4 sends in the last hour, then cap lowered to 2: slot opens when the 3rd-oldest expires.
	times := []string{
		ToUTCISO(now.Add(-50 * time.Minute)),
		ToUTCISO(now.Add(-40 * time.Minute)),
		ToUTCISO(now.Add(-20 * time.Minute)), // index 4-2 = 2: once this expires, 1 send remains (<2)
		ToUTCISO(now.Add(-10 * time.Minute)),
	}
	refusals := EvaluateAutoSendCaps(AutoSendCaps{Hourly: 2}, times, now, time.UTC, tr)
	if len(refusals) != 1 {
		t.Fatalf("expected 1 refusal, got %+v", refusals)
	}
	wantFree := LocalISO(now.Add(-20*time.Minute).Add(time.Hour), time.UTC)
	if !strings.Contains(refusals[0].Reason, "4/2") || !strings.Contains(refusals[0].Reason, wantFree) {
		t.Errorf("unexpected reason for lowered cap: %q (want 4/2 and %q)", refusals[0].Reason, wantFree)
	}
}

func TestAutoSendCapsValueFormatting(t *testing.T) {
	now := time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC)
	caps := AutoSendCaps{Hourly: 5, Daily: 0}
	status := ComputeAutoSendCapStatus(caps, []string{ToUTCISO(now.Add(-10 * time.Minute))}, now)
	val := AutoSendCapsValue(caps, status, time.UTC)
	hourly, ok := val.Object.Get("hourly")
	if !ok {
		t.Fatal("missing hourly field")
	}
	hCap, _ := hourly.Object.Get("cap")
	hUsed, _ := hourly.Object.Get("used")
	hRem, _ := hourly.Object.Get("remaining")
	if hCap.Int != 5 || hUsed.Int != 1 || hRem.Int != 4 {
		t.Errorf("unexpected hourly object: cap=%+v used=%+v rem=%+v", hCap, hUsed, hRem)
	}
	daily, ok := val.Object.Get("daily")
	if !ok {
		t.Fatal("missing daily field")
	}
	dCap, _ := daily.Object.Get("cap")
	dUsed, _ := daily.Object.Get("used")
	if dCap.Kind != ValueNull || dUsed.Int != 1 {
		t.Errorf("unexpected daily object when off: cap=%+v used=%+v", dCap, dUsed)
	}
}
