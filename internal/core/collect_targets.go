// Pure: no database, no clock, no I/O; the caller injects the accounts, the time and the settings.

package core

import "strings"

const (
	CollectRouteComplete = PassKindComplete
	ChatsRoute           = PassKindChats
	CollectRouteNotes    = PassKindNotes

	CollectGenreMails = "mails"
	CollectGenreChats = "teams"

	CollectLockMails = "collecte" //nolint:misspell // lock file name shared with Python
	CollectLockChats = "teams"
)

// A collection call does not follow this window (collection runs around the clock); only wake-ups do.
type SlotWindow struct {
	StartHour    int
	EndHour      int
	WeekdaysOnly bool
}

type PlanAccount struct {
	Account    Compte
	Space      *Espace // nil when the account names a space the file does not declare
	ReadsChats bool    // its connector reads chats (`CHATS = False` is the only way to say no)
	ChatsOnly  bool
}

// Neither the time nor the window enters the plan: collection runs around the clock.
type CollectPlanInput struct {
	Accounts []PlanAccount
	Teams    bool
}

type PlanTarget struct {
	Account Compte
	Space   *Espace
	Route   string
}

const (
	CollectNothingNoAccount = "msg.services_collecte.no_account_paused"
	CollectNothingNoChat    = "msg.services_collecte.no_chat_account"
	CollectNothingBackoff   = "msg.services_collecte.backoff"
	CollectNothingBusy      = "msg.services_collecte.already_running_kind"
	CollectNothingChatsOnly = "msg.services_collecte.chats_only"
)

type CollectPlan struct {
	NothingKey string // empty when there is something to do
	Route      string
	Genre      string
	LockName   string
	LimitSec   int
	Targets    []PlanTarget
	Unread     []string
}

func (p CollectPlan) SeveralAccounts() bool { return len(p.Targets)+len(p.Unread) > 1 }

func (p CollectPlan) Nothing() bool { return p.NothingKey != "" }

func (p CollectPlan) RefusesUnreadChatOnly(read map[string]bool) bool {
	if p.NothingKey != CollectNothingChatsOnly || len(p.Unread) == 0 {
		return false
	}
	for _, slug := range p.Unread {
		if read[slug] {
			return false
		}
	}
	return true
}

func (p CollectPlan) Reason(remainingSec int, tr *Translator) string {
	switch p.NothingKey {
	case CollectNothingBackoff:
		return tr.T(p.NothingKey, IntParam("reste", int64(remainingSec)))
	case CollectNothingBusy:
		return tr.T(p.NothingKey, StringParam("genre", p.GenreLabel()))
	case CollectNothingChatsOnly:
		return tr.T(p.NothingKey, StringParam("prog", tr.Prog))
	}
	return tr.T(p.NothingKey)
}

func (p CollectPlan) GenreLabel() string {
	if p.Genre == CollectGenreChats {
		return "Teams"
	}
	return p.Genre
}

// The back-off and the lock are not read here: the caller applies them (see CollectBackoffPlan).
func PlanCollection(in CollectPlanInput) CollectPlan {
	if len(in.Accounts) == 0 {
		return CollectPlan{NothingKey: CollectNothingNoAccount}
	}
	if in.Teams {
		return planTeams(in)
	}
	return planMails(in)
}

// Visits every account at any hour: the working window only decides when the agent is woken.
func planMails(in CollectPlanInput) CollectPlan {
	plan := CollectPlan{Route: CollectRouteComplete, Genre: CollectGenreMails, LockName: CollectLockMails,
		LimitSec: DefaultLoopMaxSeconds}
	for _, a := range in.Accounts {
		if a.ChatsOnly {
			plan.Unread = append(plan.Unread, a.Account.Slug)
			continue
		}
		plan.Targets = append(plan.Targets, PlanTarget{Account: a.Account, Space: a.Space, Route: CollectRouteComplete})
	}
	if len(plan.Targets) == 0 {
		plan.NothingKey = CollectNothingChatsOnly
	}
	return plan
}

func planTeams(in CollectPlanInput) CollectPlan {
	plan := CollectPlan{Route: ChatsRoute, Genre: CollectGenreChats, LockName: CollectLockChats,
		LimitSec: TeamsLoopMaxSeconds}
	for _, a := range in.Accounts {
		if a.ReadsChats {
			plan.Targets = append(plan.Targets, PlanTarget{Account: a.Account, Space: a.Space, Route: ChatsRoute})
		}
	}
	if len(plan.Targets) == 0 {
		plan.NothingKey = CollectNothingNoChat
	}
	return plan
}

// A throttled call waits out its back-off unless forced.
func CollectBackoffPlan(plan CollectPlan, force bool, remainingSec int) CollectPlan {
	if plan.Nothing() || force || remainingSec <= 0 {
		return plan
	}
	return CollectPlan{NothingKey: CollectNothingBackoff, Route: plan.Route, Genre: plan.Genre,
		LockName: plan.LockName, LimitSec: plan.LimitSec}
}

type AccountPassOptions struct {
	PassOptions       PassOptions
	ForceTeamChannels bool
	Calendars         string   // the account's own calendars, "" for the general ones
	NoteRefs          []string // the account's own notes chats, nil for the general ones
}

func PassOptionsFor(target PlanTarget, teams, force bool) AccountPassOptions {
	opts := AccountPassOptions{Calendars: target.Account.Agendas}
	switch {
	case !teams:
		opts.PassOptions = PassOptions{WithoutTeams: true}
	case target.Route == ChatsRoute:
		opts.PassOptions = PassOptions{TeamsOnly: true}
		opts.ForceTeamChannels = force
	default:
		opts.PassOptions = PassOptions{NotesOnly: true}
	}
	if refs := ConfiguredNoteRefs(target.Account.ChatsNotes); len(refs) > 0 {
		opts.NoteRefs = refs
	}
	return opts
}

func CollectMode(shadowFlag bool, stored string) string {
	if shadowFlag {
		return "ombre" //nolint:misspell // stored mode shared with Python
	}
	if stored == "ombre" { //nolint:misspell // stored mode shared with Python
		return stored
	}
	return "reel" //nolint:misspell // stored mode shared with Python
}

// Never in shadow mode, never on a dry run: no wake-up is signaled.
func CollectNeedsNotifier(mode string, dryRun bool) bool {
	return mode == "reel" && !dryRun
}

const (
	HandoverConnectorNotPorted = "connector_not_ported"
	HandoverNotesNotifier      = "notes_notifier"
)

// Read before any write, lock or output: configuration facts only.
type CollectHandoverInput struct {
	Accounts       []Compte
	NativeProvider func(provider string) bool
	NotifierNeeded bool
	NotifyMode     string // already validated
	NotesNative    bool
}

// Never a pass half done. Answers "" when the call runs; otherwise the code of the first reason.
func CollectHandover(in CollectHandoverInput) (code, detail string) {
	for _, a := range in.Accounts {
		if in.NativeProvider == nil || !in.NativeProvider(strings.TrimSpace(a.Provider)) {
			return HandoverConnectorNotPorted, a.Provider
		}
	}
	if in.NotifierNeeded && in.NotifyMode == "notes" && !in.NotesNative {
		return HandoverNotesNotifier, in.NotifyMode
	}
	return "", ""
}
