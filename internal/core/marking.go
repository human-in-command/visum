// Inbox marking (visum#843), pure: what Visum may flag or star in the owner's mailbox so that what a human must see
// shows where the owner looks. A mark is a write at the provider: it is planned here from stored facts, never from the
// text of a mail, held by the kill switch and the hourly cap, and never replayed. Visum only adds marks; it removes
// only a mark it set itself, never one the owner set.

package core

import (
	"slices"
	"strconv"
)

// MarkKind is how a mail is marked at its provider.
type MarkKind string

// The kinds of mark.
const (
	MarkFlag MarkKind = "flag"
	MarkStar MarkKind = "star"
)

// MarkState is what became of a mark, as recorded.
type MarkState string

// The recorded states of a mark. MarkNone is a mail with no record.
const (
	MarkNone      MarkState = ""
	MarkReserved  MarkState = "reserved"  // the write was about to leave: unknown if it did
	MarkSet       MarkState = "set"       // Visum set it
	MarkOwner     MarkState = "owner"     // the mail was already marked: not Visum's, never removed
	MarkRemoved   MarkState = "removed"   // Visum set it, then removed it
	MarkFailed    MarkState = "failed"    // certainly not set
	MarkUncertain MarkState = "uncertain" // it may have been set
)

// The settings of marking: whether it is on, and since when. Only the mails collected since it was turned on are marked
// by the code, so that turning it on never flags a whole backlog.
const (
	SettingMarking  = "marking"
	MarkingSinceKey = "marking.since"
)

// The origins of a mark.
const (
	MarkByCode    = "code"
	MarkByCommand = "command"
)

// MarkRefPrefix starts the reference of the authorization of a mark, the equivalent of `PF-N` for a send.
const MarkRefPrefix = "MK-"

// AuthorizeMark issues the authorization of one mark write (action `mark`) from its recorded reservation. A mark has no
// pre-flight: no text leaves. It refuses without a reservation, an account or a mail.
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

// MarkKindOf is the kind a connector marks with, false when it declares none.
func MarkKindOf(connector string) (MarkKind, bool) {
	d, ok := ConnectorDescriptorOf(connector)
	if !ok || len(d.Marks) == 0 {
		return "", false
	}
	return d.Marks[0], true
}

// MarkCandidate is one open mail as the marking decision reads it.
type MarkCandidate struct {
	MessageID   int64
	Connector   string
	ChannelType string
	State       string // the derived processing state (ProcessingStateOf)
	CollectedAt string // UTC ISO
	OwnerMarked bool   // the owner had marked it when it was collected
	Record      MarkState
}

// MarkGate is what holds or opens the marks the code writes on its own.
type MarkGate struct {
	Enabled      bool
	Since        string // UTC ISO of the turn-on, "" when unknown: nothing is planned
	Suspended    bool   // the kill switch of automatic writes
	SentLastHour int    // marks the code attempted in the last hour
	HourlyCap    int
}

// PlannedMark is one mark to write.
type PlannedMark struct {
	MessageID int64
	Kind      MarkKind
}

// MarkPlan is what the code marks now, and the mails that wait because the gate holds them.
type MarkPlan struct {
	Mark []PlannedMark
	Held []int64
}

// LeftToHuman reports whether triage leaves a message in this state to a human: it is to handle, or it waits for the
// owner to validate a proposal.
func LeftToHuman(state string) bool { return slices.Contains(TriageVisibleStates, state) }

// PlanMarks decides which mails the code marks by itself. A mail is planned once: any record of it, whatever became of
// the write, stops it, and so does a mark the owner had already set.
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

// OwnerMailFacts are the facts of a mail read again at its source, as they may be stored beside its mark record. A
// flag or star Visum set, or may have set, is not the owner's: it is never stored as `flagged`, which the follow rules
// read as the owner's own word.
func OwnerMailFacts(f SourceMailFacts, record MarkState) SourceMailFacts {
	switch record { //nolint:exhaustive // in every other state the flag read is not Visum's
	case MarkSet, MarkReserved, MarkUncertain:
		f.Flagged = false
	}
	return f
}

// PlanUnmark reports whether Visum may remove a mark: only one it recorded as set by itself.
func PlanUnmark(record MarkState) bool { return record == MarkSet }

// MarkCommandAnswer is what `message mark` does with a mail that already has a record.
type MarkCommandAnswer int

// The answers of PlanMarkCommand.
const (
	MarkWriteNow     MarkCommandAnswer = iota // write it
	MarkAlreadyDone                           // Visum already set it: nothing to write
	MarkRefuseUnsure                          // a write may have left: never replayed
)

// PlanMarkCommand decides a mark asked by command. A certain failure, a removed mark and an owner's mark (read again at
// the source by the connector) may be written; a write whose outcome is unknown is never replayed.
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

// MarkOutcome is the state a mark takes from the failure of its write (nil: it answered), and whether the record is
// dropped instead: a dead sign-in sent nothing and says nothing about this mail, which stays pending.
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

// MarkingStatus is what `welcome` and `state` say of marking.
type MarkingStatus struct {
	Enabled                    bool
	Pending, Failed, Uncertain int
}

// MarkingStatusValue is the `marking` object of `welcome` and `state`.
func MarkingStatusValue(s MarkingStatus) Value {
	return ObjectValue(NewOrderedObject(
		Field{Key: "enabled", Value: BoolValue(s.Enabled)},
		Field{Key: "pending", Value: IntValue(int64(s.Pending))},
		Field{Key: "failed", Value: IntValue(int64(s.Failed))},
		Field{Key: "uncertain", Value: IntValue(int64(s.Uncertain))},
	))
}

// MarkJournalKind is the kind of the journal line of a mark, uncertain when its outcome is unknown.
func MarkJournalKind(connector string, uncertain bool) string {
	kind := connector + "-mark"
	if uncertain {
		kind += SendJournalUncertainSuffix
	}
	return kind
}
