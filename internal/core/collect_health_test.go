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
	good := []HealthStream{{Label: "m365", Statuses: []string{"", ""}, LastGoodAt: "2026-03-10T09:58:00Z"}}
	bad := []HealthStream{{Label: "gmail", Statuses: failedStatuses(3, "ErreurConnecteur"), LastGoodAt: "2026-03-10T09:50:00Z"}}
	a := EvaluateAccountHealth(HealthAccountInput{Account: "a", Streams: good}, now, 60)
	b := EvaluateAccountHealth(HealthAccountInput{Account: "b", Streams: bad}, now, 60)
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
	in := HealthAccountInput{Account: "a", Streams: []HealthStream{{Label: "m365",
		Statuses: failedStatuses(2, "ErreurConnecteur"), LastGoodAt: "2026-03-10T09:59:00Z"}}}
	if got := EvaluateAccountHealth(in, healthNow(t), 60); got.Status != HealthStatusOK || got.ConsecutiveFailures != 2 {
		t.Fatalf("got %+v", got)
	}
}

func TestChatStreamNeedsMoreFailures(t *testing.T) {
	in := HealthAccountInput{Account: "a", Streams: []HealthStream{{Label: "m365:teams",
		Statuses: failedStatuses(4, "ErreurConnecteur"), LastGoodAt: "2026-03-10T09:59:00Z"}}}
	if got := EvaluateAccountHealth(in, healthNow(t), 60); got.Status != HealthStatusOK || got.ConsecutiveFailures != 0 {
		t.Fatalf("4 chat failures are below the chat threshold: %+v", got)
	}
	in.Streams[0].Statuses = failedStatuses(5, "ErreurConnecteur")
	if got := EvaluateAccountHealth(in, healthNow(t), 60); got.Status != HealthStatusDegraded {
		t.Fatalf("5 chat failures degrade: %+v", got)
	}
}

func TestStaleAtAnyHour(t *testing.T) {
	in := HealthAccountInput{Account: "a", Streams: []HealthStream{{Label: "m365", LastGoodAt: "2026-03-10T07:00:00Z"}}}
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
	fresh := HealthAccountInput{Account: "a", Streams: []HealthStream{{Label: "m365", LastGoodAt: "2026-03-10T09:59:00Z"}}}
	if unknown := EvaluateAccountHealth(fresh, healthNow(t), 60); unknown.Token != HealthTokenUnknown || unknown.Status != HealthStatusOK {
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
	base := HealthAccountInput{Account: "a", Provider: "imap",
		Streams: []HealthStream{{Label: "imap", LastGoodAt: "2026-03-10T09:59:00Z"}}}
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

func TestEmptyMailPassDoesNotMakeAConversationAccountFresh(t *testing.T) {
	for _, provider := range []string{"gmessages", "whatsapp", "sms_gateway"} {
		in := HealthAccountInput{Account: "a", Provider: provider, Streams: []HealthStream{
			{Label: provider, Statuses: []string{"", ""}, LastGoodAt: "2026-03-10T09:59:00Z"},
			{Label: provider + ":teams", Statuses: failedStatuses(2, "ErreurConnecteur"), LastGoodAt: "2026-03-10T07:00:00Z"},
		}}
		got := EvaluateAccountHealth(in, healthNow(t), 60)
		if got.LastGoodAt != "2026-03-10T07:00:00Z" || got.AgeMinutes == nil || *got.AgeMinutes != 180 {
			t.Fatalf("%s: the chat pass decides the age, got %+v", provider, got)
		}
		if !slices.Equal(got.Reasons, []string{HealthReasonStale}) || got.Status != HealthStatusDegraded {
			t.Fatalf("%s: a stopped chat pass is stale: %+v", provider, got)
		}
	}
}

func TestConversationAccountWithNoChatPassIsNeverCollected(t *testing.T) {
	in := HealthAccountInput{Account: "a", Provider: "gmessages", Streams: []HealthStream{
		{Label: "gmessages", Statuses: []string{"", ""}, LastGoodAt: "2026-03-10T09:59:00Z"},
	}}
	got := EvaluateAccountHealth(in, healthNow(t), 60)
	if !slices.Equal(got.Reasons, []string{HealthReasonNeverCollected}) || got.LastGoodAt != "" {
		t.Fatalf("an empty mail pass is not a collection of conversations: %+v", got)
	}
}

func TestMailAndConversationAccountIsOnlyAsFreshAsItsStalestPass(t *testing.T) {
	in := HealthAccountInput{Account: "a", Provider: "m365", Streams: []HealthStream{
		{Label: "m365", Statuses: []string{"", ""}, LastGoodAt: "2026-03-10T09:59:00Z"},
		{Label: "m365:teams", Statuses: []string{"", ""}, LastGoodAt: "2026-03-10T08:00:00Z"},
	}}
	got := EvaluateAccountHealth(in, healthNow(t), 60)
	if got.AgeMinutes == nil || *got.AgeMinutes != 120 || !slices.Equal(got.Reasons, []string{HealthReasonStale}) {
		t.Fatalf("the older chat pass decides: %+v", got)
	}
}

func TestMailPassStoppedLeavesTheAccountStale(t *testing.T) {
	in := HealthAccountInput{Account: "a", Provider: "gmail", Streams: []HealthStream{
		{Label: "gmail", Statuses: failedStatuses(3, "ErreurConnecteur"), LastGoodAt: "2026-03-10T07:00:00Z"},
	}}
	got := EvaluateAccountHealth(in, healthNow(t), 60)
	if got.AgeMinutes == nil || *got.AgeMinutes != 180 || got.ConsecutiveFailures != 3 {
		t.Fatalf("the mail pass decides the age: %+v", got)
	}
}

func TestPhoneCodeIsTheErrorCodeAndItsFix(t *testing.T) {
	statuses := []string{"ECHEC : phone_unreachable (external, exit 4, HTTP 503)", "ECHEC : phone_unreachable (external, exit 4, HTTP 503)",
		"ECHEC : phone_unreachable (external, exit 4, HTTP 503)", "ECHEC : phone_unreachable (external, exit 4, HTTP 503)",
		"ECHEC : phone_unreachable (external, exit 4, HTTP 503)", ""}
	in := HealthAccountInput{Account: "a", Provider: "gmessages", Streams: []HealthStream{
		{Label: "gmessages", Statuses: []string{"", ""}, LastGoodAt: "2026-03-10T09:59:00Z"},
		{Label: "gmessages:teams", Statuses: statuses, LastGoodAt: "2026-03-10T07:00:00Z"},
	}}
	got := EvaluateAccountHealth(in, healthNow(t), 60)
	if got.ErrorCode != "phone_unreachable" {
		t.Fatalf("the bridge code reaches the verdict: %+v", got)
	}
	if got.Fix == "" || got.Fix == "visum connection --state --account a" {
		t.Fatalf("a phone fix says what to do on the phone: %+v", got)
	}
}

func TestDemoAccountHasNothingToCollect(t *testing.T) {
	in := HealthAccountInput{Account: "demo", Provider: "demo"}
	got := EvaluateAccountHealth(in, healthNow(t), 60)
	if got.Status != HealthStatusOK || len(got.Reasons) != 0 {
		t.Fatalf("a trial account is judged: %+v", got)
	}
	failing := HealthAccountInput{Account: "a", Provider: "m365"}
	if EvaluateAccountHealth(failing, healthNow(t), 60).Status == HealthStatusOK {
		t.Fatal("a connector that collects is still judged: never collected")
	}
}

func TestCalDAVAgendaHealthTracking(t *testing.T) {
	now := healthNow(t)
	fresh := EvaluateAccountHealth(HealthAccountInput{
		Account:  "cal",
		Provider: "caldav",
		Streams:  []HealthStream{{Label: "caldav", Statuses: []string{"", ""}, LastGoodAt: "2026-03-10T09:50:00Z"}},
	}, now, 60)
	if fresh.Status != HealthStatusOK || fresh.AgeMinutes == nil || *fresh.AgeMinutes != 10 {
		t.Fatalf("fresh caldav account: %+v", fresh)
	}

	never := EvaluateAccountHealth(HealthAccountInput{Account: "cal", Provider: "caldav"}, now, 60)
	if never.Status != HealthStatusDegraded || !slices.Equal(never.Reasons, []string{HealthReasonNeverCollected}) {
		t.Fatalf("never collected caldav account: %+v", never)
	}

	stale := EvaluateAccountHealth(HealthAccountInput{
		Account:  "cal",
		Provider: "caldav",
		Streams:  []HealthStream{{Label: "caldav", Statuses: []string{""}, LastGoodAt: "2026-03-10T07:00:00Z"}},
	}, now, 60)
	if stale.Status != HealthStatusDegraded || !slices.Equal(stale.Reasons, []string{HealthReasonStale}) {
		t.Fatalf("stale caldav account: %+v", stale)
	}

	off := EvaluateAccountHealth(HealthAccountInput{
		Account:  "cal",
		Provider: "caldav",
		Parts:    AccountParts{Calendar: LevelOff},
	}, now, 60)
	if off.Status != HealthStatusOK || len(off.Reasons) != 0 {
		t.Fatalf("caldav with calendar off should be ignored: %+v", off)
	}
}

func TestTheFixOfAValidConnectionNamesTheMissingPass(t *testing.T) {
	valid := true
	fresh, old := "2026-03-10T09:59:00Z", "2026-03-10T07:00:00Z"
	cases := []struct {
		provider string
		streams  []HealthStream
		want     string
	}{
		{"slack", []HealthStream{{Label: "slack", LastGoodAt: fresh}}, "visum collect --teams --account a"},
		{"imap", nil, "visum collect --account a"},
		{"m365", []HealthStream{{Label: "m365", LastGoodAt: fresh}, {Label: "m365:teams", LastGoodAt: old}},
			"visum collect --teams --account a"},
		{"m365", []HealthStream{{Label: "m365", LastGoodAt: old}, {Label: "m365:teams", LastGoodAt: fresh}},
			"visum collect --account a"},
	}
	for _, c := range cases {
		in := HealthAccountInput{Account: "a", Provider: c.provider, Streams: c.streams, TokenValid: &valid}
		if got := EvaluateAccountHealth(in, healthNow(t), 60); got.Fix != c.want {
			t.Errorf("%s: fix = %q, want %q (%+v)", c.provider, got.Fix, c.want, got)
		}
	}
}

func TestOnlyASuccessfulChatPassCountsAsTheChatsBeingRead(t *testing.T) {
	good := "2026-03-10T09:59:00Z"
	for name, c := range map[string]struct {
		streams []HealthStream
		want    bool
	}{
		"no pass":          {nil, false},
		"empty full pass":  {[]HealthStream{{Label: "slack", LastGoodAt: good}}, false},
		"failed chat pass": {[]HealthStream{{Label: "slack:teams", Statuses: failedStatuses(2, "ErreurAuth")}}, false},
		"good chat pass":   {[]HealthStream{{Label: "slack:teams", LastGoodAt: good}}, true},
	} {
		if got := HasGoodChatPass("slack", c.streams); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
