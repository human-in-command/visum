package core

import (
	"reflect"
	"testing"
)

// burstDay is the day of the fixtures: burstAt completes it with an hour.
const burstDay = "2026-12-08T"

func burstAt(hour string) string { return burstDay + hour + "Z" }

// otherMessage is a message of someone else in a conversation.
func otherMessage(id int64, hour, status string, author int64) TriageMessage {
	return TriageMessage{ID: id, ReceivedAt: burstAt(hour), Status: status, Sender: senderOther, HasSender: true, AuthorPersonID: &author}
}

// replyMessage is a reply of the owner or of the agent.
func replyMessage(id int64, hour, sender string) TriageMessage {
	return TriageMessage{ID: id, ReceivedAt: burstAt(hour), Status: "clos", Sender: sender, HasSender: true, FromOwner: sender == notesAuthorOwner}
}

func TestProposalIDFromReason(t *testing.T) {
	if got := BurstSendReason(42); got != "burst_of_send #42" {
		t.Errorf("BurstSendReason = %q", got)
	}
	if id, ok := BurstSendIDFromReason(BurstSendReason(42)); !ok || id != 42 {
		t.Errorf("the reason of a burst does not read back: %d, %v", id, ok)
	}
	for reason, want := range map[string]int64{
		"proposal #7": 7, "proposal #7 (burst)": 7, "proposition #12": 12, "Proposition  #12 (rafale)": 12, " proposal #3 ": 3, "proposal\u00a0#4": 4, "proposal\x1c#5 ": 5, "propos\u0130t\u0131on #6": 6, "proposal #7, again": 7, //nolint:misspell // stored reasons
		"": 0, "send #5": 0, "wakeup_closed": 0, "a proposal #7": 0, "proposal 7": 0, "proposal #": 0, "proposal #7\u00e9": 0, "proposal #7_": 0, "proposal #7\u0663": 0, "proposal #99999999999999999999": 0,
	} {
		if id, ok := ProposalIDFromReason(reason); id != want || ok != (want != 0) {
			t.Errorf("ProposalIDFromReason(%q) = %d, %v, want %d", reason, id, ok, want)
		}
	}
}

func TestBurstMessageIDs(t *testing.T) {
	for _, c := range []struct {
		name     string
		messages []TriageMessage
		statuses []string
		author   *int64
		want     []int64
	}{
		{"empty", nil, nil, nil, []int64{}},
		{"after the owner's reply", []TriageMessage{otherMessage(1, "10:00:00", "nouveau", 5), replyMessage(2, "10:01:00", notesAuthorOwner),
			otherMessage(3, "10:02:00", "nouveau", 5), otherMessage(4, "10:03:00", "nouveau", 5)}, ActiveMessageStatuses, nil, []int64{3, 4}},
		{"after the agent's reply", []TriageMessage{otherMessage(1, "10:00:00", "nouveau", 5), replyMessage(2, "10:01:00", "assistant"),
			otherMessage(3, "10:02:00", "nouveau", 5)}, ActiveMessageStatuses, nil, []int64{3}},
		{"after a presumed reply of the agent", []TriageMessage{otherMessage(1, "10:00:00", "nouveau", 5), replyMessage(2, "10:01:00", "assistant_presume"),
			otherMessage(3, "10:02:00", "nouveau", 5)}, ActiveMessageStatuses, nil, []int64{3}},
		{"after an older reply, without a sender", []TriageMessage{otherMessage(1, "10:00:00", "nouveau", 5),
			{ID: 2, ReceivedAt: burstAt("10:01:00"), FromOwner: true}, otherMessage(3, "10:02:00", "nouveau", 5)}, ActiveMessageStatuses, nil, []int64{3}},
		{"active statuses only", []TriageMessage{otherMessage(1, "10:00:00", "clos", 5), otherMessage(2, "10:01:00", "a_lire", 5),
			otherMessage(3, "10:02:00", "a_repondre", 5), otherMessage(4, "10:03:00", "ignore", 5), otherMessage(5, "10:04:00", "nouveau", 5)},
			ActiveMessageStatuses, nil, []int64{2, 3, 5}},
		{"every status", []TriageMessage{otherMessage(1, "10:00:00", "clos", 5), otherMessage(2, "10:01:00", "ignore", 5)}, nil, nil, []int64{1, 2}},
		{"any order, ids break ties", []TriageMessage{otherMessage(3, "10:05:00", "nouveau", 5), otherMessage(1, "10:00:00", "nouveau", 5),
			otherMessage(2, "10:05:00", "nouveau", 5)}, nil, nil, []int64{1, 2, 3}},
		{"one person of a group", []TriageMessage{otherMessage(1, "10:00:00", "nouveau", 5), otherMessage(2, "10:01:00", "nouveau", 6),
			{ID: 3, ReceivedAt: burstAt("10:01:30"), Sender: senderOther, HasSender: true}, otherMessage(4, "10:02:00", "nouveau", 5)}, nil, ptr(int64(5)), []int64{1, 4}},
	} {
		got, err := BurstMessageIDs(c.messages, c.statuses, c.author)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, %v, want %v", c.name, got, err, c.want)
		}
	}
	if _, err := BurstMessageIDs([]TriageMessage{{ID: 1, ReceivedAt: "soon"}}, nil, nil); err == nil {
		t.Error("an unreadable instant must be an error")
	}
}

func TestProposalTarget(t *testing.T) {
	messages := []TriageMessage{
		otherMessage(1, "09:00:00", "clos", 5), replyMessage(2, "09:30:00", notesAuthorOwner), otherMessage(3, "10:00:00", "nouveau", 5),
		otherMessage(4, "10:01:00", "nouveau", 6), otherMessage(5, "10:02:00", "a_repondre", 5),
		{ID: 6, ReceivedAt: burstAt("10:03:00"), Sender: senderOther, HasSender: true},
	}
	for _, c := range []struct {
		name    string
		message int64
		exact   bool
		target  int64
		earlier []int64
	}{
		{"moves to the last message", 3, false, 5, []int64{3}},
		{"already the last", 5, false, 5, []int64{3}},
		{"exact", 3, true, 3, []int64{}},
		{"another person, between", 4, false, 4, []int64{}},
		{"before the last reply", 1, false, 1, []int64{}},
		{"a reply", 2, false, 2, []int64{}},
		{"an unknown author", 6, false, 6, []int64{}},
		{"an unknown message", 99, false, 99, []int64{}},
	} {
		target, earlier, err := ProposalTarget(c.message, messages, c.exact)
		if err != nil || target != c.target || !reflect.DeepEqual(earlier, c.earlier) {
			t.Errorf("%s: %d, %v, %v, want %d, %v", c.name, target, earlier, err, c.target, c.earlier)
		}
	}
	messages[3].ReceivedAt = "soon"
	if _, _, err := ProposalTarget(3, messages, false); err == nil {
		t.Error("an unreadable instant must be an error")
	}
}

func TestProposalMessageIDs(t *testing.T) {
	rows := []ProposedStatus{
		{ID: 3, MessageID: 13, Reason: "proposal #8", At: burstAt("10:05:00")},
		{ID: 1, MessageID: 13, Reason: "proposal #7", At: burstAt("10:03:00")},
		{ID: 2, MessageID: 12, Reason: "proposal #7 (burst)", At: burstAt("10:03:00")},
		{ID: 4, MessageID: 11, Reason: "by hand", At: burstAt("10:03:00")},
		{ID: 5, MessageID: 14, Reason: "proposal #7", At: burstAt("10:03:00")},
		{ID: 6, MessageID: 14, Reason: "proposal #9", At: burstAt("10:03:00")},
	}
	for _, c := range []struct {
		proposal, target int64
		want             []int64
	}{
		{7, 11, []int64{11, 12}}, // the target has no proposal of its own named
		{7, 13, []int64{12}},     // the target was put under another one since
		{8, 13, []int64{13}},
		{9, 14, []int64{14}}, // same instant: the latest row wins
		{7, 99, []int64{12}}, // the target is not proposed any more
		{50, 99, []int64{}},
	} {
		if got := ProposalMessageIDs(c.proposal, c.target, rows); !reflect.DeepEqual(got, c.want) {
			t.Errorf("ProposalMessageIDs(%d, %d) = %v, want %v", c.proposal, c.target, got, c.want)
		}
	}
}

// TestMessagesClosedBySend covers what a send closes, and above all what it never does.
func TestMessagesClosedBySend(t *testing.T) {
	const proposed = messageStatusProposed
	burst := func(id, message int64, hour, reason string) ProposedStatus {
		return ProposedStatus{ID: id, MessageID: message, At: burstAt(hour), Reason: reason}
	}
	three := []TriageMessage{otherMessage(13, "10:02:00", "envoye", 5), otherMessage(11, "10:00:00", proposed, 5), otherMessage(12, "10:01:00", proposed, 5)}
	for _, c := range []struct {
		name string
		sent SentBurst
		want []int64
	}{
		{"the burst of its proposal", SentBurst{TargetID: 13, Messages: three, ProposalIDs: []int64{7},
			ProposedRows: []ProposedStatus{burst(1, 11, "10:03:00", "proposal #7 (burst)"), burst(2, 12, "10:03:00", "proposition #7 (rafale)")}}, []int64{11, 12}}, //nolint:misspell // stored reason
		{"even after later replies", SentBurst{TargetID: 13, Messages: append([]TriageMessage{replyMessage(14, "10:05:00", "assistant"), replyMessage(15, "11:00:00", notesAuthorOwner)}, three...),
			ProposalIDs: []int64{7}, ProposedRows: []ProposedStatus{burst(1, 11, "10:03:00", "proposal #7"), burst(2, 12, "10:03:00", "proposal #7")}}, []int64{11, 12}},
		{"not the message of another person", SentBurst{TargetID: 13, Messages: []TriageMessage{otherMessage(11, "10:00:00", proposed, 5), otherMessage(12, "10:01:00", proposed, 6), otherMessage(13, "10:02:00", "envoye", 5)}}, []int64{11}},
		{"not under another proposal", SentBurst{TargetID: 13, Messages: three, ProposalIDs: []int64{7},
			ProposedRows: []ProposedStatus{burst(1, 12, "10:01:30", "proposal #6")}}, []int64{11}},
		{"the latest proposal wins", SentBurst{TargetID: 13, Messages: three, ProposalIDs: []int64{7},
			ProposedRows: []ProposedStatus{burst(1, 11, "10:02:00", "proposal #7"), burst(2, 11, "10:05:00", "proposal #9"), burst(3, 12, "10:02:00", "proposal #7")}}, []int64{12}},
		{"never past the previous reply", SentBurst{TargetID: 13, Messages: []TriageMessage{otherMessage(10, "09:50:00", proposed, 5), replyMessage(11, "09:55:00", notesAuthorOwner),
			otherMessage(12, "10:00:00", proposed, 5), otherMessage(13, "10:01:00", "envoye", 5)}, ProposalIDs: []int64{7}}, []int64{12}},
		{"only proposed messages", SentBurst{TargetID: 17, Messages: []TriageMessage{otherMessage(11, "10:00:00", "clos", 5), otherMessage(12, "10:01:00", "a_repondre", 5),
			otherMessage(13, "10:02:00", "nouveau", 5), otherMessage(14, "10:03:00", "ignore", 5), otherMessage(15, "10:04:00", "envoye", 5), otherMessage(16, "10:05:00", proposed, 5), otherMessage(17, "10:06:00", "envoye", 5)}}, []int64{16}},
		{"target left out", SentBurst{TargetID: 12, Messages: []TriageMessage{otherMessage(11, "10:00:00", proposed, 5), otherMessage(12, "10:01:00", proposed, 5)}, ProposalIDs: []int64{7},
			ProposedRows: []ProposedStatus{burst(1, 12, "10:02:00", "proposal #7")}}, []int64{11}},
		{"target included", SentBurst{TargetID: 12, Messages: []TriageMessage{otherMessage(11, "10:00:00", proposed, 5), otherMessage(12, "10:01:00", proposed, 5)}, ProposalIDs: []int64{7},
			ProposedRows: []ProposedStatus{burst(1, 12, "10:02:00", "proposal #7")}, IncludeTarget: true}, []int64{11, 12}},
		{"target under another proposal", SentBurst{TargetID: 12, Messages: []TriageMessage{otherMessage(12, "10:01:00", proposed, 5)}, ProposalIDs: []int64{7},
			ProposedRows: []ProposedStatus{burst(1, 12, "10:02:00", "proposal #8")}, IncludeTarget: true}, []int64{}},
		{"target of a send without a proposal", SentBurst{TargetID: 12, Messages: []TriageMessage{otherMessage(12, "10:01:00", proposed, 5)},
			ProposedRows: []ProposedStatus{burst(1, 12, "10:02:00", "proposal #8")}, IncludeTarget: true}, []int64{12}},
		{"target of an unknown author", SentBurst{TargetID: 12, Messages: []TriageMessage{otherMessage(11, "10:00:00", proposed, 5), {ID: 12, ReceivedAt: burstAt("10:01:00"), Sender: senderOther, HasSender: true}}}, []int64{}},
		{"unknown target", SentBurst{TargetID: 99, Messages: three}, []int64{}},
	} {
		got, err := MessagesClosedBySend(c.sent)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, %v, want %v", c.name, got, err, c.want)
		}
	}
}

// TestReproposedMessagesStayOpen checks that a send never closes a message put to the owner again after it.
func TestReproposedMessagesStayOpen(t *testing.T) {
	for _, c := range []struct {
		name  string
		state string
		at    string // creation of the second proposal
		want  []int64
	}{
		{"open, created after", ProposalStateOpen, "11:30:00", []int64{11}},
		{"decided, created after", ProposalStateDecided, "11:30:00", []int64{11}},
		{"dropped, created after", ProposalStateDropped, "11:30:00", []int64{11, 12}},
		{"created at the same instant, put under again after", ProposalStateOpen, "10:05:00", []int64{11}},
	} {
		sent := SentBurst{TargetID: 13, SentAt: burstAt("10:05:00"), ProposalIDs: []int64{7, 9},
			Messages: []TriageMessage{otherMessage(11, "10:00:00", messageStatusProposed, 5), otherMessage(12, "10:01:00", messageStatusProposed, 5), otherMessage(13, "10:02:00", "envoye", 5)},
			ProposedRows: []ProposedStatus{
				{ID: 1, MessageID: 11, At: burstAt("10:03:00"), Reason: "proposal #7 (burst)"},
				{ID: 2, MessageID: 12, At: burstAt("10:03:00"), Reason: "proposal #7 (burst)"},
				{ID: 3, MessageID: 12, At: burstAt("11:30:00"), Reason: "proposal #9"},
			},
			Proposals: []ProposalRecord{{ID: 7, MessageID: 13, State: ProposalStateSent, CreatedAt: burstAt("10:03:00")},
				{ID: 9, MessageID: 12, State: c.state, CreatedAt: burstAt(c.at)}}}
		got, err := MessagesClosedBySend(sent)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, %v, want %v", c.name, got, err, c.want)
		}
		sent.Proposals[1].CreatedAt = "sometime"
		if _, err := MessagesClosedBySend(sent); err == nil && c.state != ProposalStateDropped {
			t.Errorf("%s: an unreadable creation must be an error", c.name)
		}
	}
	// Without the instant of the send nothing tells what came after it: the message closes, as in Python.
	undated := SentBurst{TargetID: 13, ProposalIDs: []int64{7, 9},
		Messages:     []TriageMessage{otherMessage(12, "10:01:00", messageStatusProposed, 5), otherMessage(13, "10:02:00", "envoye", 5)},
		ProposedRows: []ProposedStatus{{ID: 3, MessageID: 12, At: burstAt("11:30:00"), Reason: "proposal #9"}},
		Proposals:    []ProposalRecord{{ID: 9, MessageID: 12, State: ProposalStateOpen, CreatedAt: burstAt("11:30:00")}}}
	if got, err := MessagesClosedBySend(undated); err != nil || !reflect.DeepEqual(got, []int64{12}) {
		t.Errorf("send without an instant: %v, %v, want [12]", got, err)
	}
	undated.SentAt = burstAt("10:05:00")
	if got, err := MessagesClosedBySend(undated); err != nil || len(got) != 0 {
		t.Errorf("the same send, dated: %v, %v, want nothing", got, err)
	}
	// A number Go cannot hold is still another proposal: the burst does not take the message.
	for _, reason := range []string{"proposal #99999999999999999999", "proposal #8\u0663", "proposal #8"} {
		other := SentBurst{TargetID: 13, ProposalIDs: []int64{7}, SentAt: burstAt("10:05:00"), IncludeTarget: true,
			Messages:     []TriageMessage{otherMessage(12, "10:01:00", messageStatusProposed, 5), otherMessage(13, "10:02:00", messageStatusProposed, 5)},
			ProposedRows: []ProposedStatus{{ID: 3, MessageID: 12, At: burstAt("10:03:00"), Reason: reason}}}
		if got, err := MessagesClosedBySend(other); err != nil || !reflect.DeepEqual(got, []int64{13}) {
			t.Errorf("message under %q: %v, %v, want [13]", reason, got, err)
		}
	}
	if _, err := MessagesClosedBySend(SentBurst{Messages: []TriageMessage{{ID: 1}}}); err == nil {
		t.Error("a message without an instant must be an error")
	}
}

func TestSendCompleted(t *testing.T) {
	for _, c := range []struct {
		name string
		send SendRecord
		want bool
	}{
		{"message", SendRecord{HTTPStatus: ptr(201)}, true},
		{"mail", SendRecord{Kind: "mail", HTTPStatus: ptr(202)}, true},
		{"reference alone", SendRecord{Kind: "message", ExternalRef: "g-1"}, true},
		{"simulated", SendRecord{HTTPStatus: ptr(200), Simulated: true}, false},
		{"no proof", SendRecord{}, false},
		{"redirected", SendRecord{HTTPStatus: ptr(300), ExternalRef: "g-1"}, false},
		{"refused", SendRecord{HTTPStatus: ptr(400), ExternalRef: "g-1"}, false},
		{"reaction", SendRecord{Kind: "reaction", HTTPStatus: ptr(200)}, false},
	} {
		if got := SendCompleted(c.send); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// TestPlanBurstClosures mirrors the backfill cases of the Python tests.
func TestPlanBurstClosures(t *testing.T) {
	const proposed = messageStatusProposed
	at := burstAt("10:10:00")
	sends := []SendRecord{
		{ID: 40, ProposalID: 7, MessageID: 13, ChannelID: 10, HTTPStatus: ptr(201), SentAt: at},
		{ID: 41, MessageID: 23, ChannelID: 20, Kind: "mail", HTTPStatus: ptr(202), SentAt: at},
		{ID: 42, ProposalID: 10, MessageID: 32, ChannelID: 30, HTTPStatus: ptr(200), Simulated: true, SentAt: at},
		{ID: 43, ProposalID: 11, MessageID: 34, ChannelID: 30, SentAt: at},
		{ID: 44, ProposalID: 12, MessageID: 36, ChannelID: 30, Kind: "reaction", HTTPStatus: ptr(200), SentAt: at},
		{ID: 45, ProposalID: 13, MessageID: 38, ChannelID: 30, HTTPStatus: ptr(400), SentAt: at},
		{ID: 46, HTTPStatus: ptr(200), SentAt: at}, // neither a message nor a channel
	}
	proposals := []ProposalRecord{
		{ID: 7, MessageID: 13, ChannelID: 10, State: ProposalStateSent}, {ID: 8, MessageID: 15, ChannelID: 10, State: ProposalStateDecided},
		{ID: 9, MessageID: 23, ChannelID: 20, State: ProposalStateDecided}, {ID: 10, MessageID: 32, ChannelID: 30, State: ProposalStateOpen},
		{ID: 11, MessageID: 34, ChannelID: 30, State: ProposalStateDecided}, {ID: 13, MessageID: 38, ChannelID: 30, State: ProposalStateDecided},
	}
	channels := map[int64][]TriageMessage{
		10: {otherMessage(11, "10:00:00", proposed, 5), otherMessage(12, "10:01:00", proposed, 5), otherMessage(13, "10:02:00", "envoye", 5),
			otherMessage(14, "10:20:00", proposed, 5), otherMessage(15, "10:21:00", proposed, 5)},
		20: {otherMessage(21, "10:00:00", proposed, 5), otherMessage(22, "10:01:00", proposed, 5), otherMessage(23, "10:02:00", "envoye", 5)},
		30: {otherMessage(31, "10:00:00", proposed, 5), otherMessage(32, "10:01:00", proposed, 5), otherMessage(34, "10:03:00", proposed, 5), otherMessage(38, "10:07:00", proposed, 5)},
	}
	rows := []ProposedStatus{
		{ID: 1, MessageID: 11, At: burstAt("10:03:00"), Reason: "proposal #7 (burst)"}, {ID: 2, MessageID: 12, At: burstAt("10:03:00"), Reason: "proposal #7 (burst)"},
		{ID: 3, MessageID: 14, At: burstAt("10:22:00"), Reason: "proposal #8 (burst)"}, {ID: 4, MessageID: 15, At: burstAt("10:22:00"), Reason: "proposal #8"},
		{ID: 5, MessageID: 21, At: burstAt("10:03:00"), Reason: "proposal #9 (burst)"}, {ID: 6, MessageID: 22, At: burstAt("10:03:00"), Reason: "proposal #9 (burst)"},
		{ID: 7, MessageID: 31, At: burstAt("10:03:00"), Reason: "proposal #10 (burst)"},
	}
	want := []BurstClosure{
		{MessageID: 11, ChannelID: 10, SendID: 40, ProposalID: 7, Reason: "burst_of_send #40"}, {MessageID: 12, ChannelID: 10, SendID: 40, ProposalID: 7, Reason: "burst_of_send #40"},
		{MessageID: 21, ChannelID: 20, SendID: 41, ProposalID: 9, Reason: "burst_of_send #41"}, {MessageID: 22, ChannelID: 20, SendID: 41, ProposalID: 9, Reason: "burst_of_send #41"},
	}
	if got, err := PlanBurstClosures(sends, proposals, channels, rows); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("plan = %+v, %v, want %+v", got, err, want)
	}
}

// TestPlanBurstClosuresOnce checks that a message closes once, with the latest send, and that one put to the owner
// again after the send stays open.
func TestPlanBurstClosuresOnce(t *testing.T) {
	const proposed = messageStatusProposed
	sends := []SendRecord{
		{ID: 50, ProposalID: 7, HTTPStatus: ptr(201), SentAt: burstAt("10:05:00")}, // the proposal gives its message and channel
		{ID: 51, ProposalID: 8, MessageID: 13, ChannelID: 10, HTTPStatus: ptr(201), SentAt: burstAt("10:10:00")},
	}
	proposals := []ProposalRecord{{ID: 7, MessageID: 12, ChannelID: 10, State: ProposalStateSent}, {ID: 8, MessageID: 13, ChannelID: 10, State: ProposalStateSent}}
	channel := []TriageMessage{otherMessage(11, "10:00:00", proposed, 5), otherMessage(12, "10:01:00", "envoye", 5), otherMessage(13, "10:02:00", "envoye", 5)}
	want := []BurstClosure{{MessageID: 11, ChannelID: 10, SendID: 51, ProposalID: 8, Reason: "burst_of_send #51"}}
	if got, err := PlanBurstClosures(sends, proposals, map[int64][]TriageMessage{10: channel}, nil); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("plan = %+v, %v, want %+v", got, err, want)
	}
	channel[0].Status = "envoye"
	if got, err := PlanBurstClosures(sends, proposals, map[int64][]TriageMessage{10: channel}, nil); err != nil || len(got) != 0 {
		t.Errorf("plan on a closed burst = %+v, %v, want none", got, err)
	}

	again := []ProposalRecord{
		{ID: 7, MessageID: 12, ChannelID: 10, State: ProposalStateSent, CreatedAt: burstAt("09:55:00")},
		{ID: 9, MessageID: 12, ChannelID: 10, State: ProposalStateDecided, CreatedAt: burstAt("14:27:00")},
		{ID: 10, MessageID: 12, ChannelID: 10, State: ProposalStateOpen, CreatedAt: burstAt("14:35:00")},
	}
	rows := []ProposedStatus{{ID: 1, MessageID: 12, At: burstAt("09:55:00"), Reason: "proposal #7"}, {ID: 2, MessageID: 12, At: burstAt("14:27:00"), Reason: "proposal #9"},
		{ID: 3, MessageID: 12, At: burstAt("14:35:00"), Reason: "proposal #10"}}
	waiting := map[int64][]TriageMessage{10: {otherMessage(12, "09:40:00", proposed, 5)}}
	if got, err := PlanBurstClosures(sends[:1], again, waiting, rows); err != nil || len(got) != 0 {
		t.Errorf("a message put to the owner again was closed: %+v, %v", got, err)
	}
	if got, err := PlanBurstClosures(sends[:1], again[:2], waiting, rows[:2]); err != nil || len(got) != 0 {
		t.Errorf("a message decided again was closed: %+v, %v", got, err)
	}
	again[2].CreatedAt = "sometime"
	if _, err := PlanBurstClosures(sends[:1], again, waiting, rows); err == nil {
		t.Error("an unreadable creation must be an error")
	}
	waiting[10][0].ReceivedAt = ""
	if _, err := PlanBurstClosures(sends[:1], again[:1], waiting, rows[:1]); err == nil {
		t.Error("a message without an instant must be an error")
	}
}
