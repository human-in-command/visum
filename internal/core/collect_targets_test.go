package core

import (
	"slices"
	"strings"
	"testing"
)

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
	if plan := PlanCollection(CollectPlanInput{}); plan.NothingKey != CollectNothingNoAccount {
		t.Errorf("no account: %q", plan.NothingKey)
	}
	plan := PlanCollection(CollectPlanInput{Accounts: accounts})
	if plan.Nothing() || targetSlugs(plan) != "day:complete,late:complete" {
		t.Errorf("every account is visited: nothing=%q targets=%q", plan.NothingKey, targetSlugs(plan))
	}
	if plan.Genre != CollectGenreMails || plan.LockName != CollectLockMails || plan.LimitSec != 285 ||
		plan.Route != CollectRouteComplete {
		t.Errorf("plan = %+v", plan)
	}
}

func TestPlanCollectionTeams(t *testing.T) {
	night := &Espace{Slug: "night", HourStart: intPtr(21), HourEnd: intPtr(23)}
	accounts := []PlanAccount{planAccount("mail-only", false, nil), planAccount("chat", true, nil),
		planAccount("late", true, night)}
	plan := PlanCollection(CollectPlanInput{Teams: true, Accounts: accounts})
	if plan.Nothing() || targetSlugs(plan) != "chat:teams,late:teams" || plan.Route != ChatsRoute ||
		plan.Genre != CollectGenreChats || plan.LockName != CollectLockChats || plan.LimitSec != 50 {
		t.Errorf("every chat reader is read on the full route: %+v", plan)
	}
	noReader := PlanCollection(CollectPlanInput{Teams: true, Accounts: accounts[:1]})
	if noReader.NothingKey != CollectNothingNoChat {
		t.Errorf("a mail-only account must leave no chat to read, got %q", noReader.NothingKey)
	}
}

func intPtr(n int) *int { return &n }

func TestCollectBackoffPlanAndReasons(t *testing.T) {
	tr := notificationTranslator(t)
	plan := PlanCollection(CollectPlanInput{Accounts: []PlanAccount{planAccount("a", true, nil)}})
	if got := CollectBackoffPlan(plan, true, 40); got.Nothing() {
		t.Error("force overrides the back-off")
	}
	if got := CollectBackoffPlan(plan, false, 0); got.Nothing() {
		t.Error("an elapsed back-off holds nothing")
	}
	held := CollectBackoffPlan(plan, false, 40)
	if !held.Nothing() || !strings.Contains(held.Reason(40, tr), "40 s left") {
		t.Errorf("held plan = %+v", held)
	}
	none := PlanCollection(CollectPlanInput{})
	if got := CollectBackoffPlan(none, false, 40); got.NothingKey != CollectNothingNoAccount {
		t.Errorf("a plan that already does nothing keeps its reason, got %q", got.NothingKey)
	}
	busy := CollectPlan{NothingKey: CollectNothingBusy, Genre: CollectGenreChats}
	if got := busy.Reason(0, tr); got != "another Teams collection is in progress" {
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
	teams := PassOptionsFor(PlanTarget{Account: Compte{Slug: "a"}, Route: ChatsRoute}, true, true)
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
		{"connector reason comes first", func(in *CollectHandoverInput) {
			in.Accounts, in.NotifyMode = []Compte{{Provider: "m365"}}, "notes"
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

func TestAFullPassLeavesTheChatOnlyAccountsUnread(t *testing.T) {
	mail := PlanAccount{Account: Compte{Slug: "work", Provider: "imap"}, ChatsOnly: ReadsOnlyChats("imap")}
	chat := PlanAccount{Account: Compte{Slug: "sl", Provider: "slack"}, ChatsOnly: ReadsOnlyChats("slack")}
	mixed := PlanCollection(CollectPlanInput{Accounts: []PlanAccount{mail, chat}})
	if mixed.Nothing() || len(mixed.Targets) != 1 || mixed.Targets[0].Account.Slug != "work" ||
		!slices.Equal(mixed.Unread, []string{"sl"}) {
		t.Errorf("mixed plan = %+v", mixed)
	}
	alone := PlanCollection(CollectPlanInput{Accounts: []PlanAccount{chat}})
	if alone.NothingKey != CollectNothingChatsOnly || len(alone.Targets) != 0 || alone.LockName != CollectLockMails {
		t.Errorf("chat-only plan = %+v", alone)
	}
}

func TestReadsOnlyChatsFollowsTheDeclaredParts(t *testing.T) {
	for _, d := range ConnectorCatalog {
		want := d.Chats && !d.Mails && !d.Agendas && d.State != StateDemo
		if got := ReadsOnlyChats(d.Name); got != want {
			t.Errorf("ReadsOnlyChats(%q) = %v", d.Name, got)
		}
	}
	for name, want := range map[string]bool{"slack": true, "lark": true, "m365": false, "imap": false,
		"caldav": false, "demo": false, "unknown": false} {
		if got := ReadsOnlyChats(name); got != want {
			t.Errorf("ReadsOnlyChats(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestTheShapeFollowsTheSelectedAccountsNotTheReadOnes(t *testing.T) {
	mail := PlanAccount{Account: Compte{Slug: "work"}}
	chat := PlanAccount{Account: Compte{Slug: "sl"}, ChatsOnly: true}
	for name, c := range map[string]struct {
		accounts []PlanAccount
		several  bool
	}{
		"one mail":        {[]PlanAccount{mail}, false},
		"one chat":        {[]PlanAccount{chat}, false},
		"mail and chat":   {[]PlanAccount{mail, chat}, true},
		"two chats alone": {[]PlanAccount{chat, chat}, true},
	} {
		if got := PlanCollection(CollectPlanInput{Accounts: c.accounts}).SeveralAccounts(); got != c.several {
			t.Errorf("%s: several = %v", name, got)
		}
	}
}

func TestRefusesUnreadChatOnly(t *testing.T) {
	chat := PlanAccount{Account: Compte{Slug: "chat"}, ChatsOnly: true}
	other := PlanAccount{Account: Compte{Slug: "other"}, ChatsOnly: true}
	mail := PlanAccount{Account: Compte{Slug: "mail"}}
	for name, tc := range map[string]struct {
		accounts []PlanAccount
		read     map[string]bool
		want     bool
	}{
		"neither read":    {[]PlanAccount{chat, other}, map[string]bool{}, true},
		"one read":        {[]PlanAccount{chat, other}, map[string]bool{"chat": true}, false},
		"unselected read": {[]PlanAccount{chat, other}, map[string]bool{"unselected": true}, true},
		"mixed":           {[]PlanAccount{chat, mail}, map[string]bool{}, false},
		"no accounts":     {nil, map[string]bool{}, false},
	} {
		plan := PlanCollection(CollectPlanInput{Accounts: tc.accounts})
		if got := plan.RefusesUnreadChatOnly(tc.read); got != tc.want {
			t.Errorf("%s: refusal = %v, want %v", name, got, tc.want)
		}
	}
}
