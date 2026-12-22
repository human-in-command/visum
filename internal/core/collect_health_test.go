package core

import (
	"slices"
	"testing"
	"time"
)

func healthNow(t *testing.T) time.Time {
	t.Helper()
	now, err := ParseUTC("2026-03-10T10:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	return now
}

func failedStatuses(n int, code string) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = "ECHEC : " + code + ": boom" //nolint:misspell // stored pass error format shared with Python
	}
	return append(out, "")
}

func TestFailingAccountBetweenHealthyOnesIsNotHidden(t *testing.T) {
	now := healthNow(t)
	good := []HealthStream{{Label: "m365", Statuses: []string{"", ""}}}
	bad := []HealthStream{{Label: "gmail", Statuses: failedStatuses(3, "ErreurConnecteur")}}
	a := EvaluateAccountHealth(HealthAccountInput{Account: "a", Streams: good, LastGoodAt: "2026-03-10T09:58:00Z"}, now, 60)
	b := EvaluateAccountHealth(HealthAccountInput{Account: "b", Streams: bad, LastGoodAt: "2026-03-10T09:50:00Z"}, now, 60)
	if a.Status != HealthStatusOK || a.ConsecutiveFailures != 0 {
		t.Fatalf("healthy account: %+v", a)
	}
	if b.Status != HealthStatusDegraded || b.ConsecutiveFailures != 3 || b.ErrorCode != CodeExternal {
		t.Fatalf("failing account: %+v", b)
	}
	if !slices.Equal(b.Reasons, []string{HealthReasonFailing}) || b.Fix != "visum connection --state --account b" {
		t.Fatalf("reasons or fix: %+v", b)
	}
	if !BuildHealthReport([]AccountHealth{a, b, a}, false).Degraded {
		t.Fatal("one degraded account degrades the report")
	}
}

func TestTwoFailuresAreNotYetFailing(t *testing.T) {
	in := HealthAccountInput{Account: "a", Streams: []HealthStream{{Label: "m365", Statuses: failedStatuses(2, "ErreurConnecteur")}},
		LastGoodAt: "2026-03-10T09:59:00Z"}
	if got := EvaluateAccountHealth(in, healthNow(t), 60); got.Status != HealthStatusOK || got.ConsecutiveFailures != 2 {
		t.Fatalf("got %+v", got)
	}
}

func TestChatStreamNeedsMoreFailures(t *testing.T) {
	in := HealthAccountInput{Account: "a", Streams: []HealthStream{{Label: "m365:teams", Statuses: failedStatuses(4, "ErreurConnecteur")}},
		LastGoodAt: "2026-03-10T09:59:00Z"}
	if got := EvaluateAccountHealth(in, healthNow(t), 60); got.Status != HealthStatusOK || got.ConsecutiveFailures != 0 {
		t.Fatalf("4 chat failures are below the chat threshold: %+v", got)
	}
	in.Streams[0].Statuses = failedStatuses(5, "ErreurConnecteur")
	if got := EvaluateAccountHealth(in, healthNow(t), 60); got.Status != HealthStatusDegraded {
		t.Fatalf("5 chat failures degrade: %+v", got)
	}
}

func TestStaleAtAnyHour(t *testing.T) {
	in := HealthAccountInput{Account: "a", LastGoodAt: "2026-03-10T07:00:00Z"}
	got := EvaluateAccountHealth(in, healthNow(t), 60)
	if !slices.Equal(got.Reasons, []string{HealthReasonStale}) || got.AgeMinutes == nil || *got.AgeMinutes != 180 {
		t.Fatalf("stale: %+v", got)
	}
	if off := EvaluateAccountHealth(in, healthNow(t), 0); off.Status != HealthStatusOK {
		t.Fatalf("limit 0 turns freshness off: %+v", off)
	}
}

func TestNeverCollectedAndToken(t *testing.T) {
	invalid := false
	got := EvaluateAccountHealth(HealthAccountInput{Account: "a", TokenValid: &invalid}, healthNow(t), 60)
	want := []string{HealthReasonTokenInvalid, HealthReasonNeverCollected}
	if !slices.Equal(got.Reasons, want) || got.Token != HealthTokenInvalid || got.ErrorCode != CodeAuthRequired ||
		got.Fix != "visum connection --account a" {
		t.Fatalf("got %+v", got)
	}
	if unknown := EvaluateAccountHealth(HealthAccountInput{Account: "a", LastGoodAt: "2026-03-10T09:59:00Z"}, healthNow(t), 60); unknown.Token != HealthTokenUnknown || unknown.Status != HealthStatusOK {
		t.Fatalf("an unreadable token alone is not a fault: %+v", unknown)
	}
}

func TestSignalRefusedDegradesTheReport(t *testing.T) {
	if r := BuildHealthReport(nil, true); !r.Degraded {
		t.Fatal("a refused signal degrades")
	}
	if r := BuildHealthReport(nil, false); r.Degraded {
		t.Fatal("no account and no refused signal is healthy")
	}
}

func TestMaxStreamFailures(t *testing.T) {
	streams := []HealthStream{{Label: "m365", Statuses: failedStatuses(1, "ErreurAuth")},
		{Label: "gmail", Statuses: failedStatuses(4, "ErreurAuth")}}
	if got := MaxStreamFailures(streams); got != 4 {
		t.Fatalf("got %d", got)
	}
}

func TestIsPassLabel(t *testing.T) {
	for name, want := range map[string]bool{"m365": false, "gmail": false, "m365:teams": true, "gmessages:teams": true, "": false} {
		if got := IsPassLabel(name); got != want {
			t.Errorf("IsPassLabel(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestTheAuthServIDPresenceReachesTheVerdictOnlyWhenKnown(t *testing.T) {
	now := healthNow(t)
	set, unset := true, false
	base := HealthAccountInput{Account: "a", Provider: "imap", LastGoodAt: "2026-03-10T09:59:00Z"}
	named := base
	named.AuthServIDSet = &set
	absent := base
	absent.AuthServIDSet = &unset
	if got := EvaluateAccountHealth(named, now, 60); got.AuthServIDSet == nil || !*got.AuthServIDSet {
		t.Fatalf("a named authserv-id is not reported: %+v", got.AuthServIDSet)
	}
	if got := EvaluateAccountHealth(absent, now, 60); got.AuthServIDSet == nil || *got.AuthServIDSet {
		t.Fatalf("an absent authserv-id is not reported: %+v", got.AuthServIDSet)
	}
	if got := EvaluateAccountHealth(base, now, 60); got.AuthServIDSet != nil {
		t.Fatalf("a connector with no authserv-id reports one: %+v", got.AuthServIDSet)
	}
}
