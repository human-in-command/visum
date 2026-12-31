package core

import (
	"errors"
	"slices"
	"testing"
)

func sourceReadsConf(t *testing.T) *INIFile {
	t.Helper()
	conf, err := ParseINI([]byte(`
[space.pro]
category = work

[space.perso]
category = personal

[account.work]
space = pro
provider = m365

[account.home]
space = perso
provider = gmail

[account.family]
space = perso
provider = gmail

[account.old]
space = perso
provider = gmail
active = 0
`))
	if err != nil {
		t.Fatalf("ParseINI: %v", err)
	}
	StoredValues(conf)
	return conf
}

func sourceTargetSlugs(targets []ConnectionTarget) []string {
	out := []string{}
	for _, target := range targets {
		slug := ""
		if target.Account != nil {
			slug = target.Account.Slug
		}
		out = append(out, slug)
	}
	return out
}

func TestSelectSourceTargets(t *testing.T) {
	tr := testTranslator(t)
	conf := sourceReadsConf(t)
	cases := []struct {
		name   string
		filter AccountFilter
		want   []string
	}{
		{"no filter reads every active account", AccountFilter{}, []string{"work", "home", "family"}},
		{"space keeps every match", AccountFilter{Space: "perso"}, []string{"home", "family"}},
		{"category keeps every match", AccountFilter{Category: "pro"}, []string{"work"}},
		{"tool keeps every match", AccountFilter{Tool: "gmail"}, []string{"home", "family"}},
		{"account is one", AccountFilter{Account: "family"}, []string{"family"}},
	}
	for _, c := range cases {
		targets, err := SelectSourceTargets(conf, c.filter, tr)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := sourceTargetSlugs(targets); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
	for name, filter := range map[string]AccountFilter{
		"ambiguous connector": {Connector: "gmail"},
		"unknown space":       {Space: "nowhere"},
	} {
		if _, err := SelectSourceTargets(conf, filter, tr); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	targets, err := SelectSourceTargets(nil, AccountFilter{}, tr)
	if err != nil || len(targets) != 1 || targets[0].Provider != "m365" || targets[0].Account != nil {
		t.Errorf("without configuration: %+v %v", targets, err)
	}
}

func TestAccountReadsVerdict(t *testing.T) {
	tr := testTranslator(t)
	var reads AccountReads
	if !reads.NoneCapable() || reads.Failure(tr) != nil {
		t.Fatal("nothing tried: no capable account and no failure")
	}
	delay := 30.0
	boom := &ConnectorError{Code: "rate_limit", Reason: "slow down", RetryAfter: &delay}
	reads.Fail("work", boom)
	if reads.NoneCapable() {
		t.Error("a failed account is not a missing ability")
	}
	if got := reads.Failure(tr); !errors.Is(got, error(boom)) {
		t.Errorf("one failure is answered as it is: %v", got)
	}
	reads.Fail("home", errors.New("token expired"))
	var app *AppError
	if !errors.As(reads.Failure(tr), &app) || app.Code != "rate_limit" || app.RetryAfter == nil || *app.RetryAfter != delay {
		t.Errorf("several failures keep the first code: %+v", app)
	}
	reads.Succeed()
	if reads.Failure(tr) != nil {
		t.Error("one account read: the command does not fail")
	}
}

func TestMergeSearchHits(t *testing.T) {
	hit := func(account, ref, at string) SearchHit {
		return SearchHit{Account: account, Message: SourceMessage{Ref: ref, ReceivedAt: at}}
	}
	hits := []SearchHit{
		hit("work", "a", "2026-03-01T10:00:00Z"),
		hit("work", "b", "2026-01-01T10:00:00Z"),
		hit("home", "c", ""),
		hit("home", "d", "2026-02-01T10:00:00Z"),
		hit("home", "e", "2026-03-02T10:00:00Z"),
	}
	refs := func(list []SearchHit) []string {
		out := []string{}
		for _, h := range list {
			out = append(out, h.Message.Ref)
		}
		return out
	}
	if got := refs(MergeSearchHits(slices.Clone(hits), 3)); !slices.Equal(got, []string{"e", "a", "d"}) {
		t.Errorf("newest first, capped: %v", got)
	}
	if got := refs(MergeSearchHits(slices.Clone(hits), 0)); !slices.Equal(got, []string{"e", "a", "d", "b", "c"}) {
		t.Errorf("no cap, undated last: %v", got)
	}
}

func TestHistoryCursorScope(t *testing.T) {
	spaces, err := ReadSpaces(sourceReadsConf(t))
	if err != nil {
		t.Fatalf("ReadSpaces: %v", err)
	}
	for slug, want := range map[string]string{"work": "", "home": "", "family": "family", "": ""} {
		if got := HistoryCursorScope(spaces.Accounts, slug); got != want {
			t.Errorf("scope of %q: got %q, want %q", slug, got, want)
		}
	}
	if got := HistoryScopedKey("mails:recus", ""); got != "mails:recus" {
		t.Errorf("unscoped key: %q", got)
	}
	if got := HistoryScopedKey("mails:recus", "family"); got != "mails:recus#family" {
		t.Errorf("scoped key: %q", got)
	}
}

func TestSpaceScope(t *testing.T) {
	var all *SpaceScope
	one, two := int64(1), int64(2)
	if !all.HoldsChannel(nil) || !all.HoldsSpace(nil) {
		t.Fatal("no scope holds everything")
	}
	scope := &SpaceScope{ID: 7, Channels: map[int64]bool{1: true}}
	seven := int64(7)
	if !scope.HoldsChannel(&one) || scope.HoldsChannel(&two) || scope.HoldsChannel(nil) {
		t.Error("channels of the space only")
	}
	if !scope.HoldsSpace(&seven) || scope.HoldsSpace(&one) || scope.HoldsSpace(nil) {
		t.Error("the space only")
	}
}
