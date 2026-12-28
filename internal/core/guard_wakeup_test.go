package core

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func incoming(id int64, seconds int, changes ...func(*WakeupMessage)) WakeupMessage {
	m := WakeupMessage{ID: id, ChannelID: 1, ChannelType: ChannelTypeChat1a1, Incoming: true, ReceivedAt: wakeAt(seconds)}
	for _, change := range changes {
		change(&m)
	}
	return m
}

func inChannel(id int64) func(*WakeupMessage) { return func(m *WakeupMessage) { m.ChannelID = id } }
func postponedAt(s int) func(*WakeupMessage) {
	return func(m *WakeupMessage) { m.PostponedAt = wakeAt(s) }
}
func urgent(m *WakeupMessage)        { m.Urgency = urgencyImmediate }
func covered(m *WakeupMessage)       { m.AutoMandate = true }
func toScope(m *WakeupMessage)       { m.Incoming, m.ToScope = false, true }
func withoutReason(m *WakeupMessage) { m.Incoming = false }
func ownerNotes(m *WakeupMessage) {
	m.Incoming, m.OwnerNotes, m.ChannelType = false, true, ChannelNotes
}
func ownerMsg(id int64, seconds int, changes ...func(*WakeupMessage)) WakeupMessage {
	m := WakeupMessage{ID: id, ChannelID: 1, ChannelType: ChannelTypeChat1a1, Owner: true, ReceivedAt: wakeAt(seconds)}
	for _, change := range changes {
		change(&m)
	}
	return m
}
func answeredMsg(id int64, seconds int, changes ...func(*WakeupMessage)) WakeupMessage {
	m := WakeupMessage{ID: id, ChannelID: 1, ChannelType: ChannelTypeChat1a1, Incoming: true, Answered: true, ReceivedAt: wakeAt(seconds)}
	for _, change := range changes {
		change(&m)
	}
	return m
}
func reactedAfterSendMsg(id int64, seconds int, changes ...func(*WakeupMessage)) WakeupMessage {
	m := WakeupMessage{ID: id, ChannelID: 1, ChannelType: ChannelTypeChat1a1, Incoming: true, ReactedAfterSend: true, ReceivedAt: wakeAt(seconds)}
	for _, change := range changes {
		change(&m)
	}
	return m
}
func unnamedInGroup(m *WakeupMessage) {
	m.ChannelType, m.MentionsOwner = ChannelTypeGroupChat, ptr(false)
}

func burstOf(pairs ...int) []BurstMessage {
	out := []BurstMessage{}
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, BurstMessage{ID: int64(pairs[i]), ReceivedAt: wakeAt(pairs[i+1])})
	}
	return out
}

func planLines(t *testing.T, state WakeupState) []string {
	t.Helper()
	state.Zone = parisZone(t)
	plan, err := PlanWakeups(state, mustTranslator(t, "en"))
	if err != nil {
		t.Fatalf("PlanWakeups: %v", err)
	}
	lines := []string{}
	for _, w := range plan.Wakeups {
		line := fmt.Sprintf("%s %v", w.Reason, w.MessageIDs)
		if w.MergeInto != nil {
			line += fmt.Sprintf(" into %d", *w.MergeInto)
		}
		if w.Detail == "" || strings.Contains(w.Detail, "regles.") {
			t.Errorf("wake-up without a detail: %+v", w)
		}
		lines = append(lines, line)
	}
	for _, p := range plan.Postponed {
		lines = append(lines, fmt.Sprintf("wait %d %v", p.ChannelID, p.MessageIDs))
		if p.PostponedAt == "" || p.LastReceivedAt == "" || len(p.Messages) != len(p.MessageIDs) {
			t.Errorf("postponed conversation half filled: %+v", p)
		}
	}
	return lines
}

func TestPlanWakeups(t *testing.T) {
	burst := map[int64][]BurstMessage{1: burstOf(1, 0, 2, 45, 3, 90)}
	three := []WakeupMessage{incoming(1, 0), incoming(2, 45), incoming(3, 90)}
	heldThree := []WakeupMessage{incoming(1, 0, postponedAt(100)), incoming(2, 45, postponedAt(100)), incoming(3, 90, postponedAt(100))}
	for _, c := range []struct {
		name  string
		state WakeupState
		want  []string
	}{
		{"nothing", WakeupState{Now: wakeAt(0)}, []string{}},
		{"nothing to say, waits for the checkpoint", WakeupState{Now: wakeAt(0), NewMessages: []WakeupMessage{incoming(1, 0, withoutReason)}}, []string{}},
		{"each reason once, in order", WakeupState{Now: wakeAt(0), NewMessages: []WakeupMessage{incoming(5, 0, toScope), incoming(4, 0), incoming(3, 0, urgent), incoming(2, 0, covered), incoming(1, 0, ownerNotes)}},
			[]string{"titulaire [1]", "canal_auto [2]", "urgent [3]", "message_entrant [4]", "sujet_a_cadrer [5]"}}, //nolint:misspell // stored reasons
		{"several messages, one wake-up", WakeupState{Now: wakeAt(0), NewMessages: []WakeupMessage{incoming(1, 0), incoming(2, 0, inChannel(2)), incoming(3, 0)}}, []string{"message_entrant [1 2 3]"}}, //nolint:misspell // stored reason
		{"merged into the open wake-up", WakeupState{Now: wakeAt(0), OpenWakeupID: ptr(int64(12)), OpenOwnerWakeupID: ptr(int64(13)), NewMessages: []WakeupMessage{incoming(1, 0, urgent), incoming(2, 0, ownerNotes)}},
			[]string{"titulaire [2] into 13", "urgent [1] into 12"}}, //nolint:misspell // stored reason

		{"still moving", WakeupState{Now: wakeAt(100), CalmMinutes: 2, NewMessages: three, Bursts: burst}, []string{"wait 1 [1 2 3]"}},
		{"quiet", WakeupState{Now: wakeAt(400), CalmMinutes: 2, PostponedMessages: heldThree, Bursts: burst}, []string{"message_entrant [1 2 3]"}}, //nolint:misspell // stored reason
		{"a fourth message does not hold the others", WakeupState{Now: wakeAt(400), CalmMinutes: 2, PostponedMessages: heldThree, NewMessages: []WakeupMessage{incoming(4, 395)},
			Bursts: map[int64][]BurstMessage{1: burstOf(1, 0, 2, 45, 3, 90, 4, 395)}}, []string{"message_entrant [1 2 3 4]"}}, //nolint:misspell // stored reason
		{"a new message does not extend the postponement", WakeupState{Now: wakeAt(340), CalmMinutes: 2, PostponedMessages: heldThree[2:], NewMessages: []WakeupMessage{incoming(4, 335)}}, []string{"message_entrant [4 3]"}}, //nolint:misspell // stored reason
		{"a longer postponement when asked", WakeupState{Now: wakeAt(340), CalmMinutes: 2, MaxPostponeMinutes: 10, PostponedMessages: heldThree[2:], NewMessages: []WakeupMessage{incoming(4, 335)}}, []string{"wait 1 [4 3]"}},
		{"the whole burst goes", WakeupState{Now: wakeAt(300), CalmMinutes: 2, NewMessages: []WakeupMessage{incoming(7, 0)}, Bursts: map[int64][]BurstMessage{1: burstOf(5, -4000, 6, -3000, 7, 0)}}, []string{"message_entrant [5 6 7]"}}, //nolint:misspell // stored reason
		{"the strongest reason of the group", WakeupState{Now: wakeAt(400), CalmMinutes: 2, NewMessages: []WakeupMessage{incoming(1, 0, covered), incoming(2, 1, urgent), incoming(3, 2)}}, []string{"canal_auto [1 2 3]"}},                //nolint:misspell // stored reason
		{"two conversations apart", WakeupState{Now: wakeAt(130), CalmMinutes: 2, NewMessages: []WakeupMessage{incoming(1, 0), incoming(2, 125, inChannel(2))}}, []string{"message_entrant [1]", "wait 2 [2]"}},                            //nolint:misspell // stored reason
		{"the owner's notes never wait", WakeupState{Now: wakeAt(100), CalmMinutes: 2, NewMessages: []WakeupMessage{incoming(9, 99, ownerNotes, inChannel(7)), incoming(1, 95)}}, []string{"titulaire [9]", "wait 1 [1]"}},                 //nolint:misspell // stored reason
		{"a silent message wakes nobody", WakeupState{Now: wakeAt(400), CalmMinutes: 2, NewMessages: []WakeupMessage{incoming(1, 0, withoutReason)}}, []string{}},

		{"the exchange joins the incoming wake-up", WakeupState{Now: wakeAt(400), CalmMinutes: 2, NewMessages: []WakeupMessage{incoming(1, 0), ownerMsg(2, 0)}}, []string{"message_entrant [1 2]"}}, //nolint:misspell // stored reason
		{"an answered message that would not wake stays silent", WakeupState{Now: wakeAt(400), CalmMinutes: 2, NewMessages: []WakeupMessage{answeredMsg(1, 0, withoutReason)}}, []string{}},
		{"the owner's exchange wakes at quiet", WakeupState{Now: wakeAt(400), CalmMinutes: 2, NewMessages: []WakeupMessage{ownerMsg(1, 0)}}, []string{"message_entrant [1]"}}, //nolint:misspell // stored reason
		{"the owner's exchange still moving waits", WakeupState{Now: wakeAt(400), CalmMinutes: 2, NewMessages: []WakeupMessage{ownerMsg(1, 390)}}, []string{"wait 1 [1]"}},
		{"an answered message wakes with the owner", WakeupState{Now: wakeAt(0), CalmMinutes: 2, PostponedMessages: []WakeupMessage{answeredMsg(1, -300, postponedAt(-200))}, NewMessages: []WakeupMessage{ownerMsg(2, -150)}}, []string{"message_entrant [1 2]"}}, //nolint:misspell // stored reason
		{"an answered message alone wakes at quiet", WakeupState{Now: wakeAt(400), CalmMinutes: 2, NewMessages: []WakeupMessage{answeredMsg(1, 0)}}, []string{"message_entrant [1]"}},                                                                              //nolint:misspell // stored reason
		{"two exchanges, one wake-up", WakeupState{Now: wakeAt(400), CalmMinutes: 2, NewMessages: []WakeupMessage{ownerMsg(1, 0), ownerMsg(2, 0, inChannel(2))}}, []string{"message_entrant [1 2]"}},                                                               //nolint:misspell // stored reason
		{"the owner's exchange outside hours", WakeupState{Now: wakeAt(400), CalmMinutes: 2, OutsideHours: true, NewMessages: []WakeupMessage{ownerMsg(1, 0), incoming(2, 0, urgent)}}, []string{}},
		{"reactive frees the owner's exchange", WakeupState{Now: wakeAt(400), CalmMinutes: 2, NewMessages: []WakeupMessage{ownerMsg(1, 390)}, ReactiveUntil: map[int64]string{1: wakeAt(1800)}}, []string{"message_entrant [1]"}},                                //nolint:misspell // stored reason
		{"a pace never holds the owner's exchange", WakeupState{Now: wakeAt(400), CalmMinutes: 2, NewMessages: []WakeupMessage{ownerMsg(1, 0)}, Paces: map[int64]ConversationPace{1: {Minutes: 120, LastWakeupAt: wakeAt(0)}}}, []string{"message_entrant [1]"}}, //nolint:misspell // stored reason
		{"the owner's notes stay immediate", WakeupState{Now: wakeAt(0), CalmMinutes: 2, NewMessages: []WakeupMessage{ownerMsg(1, 0, ownerNotes)}}, []string{"titulaire [1]"}},                                                                                   //nolint:misspell // stored reason
		{"reacted after send wakes at quiet", WakeupState{Now: wakeAt(400), CalmMinutes: 2, PostponedMessages: []WakeupMessage{reactedAfterSendMsg(1, 0, postponedAt(10))}}, []string{"message_entrant [1]"}},                                                    //nolint:misspell // stored reason
		{"reacted after send waits while moving", WakeupState{Now: wakeAt(100), CalmMinutes: 2, NewMessages: []WakeupMessage{reactedAfterSendMsg(1, 50)}}, []string{"wait 1 [1]"}},
		{"reacted after send burst wakes once", WakeupState{Now: wakeAt(400), CalmMinutes: 2, PostponedMessages: []WakeupMessage{reactedAfterSendMsg(1, 0, postponedAt(10)), reactedAfterSendMsg(2, 20, postponedAt(10))}}, []string{"message_entrant [1 2]"}}, //nolint:misspell // stored reason
		{"reacted after send without reason stays silent", WakeupState{Now: wakeAt(400), CalmMinutes: 2, NewMessages: []WakeupMessage{reactedAfterSendMsg(1, 0, withoutReason)}}, []string{}},
		{"reacted after send outside hours stays silent", WakeupState{Now: wakeAt(400), CalmMinutes: 2, OutsideHours: true, NewMessages: []WakeupMessage{reactedAfterSendMsg(1, 0)}}, []string{}},
		{"reacted after send ignores pace", WakeupState{Now: wakeAt(400), CalmMinutes: 2, NewMessages: []WakeupMessage{reactedAfterSendMsg(1, 0)}, Paces: map[int64]ConversationPace{1: {Minutes: 120, LastWakeupAt: wakeAt(0)}}}, []string{"message_entrant [1]"}}, //nolint:misspell // stored reason
		{"reacted after send freed by reactive", WakeupState{Now: wakeAt(400), CalmMinutes: 2, NewMessages: []WakeupMessage{reactedAfterSendMsg(1, 390)}, ReactiveUntil: map[int64]string{1: wakeAt(1800)}}, []string{"message_entrant [1]"}},                       //nolint:misspell // stored reason

		{"reactive, still moving", WakeupState{Now: wakeAt(100), CalmMinutes: 2, NewMessages: three, Bursts: burst, ReactiveUntil: map[int64]string{1: wakeAt(1800)}}, []string{"message_entrant [1 2 3]"}}, //nolint:misspell // stored reason
		{"reactive, over", WakeupState{Now: wakeAt(100), CalmMinutes: 2, NewMessages: three, Bursts: burst, ReactiveUntil: map[int64]string{1: wakeAt(100)}}, []string{"wait 1 [1 2 3]"}},
		{"reactive, another conversation", WakeupState{Now: wakeAt(100), CalmMinutes: 2, NewMessages: three, Bursts: burst, ReactiveUntil: map[int64]string{2: wakeAt(1800)}}, []string{"wait 1 [1 2 3]"}},

		{"paced, quiet", WakeupState{Now: wakeAt(600), CalmMinutes: 2, NewMessages: []WakeupMessage{incoming(3, 0, unnamedInGroup)}, PostponedMessages: []WakeupMessage{incoming(1, -900, unnamedInGroup, postponedAt(-900))},
			Paces: map[int64]ConversationPace{1: {Minutes: 120, LastWakeupAt: wakeAt(-1200)}}}, []string{"wait 1 [3 1]"}},
		{"paced, interval over", WakeupState{Now: wakeAt(600), CalmMinutes: 2, NewMessages: []WakeupMessage{incoming(3, 0, unnamedInGroup)}, PostponedMessages: []WakeupMessage{incoming(1, -900, unnamedInGroup, postponedAt(-900))},
			Paces: map[int64]ConversationPace{1: {Minutes: 120, LastWakeupAt: wakeAt(600 - 7200)}}}, []string{"message_entrant [3 1]"}}, //nolint:misspell // stored reason
		{"paced, never woken", WakeupState{Now: wakeAt(600), CalmMinutes: 2, NewMessages: []WakeupMessage{incoming(3, 0, unnamedInGroup)}, Paces: map[int64]ConversationPace{1: {Minutes: 120}}}, []string{"message_entrant [3]"}}, //nolint:misspell // stored reason
		{"paced, one message names the owner", WakeupState{Now: wakeAt(600), CalmMinutes: 2, NewMessages: []WakeupMessage{incoming(2, 0, unnamedInGroup, func(m *WakeupMessage) { m.MentionsOwner = ptr(true) })},
			PostponedMessages: []WakeupMessage{incoming(1, -900, unnamedInGroup, postponedAt(-900))}, Paces: map[int64]ConversationPace{1: {Minutes: 120, LastWakeupAt: wakeAt(0)}}}, []string{"message_entrant [2 1]"}}, //nolint:misspell // stored reason
		{"paced, only its conversation", WakeupState{Now: wakeAt(600), NewMessages: []WakeupMessage{incoming(1, 0, unnamedInGroup), incoming(2, 0, unnamedInGroup, inChannel(6))},
			Paces: map[int64]ConversationPace{1: {Minutes: 120, LastWakeupAt: wakeAt(0)}}}, []string{"message_entrant [2]", "wait 1 [1]"}}, //nolint:misspell // stored reason
		{"paced, reactive", WakeupState{Now: wakeAt(600), CalmMinutes: 2, NewMessages: []WakeupMessage{incoming(1, 0, unnamedInGroup)}, ReactiveUntil: map[int64]string{1: wakeAt(900)},
			Paces: map[int64]ConversationPace{1: {Minutes: 120, LastWakeupAt: wakeAt(0)}}}, []string{"message_entrant [1]"}}, //nolint:misspell // stored reason

		{"outside hours, the owner's notes only", WakeupState{Now: wakeAt(0), OutsideHours: true, NewMessages: []WakeupMessage{incoming(1, 0, urgent), incoming(2, 0, ownerNotes), incoming(3, 0)}}, []string{"titulaire [2]"}}, //nolint:misspell // stored reason
		{"outside hours, open space", WakeupState{Now: wakeAt(600), CalmMinutes: 2, OutsideHours: true, OpenChannels: map[int64]bool{1: true, 2: true}, NewMessages: []WakeupMessage{incoming(1, 0, urgent), incoming(2, 0, inChannel(2))}}, []string{"urgent [1]"}},
		{"outside hours, open space, still moving", WakeupState{Now: wakeAt(30), CalmMinutes: 2, OutsideHours: true, OpenChannels: map[int64]bool{1: true}, NewMessages: []WakeupMessage{incoming(1, 0, urgent)}}, []string{"wait 1 [1]"}},
		{"outside hours, closed space", WakeupState{Now: wakeAt(600), CalmMinutes: 2, OutsideHours: true, OpenChannels: map[int64]bool{2: true}, NewMessages: []WakeupMessage{incoming(1, 0, urgent), incoming(2, 0, urgent, inChannel(2)), incoming(3, 0, inChannel(3))}}, []string{"urgent [2]", "wait 1 [1]"}},
		{"outside hours, closed space for long", WakeupState{Now: wakeAt(9000), CalmMinutes: 2, OutsideHours: true, OpenChannels: map[int64]bool{}, PostponedMessages: []WakeupMessage{incoming(1, 0, urgent, postponedAt(0))}}, []string{"wait 1 [1]"}},
	} {
		if got := planLines(t, c.state); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}

func TestPlanWakeupsDates(t *testing.T) {
	tr := mustTranslator(t, "en")
	state := WakeupState{Now: wakeAt(130), CalmMinutes: 2, PostponedMessages: []WakeupMessage{incoming(1, 90, postponedAt(100))},
		NewMessages: []WakeupMessage{incoming(2, 125)}, Bursts: map[int64][]BurstMessage{1: burstOf(1, 90, 2, 125, 3, 128)}}
	plan, err := PlanWakeups(state, tr)
	if err != nil || len(plan.Postponed) != 1 {
		t.Fatalf("plan = %+v, %v", plan, err)
	}
	if p := plan.Postponed[0]; p.PostponedAt != wakeAt(100) || p.LastReceivedAt != wakeAt(128) {
		t.Errorf("postponed at %q, last message at %q", p.PostponedAt, p.LastReceivedAt)
	}
	state.PostponedMessages = nil
	if plan, err = PlanWakeups(state, tr); err != nil || plan.Postponed[0].PostponedAt != wakeAt(130) {
		t.Errorf("a first postponement is dated from now: %+v, %v", plan.Postponed, err)
	}
}

func TestWakeupDetail(t *testing.T) {
	tr := mustTranslator(t, "en")
	detailOf := func(state WakeupState) (string, []int64) {
		t.Helper()
		plan, err := PlanWakeups(state, tr)
		if err != nil || len(plan.Wakeups) != 1 {
			t.Fatalf("plan = %+v, %v, want one wake-up", plan, err)
		}
		return plan.Wakeups[0].Detail, plan.Wakeups[0].MessageIDs
	}
	seen := burstOf(1, -600, 2, -500, 3, 0)
	seen[0].Seen, seen[1].Seen = true, true
	state := WakeupState{Now: wakeAt(200), CalmMinutes: 2, NewMessages: []WakeupMessage{incoming(3, 0)}, Bursts: map[int64][]BurstMessage{1: seen}}
	detail, ids := detailOf(state)
	if !reflect.DeepEqual(ids, []int64{3}) || !strings.HasSuffix(detail, tr.T("msg.regles.wakeup_already_seen", IntParam("n", 2))) {
		t.Errorf("messages already seen: %v, %q", ids, detail)
	}
	seen[2].Seen = true
	if _, ids := detailOf(state); !reflect.DeepEqual(ids, []int64{3}) {
		t.Errorf("a waiting message already seen was left out: %v", ids)
	}
	reactive := tr.T("msg.regles.wakeup_reactive", IntParam("n", 1))
	state = WakeupState{Now: wakeAt(30), CalmMinutes: 2, NewMessages: []WakeupMessage{incoming(1, 0)}, ReactiveUntil: map[int64]string{1: wakeAt(1800)}}
	if detail, _ := detailOf(state); !strings.HasSuffix(detail, reactive) {
		t.Errorf("a reactive conversation is not told: %q", detail)
	}
	state.Now = wakeAt(400)
	if detail, _ := detailOf(state); strings.Contains(detail, reactive) {
		t.Errorf("a quiet conversation needs no reactive window: %q", detail)
	}
	topics := func(ids ...int64) func(*WakeupMessage) { return func(m *WakeupMessage) { m.TopicsToQualify = ids } }
	state = WakeupState{Now: wakeAt(0), NewMessages: []WakeupMessage{incoming(1, 0, covered, topics(12, 3)), incoming(2, 0, covered, topics(3))}}
	if detail, _ := detailOf(state); !strings.Contains(detail, "#3, #12") {
		t.Errorf("topics to qualify: %q", detail)
	}
	state = WakeupState{Now: wakeAt(0), CalmMinutes: 2,
		PostponedMessages: []WakeupMessage{answeredMsg(1, -300), answeredMsg(2, -290)},
		NewMessages:       []WakeupMessage{ownerMsg(3, -150)}}
	detail, ids = detailOf(state)
	if !reflect.DeepEqual(ids, []int64{1, 2, 3}) ||
		!strings.HasPrefix(detail, tr.T("msg.regles.wakeup_echange", IntParam("n", 3), IntParam("canaux", 1))) || //nolint:misspell // catalogue parameter shared with Python
		!strings.HasSuffix(detail, tr.T("msg.regles.wakeup_echange_answered", IntParam("n", 2))) { //nolint:misspell // catalogue parameter shared with Python
		t.Errorf("exchange detail: %v, %q", ids, detail)
	}
	state = WakeupState{Now: wakeAt(400), CalmMinutes: 2, NewMessages: []WakeupMessage{ownerMsg(1, 0)}}
	if detail, _ := detailOf(state); strings.Contains(detail, tr.T("msg.regles.wakeup_echange_answered", IntParam("n", 1))) || //nolint:misspell // catalogue parameter shared with Python
		strings.Contains(detail, tr.T("msg.regles.wakeup_echange_reacted", IntParam("n", 1))) { //nolint:misspell // catalogue parameter shared with Python
		t.Errorf("an exchange nobody answered or reacted to must not carry those suffixes: %q", detail)
	}
	state = WakeupState{Now: wakeAt(400), CalmMinutes: 2, PostponedMessages: []WakeupMessage{reactedAfterSendMsg(1, 0, postponedAt(10))}}
	detail, ids = detailOf(state)
	if !reflect.DeepEqual(ids, []int64{1}) ||
		!strings.HasPrefix(detail, tr.T("msg.regles.wakeup_echange", IntParam("n", 1), IntParam("canaux", 1))) || //nolint:misspell // catalogue parameter shared with Python
		!strings.HasSuffix(detail, tr.T("msg.regles.wakeup_echange_reacted", IntParam("n", 1))) || //nolint:misspell // catalogue parameter shared with Python
		strings.Contains(detail, tr.T("msg.regles.wakeup_echange_answered", IntParam("n", 1))) { //nolint:misspell // catalogue parameter shared with Python
		t.Errorf("reacted after send detail: %v, %q", ids, detail)
	}
}

func TestFollowsAgentSendAndAgentSendReplyIDs(t *testing.T) {
	sends := map[int64][]string{
		1: {"not-a-date", "2026-10-16T08:00:00Z"},
		2: {"2026-10-16T08:00:00Z"},
	}
	msgs := []TimedChannelMessage{
		{ID: 1, ChannelID: 1, ReceivedAt: "2026-10-16T08:00:30Z"},
		{ID: 2, ChannelID: 1, ReceivedAt: "2026-10-17T07:59:59Z"},
		{ID: 3, ChannelID: 1, ReceivedAt: "2026-10-17T08:00:00Z"},
		{ID: 4, ChannelID: 1, ReceivedAt: "2026-10-17T09:00:00Z"},
		{ID: 5, ChannelID: 1, ReceivedAt: "2026-10-16T08:00:00Z"},
		{ID: 6, ChannelID: 1, ReceivedAt: "2026-10-16T07:59:59Z"},
		{ID: 7, ChannelID: 3, ReceivedAt: "2026-10-16T08:01:00Z"},
	}
	got, err := AgentSendReplyIDs(msgs, sends)
	if err != nil {
		t.Fatalf("AgentSendReplyIDs: %v", err)
	}
	want := map[int64]bool{1: true, 2: true}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("AgentSendReplyIDs = %+v, want %+v", got, want)
	}
	if _, err := FollowsAgentSend("not-a-date", []string{"2026-10-16T08:00:00Z"}); err == nil {
		t.Error("unreadable receivedAt must return an error")
	}
}

func TestCheckpointWakeup(t *testing.T) {
	for _, c := range []struct {
		name  string
		state WakeupState
		want  []string
	}{
		{"nothing waits", WakeupState{Checkpoint: "8h"}, []string{}},
		{"not the hour", WakeupState{Backlog: CheckpointBacklog{NotUrgent: 3, FollowUpsDue: 4}}, []string{}},
		{"already sent", WakeupState{Checkpoint: "8h", CheckpointsDone: []string{"8h"}, Backlog: CheckpointBacklog{NotUrgent: 3}}, []string{}},
		{"another one sent", WakeupState{Checkpoint: "13h", CheckpointsDone: []string{"8h"}, Backlog: CheckpointBacklog{NotUrgent: 3}}, []string{"point []"}},
		{"follow-ups", WakeupState{Checkpoint: "8h", Backlog: CheckpointBacklog{FollowUpsDue: 1}}, []string{"point []"}},
		{"next steps", WakeupState{Checkpoint: "8h", Backlog: CheckpointBacklog{NextSteps: 1}}, []string{"point []"}},
		{"cases", WakeupState{Checkpoint: "8h", Backlog: CheckpointBacklog{CasesDue: 1}}, []string{"point []"}},
		{"mandates", WakeupState{Checkpoint: "8h", Backlog: CheckpointBacklog{ProposedMandates: 1}}, []string{"point []"}},
		{"reports, merged", WakeupState{Checkpoint: "8h", OpenWakeupID: ptr(int64(12)), Backlog: CheckpointBacklog{Reports: 1}}, []string{"point [] into 12"}},
		{"an urgent message goes first", WakeupState{Checkpoint: "8h", Backlog: CheckpointBacklog{NotUrgent: 3}, NewMessages: []WakeupMessage{incoming(1, 0, urgent)}}, []string{"urgent [1]", "point []"}},
		{"outside hours", WakeupState{Checkpoint: "8h", OutsideHours: true, Backlog: CheckpointBacklog{NotUrgent: 3}}, []string{}},
		{"outside hours, allowed, health aside", WakeupState{Checkpoint: "8h", OutsideHours: true, CheckpointOutsideHours: true, Backlog: CheckpointBacklog{NotUrgent: 3}, Health: CollectionHealth{SignalRefused: true}}, []string{"point []"}},
		{"outside hours, a dead collection is told", WakeupState{Checkpoint: "8h", OutsideHours: true, Health: CollectionHealth{TokenInvalid: true}}, []string{"sante []"}}, //nolint:misspell // stored reason
	} {
		c.state.Now = wakeAt(0)
		if got := planLines(t, c.state); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	wakeup := checkpointWakeup(WakeupState{Checkpoint: "8h", Backlog: CheckpointBacklog{NotUrgent: 3, Reports: 1}}, mustTranslator(t, "en"))
	if wakeup == nil || !strings.Contains(wakeup.Detail, "non_urgent=3, auto_send_reports=1") { //nolint:misspell // names shared with Python
		t.Errorf("checkpoint = %+v", wakeup)
	}
}

func TestHealthWakeup(t *testing.T) {
	tr := mustTranslator(t, "en")
	repeated := []RepeatedWarning{{Passes: 5, Text: "reactions skipped"}}
	for _, c := range []struct {
		name   string
		health CollectionHealth
		want   int // causes told, 0 for no wake-up
	}{
		{"healthy", CollectionHealth{}, 0},
		{"two failures", CollectionHealth{ConsecutiveFailures: 2}, 0},
		{"three failures", CollectionHealth{ConsecutiveFailures: 3}, 1},
		{"token", CollectionHealth{TokenInvalid: true}, 1},
		{"signal", CollectionHealth{SignalRefused: true}, 1},
		{"unreadable chats", CollectionHealth{UnreadableChats: []string{"one", "two"}}, 1},
		{"everything", CollectionHealth{ConsecutiveFailures: 4, TokenInvalid: true, SignalRefused: true, RepeatedWarnings: repeated}, 4},
		{"told this morning", CollectionHealth{TokenInvalid: true, LastAlertAt: "2026-10-16T06:10:00Z"}, 0},
		{"told yesterday", CollectionHealth{TokenInvalid: true, LastAlertAt: "2026-10-15T15:00:00Z"}, 1},
		{"told today in Paris, yesterday in UTC", CollectionHealth{TokenInvalid: true, LastAlertAt: "2026-10-15T22:30:00Z"}, 0},
		{"told this morning, repeated warning", CollectionHealth{ConsecutiveFailures: 4, LastAlertAt: "2026-10-16T06:10:00Z", RepeatedWarnings: repeated}, 1},
	} {
		state := WakeupState{Now: wakeAt(0), Zone: parisZone(t), Health: c.health}
		wakeup, err := healthWakeup(state, tr)
		causes := 0
		if wakeup != nil {
			causes = 1
			for _, cause := range []string{", " + tr.T("msg.regles.health_invalid_token"), ", " + tr.T("msg.regles.health_bridge_signal_refused"),
				", " + tr.T("msg.regles.health_repeated_warning", IntParam("n", 5), StringParam("texte", "reactions skipped"))} { //nolint:misspell // catalogue parameter shared with Python
				causes += strings.Count(wakeup.Detail, cause)
			}
		}
		if err != nil || causes != c.want {
			t.Errorf("%s: %+v, %v, want %d causes", c.name, wakeup, err, c.want)
		}
	}
	if got := planLines(t, WakeupState{Now: wakeAt(0), OpenWakeupID: ptr(int64(12)), Health: CollectionHealth{TokenInvalid: true}}); !reflect.DeepEqual(got, []string{"sante [] into 12"}) { //nolint:misspell // stored reason
		t.Errorf("health wake-up: %q", got)
	}
	if got := planLines(t, WakeupState{Now: wakeAt(0), OutsideHours: true, Health: CollectionHealth{SignalRefused: true, UnreadableChats: []string{"x"}}}); len(got) != 0 {
		t.Errorf("health wake-up outside hours: %q", got)
	}
}

func TestPlanWakeupsUnreadable(t *testing.T) {
	unread := func(m *WakeupMessage) { m.ReceivedAt = "soon" }
	for name, state := range map[string]WakeupState{
		"reception":         {Now: wakeAt(0), CalmMinutes: 2, NewMessages: []WakeupMessage{incoming(1, 0, unread)}},
		"closed space":      {Now: wakeAt(0), OutsideHours: true, OpenChannels: map[int64]bool{}, NewMessages: []WakeupMessage{incoming(1, 0, urgent, unread)}},
		"postponement":      {Now: wakeAt(0), CalmMinutes: 2, NewMessages: []WakeupMessage{incoming(1, 0, func(m *WakeupMessage) { m.PostponedAt = "before" })}},
		"current instant":   {CalmMinutes: 2, NewMessages: []WakeupMessage{incoming(1, 0)}},
		"reactive window":   {Now: wakeAt(0), CalmMinutes: 2, NewMessages: []WakeupMessage{incoming(1, 0)}, ReactiveUntil: map[int64]string{1: "later"}},
		"pace":              {Now: wakeAt(600), NewMessages: []WakeupMessage{incoming(1, 0)}, Paces: map[int64]ConversationPace{1: {Minutes: 5, LastWakeupAt: "before"}}},
		"owner exchange":    {Now: wakeAt(0), CalmMinutes: 2, NewMessages: []WakeupMessage{ownerMsg(1, 0, unread)}},
		"last health alert": {Now: wakeAt(0), Health: CollectionHealth{LastAlertAt: "before"}},
		"health, no now":    {Health: CollectionHealth{LastAlertAt: wakeAt(0)}},
	} {
		state.Zone = parisZone(t)
		if plan, err := PlanWakeups(state, mustTranslator(t, "en")); err == nil {
			t.Errorf("%s: plan %+v, want an error", name, plan)
		}
	}
}
