// Pure rules that decide which accounts one `collect` call visits and by which route (ported from `cmd_collecter`
// and its helpers in `assistant/services_collecte.py`): the slot of a space, the route of each account, the reasons a
// call does nothing, and the options of each account's pass. No database, no clock, no I/O: the caller injects the
// accounts, the time and the settings it read.

package core

import (
	"strings"
	"time"
)

// The routes of a collection call and the genre of its passes.
const (
	CollectRouteComplete = PassKindComplete // mails + calendars + the rest, in the slot
	CollectRouteTeams    = PassKindTeams    // chats + notes chat + hot-chat loop
	CollectRouteNotes    = PassKindNotes    // the owner's notes chat only
	collectRouteNone     = "rien"           //nolint:misspell // route name shared with Python

	CollectGenreMails = "mails"
	CollectGenreTeams = "teams"

	CollectLockMails = "collecte" //nolint:misspell // lock file name shared with Python
	CollectLockTeams = "teams"
)

// SlotWindow is the general collection window, as CollectionWindow read it. RawStart and RawEnd are the texts of
// the two hours as the file holds them: a refusal quotes them as they are.
type SlotWindow struct {
	StartHour    int
	EndHour      int
	WeekdaysOnly bool
	RawStart     string
	RawEnd       string
}

// InSpaceSlot says whether now falls in the collection slot of a space (`_creneau`): the hours and the working-days
// key of the space win, field by field, over the general window.
func InSpaceSlot(now time.Time, loc *time.Location, window SlotWindow, space *Espace) bool {
	start, end, weekdays := window.StartHour, window.EndHour, window.WeekdaysOnly
	if space != nil {
		if space.HourStart != nil {
			start = *space.HourStart
		}
		if space.HourEnd != nil {
			end = *space.HourEnd
		}
		if space.WeekdaysOnly != nil {
			weekdays = *space.WeekdaysOnly
		}
	}
	return InWindow(now, loc, start, end, weekdays)
}

// PlanAccount is one account the filters kept, with what the plan needs to know of it.
type PlanAccount struct {
	Account    Compte
	Space      *Espace // nil when the account names a space the file does not declare
	ReadsChats bool    // its connector reads chats (`CHATS = False` is the only way to say no)
}

// CollectPlanInput is what the plan reads: the accounts, the call's flags, the time and the settings.
type CollectPlanInput struct {
	Accounts      []PlanAccount // active accounts matching the CLI filters, in file order
	Teams         bool          // `--teams`
	Force         bool          // `--force`
	Now           time.Time
	Location      *time.Location
	Window        SlotWindow
	NotesOffHours bool     // the collection section setting notes_hors_creneau
	NoteRefs      []string // the collection section setting chats_notes, already split
}

// PlanTarget is one account to visit and the route of its pass.
type PlanTarget struct {
	Account Compte
	Space   *Espace
	Route   string
}

// Why a collection call does nothing, as the key of its message.
const (
	CollectNothingNoAccount    = "msg.services_collecte.no_account_paused"
	CollectNothingNoChat       = "msg.services_collecte.no_chat_account"
	CollectNothingOutside      = "msg.services_collecte.outside_hours"
	CollectNothingOutsideSpace = "msg.services_collecte.outside_hours_space"
	CollectNothingBackoff      = "msg.services_collecte.backoff"
	CollectNothingBusy         = "msg.services_collecte.already_running_kind"
)

// CollectPlan is the decision of a collection call. A call that does nothing carries the key of its reason (the
// `fait: false` answer); otherwise the targets, the route that names the call, its genre and the lock it takes.
type CollectPlan struct {
	NothingKey string // empty when there is something to do
	Route      string // CollectRouteComplete, or CollectRouteTeams, or CollectRouteNotes
	Genre      string
	LockName   string
	LimitSec   int
	Targets    []PlanTarget
}

// Nothing says whether the call does nothing.
func (p CollectPlan) Nothing() bool { return p.NothingKey != "" }

// Reason is the answer of a call that does nothing, translated.
func (p CollectPlan) Reason(window SlotWindow, remainingSec int, tr *Translator) string {
	switch p.NothingKey {
	case CollectNothingOutside, CollectNothingOutsideSpace:
		return tr.T(p.NothingKey, StringParam("debut", window.RawStart), StringParam("fin", window.RawEnd))
	case CollectNothingBackoff:
		return tr.T(p.NothingKey, IntParam("reste", int64(remainingSec)))
	case CollectNothingBusy:
		return tr.T(p.NothingKey, StringParam("genre", p.GenreLabel()))
	}
	return tr.T(p.NothingKey)
}

// GenreLabel is how the lock-busy and throttling messages name the genre of the call.
func (p CollectPlan) GenreLabel() string {
	if p.Genre == CollectGenreTeams {
		return "Teams"
	}
	return p.Genre
}

// PlanCollection decides which accounts a call visits, by which route, or why it does nothing (the first half of
// `cmd_collecter`). The back-off and the lock are not read here: they need the database, and the caller applies
// them to the plan (see CollectBackoffPlan).
func PlanCollection(in CollectPlanInput) CollectPlan {
	if len(in.Accounts) == 0 {
		return CollectPlan{NothingKey: CollectNothingNoAccount}
	}
	if in.Teams {
		return planTeams(in)
	}
	return planMails(in)
}

func planMails(in CollectPlanInput) CollectPlan {
	plan := CollectPlan{Route: CollectRouteComplete, Genre: CollectGenreMails, LockName: CollectLockMails,
		LimitSec: DefaultLoopMaxSeconds}
	for _, a := range in.Accounts {
		if in.Force || InSpaceSlot(in.Now, in.Location, in.Window, a.Space) {
			plan.Targets = append(plan.Targets, PlanTarget{Account: a.Account, Space: a.Space, Route: CollectRouteComplete})
		}
	}
	if len(plan.Targets) == 0 {
		plan.NothingKey = CollectNothingOutsideSpace
	}
	return plan
}

func planTeams(in CollectPlanInput) CollectPlan {
	plan := CollectPlan{Genre: CollectGenreTeams, LockName: CollectLockTeams, LimitSec: TeamsLoopMaxSeconds}
	generalSlot := InSpaceSlot(in.Now, in.Location, in.Window, nil)
	minute := in.Now.In(in.Location).Minute()
	sawTeams, readers := false, 0
	for _, a := range in.Accounts {
		if !a.ReadsChats {
			continue
		}
		readers++
		slot := generalSlot || InSpaceSlot(in.Now, in.Location, in.Window, a.Space)
		route := TeamsRoute(in.NotesOffHours, in.NoteRefs, slot, in.Force, minute)
		if route == collectRouteNone {
			continue
		}
		sawTeams = sawTeams || route == CollectRouteTeams
		plan.Targets = append(plan.Targets, PlanTarget{Account: a.Account, Space: a.Space, Route: route})
	}
	switch {
	case readers == 0:
		plan.NothingKey = CollectNothingNoChat
	case len(plan.Targets) == 0:
		plan.NothingKey = CollectNothingOutside
	case sawTeams:
		plan.Route = CollectRouteTeams
	default:
		plan.Route = CollectRouteNotes
	}
	return plan
}

// CollectBackoffPlan turns a plan into the refusal of a call held by the provider's throttling: a call that is not
// forced and still has seconds to wait does nothing (`_recul_restant`). A plan that already does nothing is kept.
func CollectBackoffPlan(plan CollectPlan, force bool, remainingSec int) CollectPlan {
	if plan.Nothing() || force || remainingSec <= 0 {
		return plan
	}
	return CollectPlan{NothingKey: CollectNothingBackoff, Route: plan.Route, Genre: plan.Genre,
		LockName: plan.LockName, LimitSec: plan.LimitSec}
}

// AccountPassOptions are the options of the pass of one account (`base_options` and `_options_compte`).
type AccountPassOptions struct {
	PassOptions       PassOptions
	ForceTeamChannels bool     // `--force` on a Teams route
	Calendars         string   // the account's own calendars, "" for the general ones
	NoteRefs          []string // the account's own notes chats, nil for the general ones
}

// PassOptionsFor is the option set of one target.
func PassOptionsFor(target PlanTarget, teams, force bool) AccountPassOptions {
	opts := AccountPassOptions{Calendars: target.Account.Agendas}
	switch {
	case !teams:
		opts.PassOptions = PassOptions{WithoutTeams: true}
	case target.Route == CollectRouteTeams:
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

// CollectMode is the mode of the call (`_mode`): shadow when asked, else the stored setting when it names one of the
// two modes, else real.
func CollectMode(shadowFlag bool, stored string) string {
	if shadowFlag {
		return "ombre" //nolint:misspell // stored mode shared with Python
	}
	if stored == "ombre" { //nolint:misspell // stored mode shared with Python
		return stored
	}
	return "reel" //nolint:misspell // stored mode shared with Python
}

// CollectNeedsNotifier says whether the call signals wake-ups at all: never in shadow mode, never on a dry run.
func CollectNeedsNotifier(mode string, dryRun bool) bool {
	return mode == "reel" && !dryRun
}

// SearchIndexActive is `[recherche] actif` (`Reglages.actif`): everything but `0`, `non` and `false` turns the
// end-of-pass indexing on, as the file holds it. A file that says nothing leaves it on, and off on Windows.
func SearchIndexActive(raw string, present, windows bool) bool {
	if !present {
		return !windows
	}
	switch raw {
	case "0", "non", "false":
		return false
	}
	return true
}

// Why a call is handed to Python, as a stable code.
const (
	HandoverConnectorNotPorted = "connector_not_ported"
	HandoverNotesNotifier      = "notes_notifier"
	HandoverSearchIndex        = "search_index"
)

// CollectHandoverInput is what the hand-over decision reads. It reads configuration facts only: it is taken before
// any write, any lock and any output.
type CollectHandoverInput struct {
	Accounts       []Compte // every account the filters kept, before any slot or route cut
	NativeProvider func(provider string) bool
	NotifierNeeded bool   // CollectNeedsNotifier
	NotifyMode     string // `[notification] mode`, already validated
	NotesNative    bool   // the notes channel is written natively
	SearchActive   bool   // SearchIndexActive
	Teams          bool
	DryRun         bool
}

// CollectHandover decides whether the whole command line goes to Python (`handToPython`): never a pass half native,
// half Python. It answers the code of the first reason and its detail, or "" when the call stays native.
func CollectHandover(in CollectHandoverInput) (code, detail string) {
	for _, a := range in.Accounts {
		if in.NativeProvider == nil || !in.NativeProvider(strings.TrimSpace(a.Provider)) {
			return HandoverConnectorNotPorted, a.Provider
		}
	}
	if in.NotifierNeeded && in.NotifyMode == "notes" && !in.NotesNative {
		return HandoverNotesNotifier, in.NotifyMode
	}
	if in.SearchActive && !in.DryRun && !in.Teams {
		return HandoverSearchIndex, "[recherche] actif" //nolint:misspell // setting name shared with Python
	}
	return "", ""
}
