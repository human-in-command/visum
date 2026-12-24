// The dry run of a follow rule (visum#809): over the messages of a period, what the active rules decide
// today and what they would with the proposed one. Pure: rules and messages are values handed in.

package core

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"
)

const MaxFollowTestIDs = 20

const MaxFollowTestSenders = 50

type FollowTestMessage struct {
	ID          int64
	HumanAuthor bool
	Input       IncomingFollowInput
}

type FollowTestChange struct {
	From, To string
	Count    int
	IDs      []int64
}

type FollowTestSender struct {
	PersonID *int64
	Name     string
	Address  string
	Messages int
}

type FollowTestResult struct {
	Messages     int
	Decided      int
	DecidedHuman int
	Changes      []FollowTestChange
	Replaces     []int64
	Senders      []FollowTestSender
	SendersTotal int
}

func CountFollowTest(current []FollowRule, proposed FollowConditionRule, messages []FollowTestMessage) FollowTestResult {
	newest := int64(math.MaxInt64)
	candidate := FollowRule{
		ID: &newest, Level: proposed.Level, Priority: proposed.Priority,
		Conditions: &FollowConditions{When: proposed.When, Unless: proposed.Unless},
	}
	out := FollowTestResult{Messages: len(messages), Changes: []FollowTestChange{}, Replaces: []int64{}}
	after := []FollowRule{}
	for _, rule := range current {
		if key, ok := FollowTargetKey(rule); ok && key == proposed.TargetKey() && rule.ID != nil {
			out.Replaces = append(out.Replaces, *rule.ID)
			continue
		}
		after = append(after, rule)
	}
	after = append(after, candidate)
	changes := map[[2]string]*FollowTestChange{}
	senders := map[string]*FollowTestSender{}
	for _, m := range messages {
		today := ResolveIncomingFollow(current, m.Input)
		then := ResolveIncomingFollow(after, m.Input)
		if then.Rule != nil && then.Rule.ID != nil && *then.Rule.ID == newest {
			out.Decided++
			if m.HumanAuthor {
				out.DecidedHuman++
			}
			addFollowTestSender(senders, m.Input)
		}
		if today.Level == then.Level {
			continue
		}
		key := [2]string{today.Level, then.Level}
		if changes[key] == nil {
			changes[key] = &FollowTestChange{From: today.Level, To: then.Level, IDs: []int64{}}
		}
		changes[key].Count++
		if len(changes[key].IDs) < MaxFollowTestIDs {
			changes[key].IDs = append(changes[key].IDs, m.ID)
		}
	}
	for _, change := range changes {
		out.Changes = append(out.Changes, *change)
	}
	slices.SortFunc(out.Changes, func(a, b FollowTestChange) int {
		return cmp.Or(cmp.Compare(followLevelRank(a.From), followLevelRank(b.From)),
			cmp.Compare(followLevelRank(a.To), followLevelRank(b.To)))
	})
	out.Senders, out.SendersTotal = followTestSenderList(senders)
	return out
}

func addFollowTestSender(senders map[string]*FollowTestSender, in IncomingFollowInput) {
	key := followTestSenderKey(in)
	if key == "" {
		return
	}
	sender := senders[key]
	if sender == nil {
		sender = &FollowTestSender{PersonID: in.AuthorPersonID, Name: in.AuthorName, Address: in.AuthorMail}
		senders[key] = sender
	}
	sender.Messages++
}

func followTestSenderKey(in IncomingFollowInput) string {
	switch {
	case in.AuthorPersonID != nil:
		return "person:" + strconv.FormatInt(*in.AuthorPersonID, 10)
	case in.AuthorMail != "":
		return "address:" + strings.ToLower(in.AuthorMail)
	case in.AuthorName != "":
		return "name:" + in.AuthorName
	}
	return ""
}

func followTestSenderList(senders map[string]*FollowTestSender) ([]FollowTestSender, int) {
	list := make([]FollowTestSender, 0, len(senders))
	for _, sender := range senders {
		list = append(list, *sender)
	}
	slices.SortFunc(list, func(a, b FollowTestSender) int {
		return cmp.Or(cmp.Compare(b.Messages, a.Messages), cmp.Compare(a.Name, b.Name),
			cmp.Compare(followTestPersonID(a), followTestPersonID(b)), cmp.Compare(a.Address, b.Address))
	})
	total := len(list)
	if total > MaxFollowTestSenders {
		list = list[:MaxFollowTestSenders]
	}
	return list, total
}

func followTestPersonID(sender FollowTestSender) int64 {
	if sender.PersonID == nil {
		return 0
	}
	return *sender.PersonID
}
