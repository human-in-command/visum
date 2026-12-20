package core

import (
	"strings"
	"testing"
	"time"
)

var (
	collectMonday10 = time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	collectMonday22 = time.Date(2026, 12, 14, 22, 5, 0, 0, time.UTC)
	collectSunday10 = time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	collectWindow   = SlotWindow{StartHour: 8, EndHour: 20, WeekdaysOnly: true, RawStart: "8", RawEnd: "20"}
)

func intPtr(n int) *int { return &n }

func TestInSpaceSlot(t *testing.T) {
	night := &Espace{Slug: "night", HourStart: intPtr(21), HourEnd: intPtr(23)}
	always := &Espace{Slug: "always", WeekdaysOnly: boolPtr(false)}
	cases := []struct {
		name  string
		now   time.Time
		space *Espace
		want  bool
	}{
		{"general window, inside", collectMonday10, nil, true},
		{"general window, after the end", collectMonday22, nil, false},
		{"general window, weekend", collectSunday10, nil, false},
		{"space hours override the window", collectMonday22, night, true},
		{"space hours leave the day rule alone", collectSunday10, night, false},
		{"space without weekday rule works Sundays", collectSunday10, always, true},
		{"end hour is excluded", time.Date(2026, 12, 14, 20, 0, 0, 0, time.UTC), nil, false},
		{"start hour is included", time.Date(2026, 12, 14, 8, 0, 0, 0, time.UTC), nil, true},
	}
	for _, c := range cases {
		if got := InSpaceSlot(c.now, time.UTC, collectWindow, c.space); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func planAccount(slug string, chats bool, space *Espace) PlanAccount {
	return PlanAccount{Account: Compte{Slug: slug, Space: "s"}, Space: space, ReadsChats: chats}
}

func targetSlugs(plan CollectPlan) string {
	var out []string
	for _, t := range plan.Targets {
		out = append(out, t.Account.Slug+":"+t.Route)
	}
	return strings.Join(out, ",")
}

func TestPlanCollectionMails(t *testing.T) {
	night := &Espace{Slug: "night", HourStart: intPtr(21), HourEnd: intPtr(23)}
	accounts := []PlanAccount{planAccount("day", true, nil), planAccount("late", true, night)}
	cases := []struct {
		name    string
		in      CollectPlanInput
		nothing string
		targets string
	}{
		{"no account", CollectPlanInput{Now: collectMonday10, Location: time.UTC, Window: collectWindow},
			CollectNothingNoAccount, ""},
		{"inside hours: only the account whose space is open", CollectPlanInput{Accounts: accounts, Now: collectMonday10,
			Location: time.UTC, Window: collectWindow}, "", "day:complete"},
		{"evening: the night space alone", CollectPlanInput{Accounts: accounts, Now: collectMonday22, Location: time.UTC,
			Window: collectWindow}, "", "late:complete"},
		{"weekend: nothing, the space reason", CollectPlanInput{Accounts: accounts, Now: collectSunday10,
			Location: time.UTC, Window: collectWindow}, CollectNothingOutsideSpace, ""},
		{"force visits everything", CollectPlanInput{Accounts: accounts, Force: true, Now: collectSunday10,
			Location: time.UTC, Window: collectWindow}, "", "day:complete,late:complete"},
	}
	for _, c := range cases {
		plan := PlanCollection(c.in)
		if plan.NothingKey != c.nothing || targetSlugs(plan) != c.targets {
			t.Errorf("%s: nothing=%q targets=%q", c.name, plan.NothingKey, targetSlugs(plan))
		}
		if c.nothing == "" && (plan.Genre != CollectGenreMails || plan.LockName != CollectLockMails ||
			plan.LimitSec != 285 || plan.Route != CollectRouteComplete) {
			t.Errorf("%s: plan = %+v", c.name, plan)
		}
	}
}

func TestPlanCollectionTeams(t *testing.T) {
	refs := []string{"48:notes"}
	accounts := []PlanAccount{planAccount("mail-only", false, nil), planAccount("chat", true, nil)}
	base := CollectPlanInput{Teams: true, Location: time.UTC, Window: collectWindow, Accounts: accounts}
	at := func(now time.Time, mutate func(*CollectPlanInput)) CollectPlan {
		in := base
		in.Now = now
		mutate(&in)
		return PlanCollection(in)
	}
	inside := at(collectMonday10, func(*CollectPlanInput) {})
	if inside.NothingKey != "" || targetSlugs(inside) != "chat:teams" || inside.Route != CollectRouteTeams ||
		inside.Genre != CollectGenreTeams || inside.LockName != CollectLockTeams || inside.LimitSec != 50 {
		t.Errorf("inside hours: %+v", inside)
	}
	noReader := at(collectMonday10, func(in *CollectPlanInput) { in.Accounts = accounts[:1] })
	if noReader.NothingKey != CollectNothingNoChat {
		t.Errorf("a mail-only account must leave no chat to read, got %q", noReader.NothingKey)
	}
	off := at(time.Date(2026, 12, 14, 22, 7, 0, 0, time.UTC), func(*CollectPlanInput) {})
	if off.NothingKey != CollectNothingOutside {
		t.Errorf("off hours without notes: %q", off.NothingKey)
	}
	notesOnFifth := at(time.Date(2026, 12, 14, 22, 10, 0, 0, time.UTC), func(in *CollectPlanInput) {
		in.NotesOffHours, in.NoteRefs = true, refs
	})
	if targetSlugs(notesOnFifth) != "chat:notes" || notesOnFifth.Route != CollectRouteNotes {
		t.Errorf("notes chat on the fifth minute: %+v", notesOnFifth)
	}
	notesOtherMinute := at(time.Date(2026, 12, 14, 22, 7, 0, 0, time.UTC), func(in *CollectPlanInput) { in.NotesOffHours, in.NoteRefs = true, refs })
	if notesOtherMinute.NothingKey != CollectNothingOutside {
		t.Errorf("notes chat off the fifth minute: %q", notesOtherMinute.NothingKey)
	}
	forced := at(collectSunday10, func(in *CollectPlanInput) { in.Force = true })
	if targetSlugs(forced) != "chat:teams" {
		t.Errorf("force: %+v", forced)
	}
	night := &Espace{Slug: "night", HourStart: intPtr(21), HourEnd: intPtr(23)}
	space := at(collectMonday22, func(in *CollectPlanInput) { in.Accounts = []PlanAccount{planAccount("chat", true, night)} })
	if targetSlugs(space) != "chat:teams" {
		t.Errorf("Teams follows the hours of the account's space: %+v", space)
	}
}

func TestCollectBackoffPlanAndReasons(t *testing.T) {
	tr := notificationTranslator(t)
	plan := PlanCollection(CollectPlanInput{Accounts: []PlanAccount{planAccount("a", true, nil)},
		Now: collectMonday10, Location: time.UTC, Window: collectWindow})
	if got := CollectBackoffPlan(plan, true, 40); got.Nothing() {
		t.Error("force overrides the back-off")
	}
	if got := CollectBackoffPlan(plan, false, 0); got.Nothing() {
		t.Error("an elapsed back-off holds nothing")
	}
	held := CollectBackoffPlan(plan, false, 40)
	if !held.Nothing() || !strings.Contains(held.Reason(collectWindow, 40, tr), "40 s left") {
		t.Errorf("held plan = %+v", held)
	}
	none := PlanCollection(CollectPlanInput{Now: collectMonday10, Location: time.UTC, Window: collectWindow})
	if got := CollectBackoffPlan(none, false, 40); got.NothingKey != CollectNothingNoAccount {
		t.Errorf("a plan that already does nothing keeps its reason, got %q", got.NothingKey)
	}
	outside := CollectPlan{NothingKey: CollectNothingOutside}
	if got := outside.Reason(collectWindow, 0, tr); !strings.Contains(got, "8h-20h") {
		t.Errorf("outside-hours reason = %q", got)
	}
	busy := CollectPlan{NothingKey: CollectNothingBusy, Genre: CollectGenreTeams}
	if got := busy.Reason(collectWindow, 0, tr); got != "another Teams collection is in progress" {
		t.Errorf("busy reason = %q", got)
	}
}

func TestPassOptionsFor(t *testing.T) {
	account := Compte{Slug: "a", Agendas: "work,home", ChatsNotes: " 1:notes , 2:notes "}
	mails := PassOptionsFor(PlanTarget{Account: account, Route: CollectRouteComplete}, false, true)
	if !mails.PassOptions.WithoutTeams || mails.ForceTeamChannels || mails.Calendars != "work,home" ||
		strings.Join(mails.NoteRefs, "|") != "1:notes|2:notes" {
		t.Errorf("mails options = %+v", mails)
	}
	teams := PassOptionsFor(PlanTarget{Account: Compte{Slug: "a"}, Route: CollectRouteTeams}, true, true)
	if !teams.PassOptions.TeamsOnly || !teams.ForceTeamChannels || teams.NoteRefs != nil || teams.Calendars != "" {
		t.Errorf("teams options = %+v", teams)
	}
	notes := PassOptionsFor(PlanTarget{Account: Compte{Slug: "a"}, Route: CollectRouteNotes}, true, true)
	if !notes.PassOptions.NotesOnly || notes.ForceTeamChannels {
		t.Errorf("notes options = %+v", notes)
	}
}

func TestCollectModeAndNotifier(t *testing.T) {
	for _, c := range []struct {
		flag         bool
		stored, want string
	}{{true, "", "ombre"}, {true, "reel", "ombre"}, {false, "ombre", "ombre"}, {false, "reel", "reel"},
		{false, "", "reel"}, {false, "other", "reel"}} {
		if got := CollectMode(c.flag, c.stored); got != c.want {
			t.Errorf("CollectMode(%v,%q) = %q, want %q", c.flag, c.stored, got, c.want)
		}
	}
	if !CollectNeedsNotifier("reel", false) || CollectNeedsNotifier("ombre", false) || CollectNeedsNotifier("reel", true) {
		t.Error("only a real run that is not a dry run signals wake-ups")
	}
}

func TestSearchIndexActive(t *testing.T) {
	for _, c := range []struct {
		raw              string
		present, windows bool
		want             bool
	}{{"", false, false, true}, {"", false, true, false}, {"1", true, true, true}, {"0", true, false, false},
		{"non", true, false, false}, {"false", true, false, false}, {"False", true, false, true}, {"", true, false, true}} {
		if got := SearchIndexActive(c.raw, c.present, c.windows); got != c.want {
			t.Errorf("SearchIndexActive(%q,%v,%v) = %v", c.raw, c.present, c.windows, got)
		}
	}
}

func TestCollectHandover(t *testing.T) {
	native := func(p string) bool { return p == "demo" || p == "imap" }
	ok := CollectHandoverInput{Accounts: []Compte{{Provider: "demo"}, {Provider: "imap"}}, NativeProvider: native,
		NotifierNeeded: true, NotifyMode: "command", NotesNative: false}
	cases := []struct {
		name   string
		mutate func(*CollectHandoverInput)
		want   string
	}{
		{"everything native", func(*CollectHandoverInput) {}, ""},
		{"one account on a connector not ported", func(in *CollectHandoverInput) {
			in.Accounts = append(in.Accounts, Compte{Provider: "m365"})
		}, HandoverConnectorNotPorted},
		{"gmail is not ported either", func(in *CollectHandoverInput) { in.Accounts = []Compte{{Provider: "gmail"}} },
			HandoverConnectorNotPorted},
		{"no way to tell what is native", func(in *CollectHandoverInput) { in.NativeProvider = nil },
			HandoverConnectorNotPorted},
		{"notes channel not written natively", func(in *CollectHandoverInput) { in.NotifyMode = "notes" },
			HandoverNotesNotifier},
		{"notes channel written natively", func(in *CollectHandoverInput) { in.NotifyMode, in.NotesNative = "notes", true }, ""},
		{"notes mode but nothing is signalled", func(in *CollectHandoverInput) {
			in.NotifyMode, in.NotifierNeeded = "notes", false
		}, ""},
		{"bridge mode stays native", func(in *CollectHandoverInput) { in.NotifyMode = "bridge" }, ""},
		{"search indexing would run", func(in *CollectHandoverInput) { in.SearchActive = true }, HandoverSearchIndex},
		{"search active but dry run", func(in *CollectHandoverInput) { in.SearchActive, in.DryRun = true, true }, ""},
		{"search active but Teams pass", func(in *CollectHandoverInput) { in.SearchActive, in.Teams = true, true }, ""},
		{"connector reason comes first", func(in *CollectHandoverInput) {
			in.Accounts, in.NotifyMode, in.SearchActive = []Compte{{Provider: "m365"}}, "notes", true
		}, HandoverConnectorNotPorted},
	}
	for _, c := range cases {
		in := ok
		c.mutate(&in)
		if got, _ := CollectHandover(in); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
