// Inbox marking (visum#843), pure. A mark is a provider write: planned from stored facts only, never from mail text.
// Held by the kill switch and the hourly cap, never replayed. Visum adds and removes only its own marks, never the owner's.

package core

import (
	"slices"
	"strconv"
)

type MarkKind string

const (
	MarkFlag MarkKind = "flag"
	MarkStar MarkKind = "star"
)

type MarkState string

// MarkNone: a mail with no record.
const (
	MarkNone      MarkState = ""
	MarkReserved  MarkState = "reserved" // the write was about to leave: unknown if it did
	MarkSet       MarkState = "set"
	MarkOwner     MarkState = "owner" // the mail was already marked: not Visum's, never removed
	MarkRemoved   MarkState = "removed"
	MarkFailed    MarkState = "failed"    // certainly not set
	MarkUncertain MarkState = "uncertain" // it may have been set
)

// Only mails collected after it was turned on are marked: turning it on never flags a backlog.
const (
	SettingMarking  = "marking"
	MarkingSinceKey = "marking.since"
)

const (
	MarkByCode    = "code"
	MarkByCommand = "command"
)

const MarkRefPrefix = "MK-"

// A mark has no pre-flight: no mail text leaves with it.
func AuthorizeMark(markID int64, subject, messageRef string, tr *Translator) (WriteAuthorization, error) {
	if markID <= 0 {
		return WriteAuthorization{}, NewRefusals(withoutAuthorizationRefusal(tr))
	}
	issued := issueWriteAuthorization(MarkRefPrefix+strconv.FormatInt(markID, 10),
		AuthorizedWrite{Subject: subject, Action: PreflightActionMark, TargetRef: messageRef})
	if !issued.Valid() {
		return WriteAuthorization{}, NewRefusals(withoutAuthorizationRefusal(tr))
	}
	return issued, nil
}

func MarkKindOf(connector string) (MarkKind, bool) {
	d, ok := ConnectorDescriptorOf(connector)
	if !ok || len(d.Marks) == 0 {
		return "", false
	}
	return d.Marks[0], true
}

type MarkCandidate struct {
	MessageID   int64
	Connector   string
	ChannelType string
	State       string
	CollectedAt string // UTC ISO
	OwnerMarked bool   // the owner had marked it when it was collected
	Record      MarkState
}

type MarkGate struct {
	Enabled      bool
	Since        string // UTC ISO of the turn-on, "" when unknown: nothing is planned
	Suspended    bool   // the kill switch of automatic writes
	SentLastHour int    // marks the code attempted in the last hour
	HourlyCap    int
}

type PlannedMark struct {
	MessageID int64
	Kind      MarkKind
}

type MarkPlan struct {
	Mark []PlannedMark
	Held []int64
}

func LeftToHuman(state string) bool { return slices.Contains(TriageVisibleStates, state) }

// A mail is planned once: any record stops it, and so does a mark the owner already set.
func PlanMarks(gate MarkGate, candidates []MarkCandidate) MarkPlan {
	plan := MarkPlan{}
	if !gate.Enabled || gate.Since == "" {
		return plan
	}
	room := max(gate.HourlyCap-gate.SentLastHour, 0)
	for _, c := range candidates {
		kind, marks := MarkKindOf(c.Connector)
		if !marks || c.ChannelType != ChannelMail || !LeftToHuman(c.State) || c.CollectedAt < gate.Since ||
			c.OwnerMarked || c.Record != MarkNone {
			continue
		}
		if gate.Suspended || len(plan.Mark) >= room {
			plan.Held = append(plan.Held, c.MessageID)
			continue
		}
		plan.Mark = append(plan.Mark, PlannedMark{MessageID: c.MessageID, Kind: kind})
	}
	return plan
}

// A flag or star Visum set, or may have set, is never stored as `flagged`: the follow rules would read it as the owner's word.
func OwnerMailFacts(f SourceMailFacts, record MarkState) SourceMailFacts {
	switch record { //nolint:exhaustive // in every other state the flag read is not Visum's
	case MarkSet, MarkReserved, MarkUncertain:
		f.Flagged = false
	}
	return f
}

// Only a mark Visum recorded as set itself is ever removed.
func PlanUnmark(record MarkState) bool { return record == MarkSet }

type MarkCommandAnswer int

const (
	MarkWriteNow MarkCommandAnswer = iota
	MarkAlreadyDone
	MarkRefuseUnsure // a write may have left: never replayed
)

// An unknown outcome is never replayed; a certain failure or a removed mark may be written again.
func PlanMarkCommand(record MarkState) MarkCommandAnswer {
	switch record { //nolint:exhaustive // in every other state the mark may be written
	case MarkSet:
		return MarkAlreadyDone
	case MarkReserved, MarkUncertain:
		return MarkRefuseUnsure
	default:
		return MarkWriteNow
	}
}

// A dead sign-in sent nothing about this mail: the record is released, the mail stays pending.
func MarkOutcome(failure error, already bool) (state MarkState, release bool) {
	switch {
	case failure == nil && already:
		return MarkOwner, false
	case failure == nil:
		return MarkSet, false
	case WriteMayHaveLeft(failure):
		return MarkUncertain, false
	case IsAuthFailure(failure):
		return MarkFailed, true
	default:
		return MarkFailed, false
	}
}

type MarkingStatus struct {
	Enabled                    bool
	Pending, Failed, Uncertain int
}

func MarkingStatusValue(s MarkingStatus) Value {
	return ObjectValue(NewOrderedObject(
		Field{Key: "enabled", Value: BoolValue(s.Enabled)},
		Field{Key: "pending", Value: IntValue(int64(s.Pending))},
		Field{Key: "failed", Value: IntValue(int64(s.Failed))},
		Field{Key: "uncertain", Value: IntValue(int64(s.Uncertain))},
	))
}

func MarkJournalKind(connector string, uncertain bool) string {
	kind := connector + "-mark"
	if uncertain {
		kind += SendJournalUncertainSuffix
	}
	return kind
}
