package core

import (
	"reflect"
	"testing"
	"time"
)

func TestResignDelayPrimaryReasonAndShouldSignal(t *testing.T) {
	if got := ResignDelayMinutes(WakeupOwner); got != FusionResignOwnerMinutes {
		t.Errorf("owner resign delay: got %d, want %d", got, FusionResignOwnerMinutes)
	}
	if got := ResignDelayMinutes(WakeupUrgent); got != FusionResignMinutes {
		t.Errorf("urgent resign delay: got %d, want %d", got, FusionResignMinutes)
	}
	if got := PrimaryWakeupReason([]string{WakeupCheckpoint, WakeupUrgent, WakeupAutoChannel}); got != WakeupAutoChannel {
		t.Errorf("PrimaryWakeupReason: got %q, want %q", got, WakeupAutoChannel)
	}

	ok, err := ShouldSignalWakeup("", "2026-10-16T10:00:00Z", 0, 10)
	if err != nil || !ok {
		t.Fatalf("never signaled must signal: ok=%v err=%v", ok, err)
	}
	// 1 failure -> base 10 min delay; 9 min elapsed -> false, 10 min -> true.
	if ok, err := ShouldSignalWakeup("2026-10-16T09:51:00Z", "2026-10-16T10:00:00Z", 1, 10); err != nil || ok {
		t.Errorf("9 min elapsed with 10 min delay: got ok=%v err=%v", ok, err)
	}
	if ok, err := ShouldSignalWakeup("2026-10-16T09:50:00Z", "2026-10-16T10:00:00Z", 1, 10); err != nil || !ok {
		t.Errorf("10 min elapsed with 10 min delay: got ok=%v err=%v", ok, err)
	}
	// 3 consecutive failures -> 10 * 2^2 = 40 min; 30 min -> false, 40 min -> true.
	if ok, err := ShouldSignalWakeup("2026-10-16T09:30:00Z", "2026-10-16T10:00:00Z", 3, 10); err != nil || ok {
		t.Errorf("30 min with 3 failures (40 min backoff): got ok=%v err=%v", ok, err)
	}
	// Huge failures cap at ResignMaxMinutes (60 min).
	if ok, err := ShouldSignalWakeup("2026-10-16T09:00:00Z", "2026-10-16T10:00:00Z", 20, 10); err != nil || !ok {
		t.Errorf("60 min with 20 failures must cap at 60 min: got ok=%v err=%v", ok, err)
	}
}

func TestWakeupsToResignPriorityAndOffHours(t *testing.T) {
	okZero := 0
	okOne := 1
	now := "2026-10-16T12:00:00Z"
	candidates := []ResignCandidate{
		// Handled (NewCount==0 and !Current) -> ignored.
		{ID: 1, Reason: WakeupUrgent, CreatedAt: "2026-10-16T11:00:00Z", NotifyOK: &okZero},
		// Delivered reminder due after 2h (2nd reminder, SuccessCount=2 -> 120 min), in-window only.
		{ID: 2, Reason: WakeupIncoming, CreatedAt: "2026-10-16T09:00:00Z", NotifyOK: &okOne,
			LastSignalAt: "2026-10-16T10:00:00Z", SuccessCount: 2, NewCount: 1},
		// Owner notes always allowed off-hours, highest priority.
		{ID: 3, Reason: WakeupOwner, CreatedAt: "2026-10-16T11:55:00Z", NotifyOK: &okZero,
			LastSignalAt: "2026-10-16T11:57:00Z", ConsecutiveFailures: 1, NewCount: 1},
		// Urgent in open space allowed off-hours.
		{ID: 4, Reason: WakeupUrgent, CreatedAt: "2026-10-16T10:00:00Z", NotifyOK: &okZero,
			LastSignalAt: "2026-10-16T11:45:00Z", ConsecutiveFailures: 1, NewCount: 1, UrgentOpen: true},
		// Checkpoint allowed off-hours only when checkpointOpen is true.
		{ID: 5, Reason: WakeupCheckpoint, CreatedAt: "2026-10-16T10:00:00Z", NotifyOK: &okZero,
			LastSignalAt: "2026-10-16T11:40:00Z", ConsecutiveFailures: 1, Current: true},
		// Undelivered recent failure (< 60 min) allowed off-hours.
		{ID: 6, Reason: WakeupIncoming, CreatedAt: "2026-10-16T11:30:00Z", NotifyOK: &okZero,
			LastSignalAt: "2026-10-16T11:45:00Z", ConsecutiveFailures: 1, NewCount: 1},
	}

	// Off-hours with checkpointOpen=false, capped at 3: expect #3 (owner), #4 (urgent), #6 (incoming < 60m).
	gotOff, err := WakeupsToResign(candidates, now, false, false, 3)
	if err != nil {
		t.Fatalf("WakeupsToResign off-hours: %v", err)
	}
	gotIDs := []int64{}
	for _, c := range gotOff {
		gotIDs = append(gotIDs, c.ID)
	}
	if !reflect.DeepEqual(gotIDs, []int64{3, 4, 6}) {
		t.Errorf("off-hours resign IDs: got %+v, want [3 4 6]", gotIDs)
	}

	// In-window with high cap: expect #3, #4, #6, #2 (incoming sorted newest ID first), #5.
	gotIn, err := WakeupsToResign(candidates, now, true, true, 10)
	if err != nil {
		t.Fatalf("WakeupsToResign in-window: %v", err)
	}
	inIDs := []int64{}
	for _, c := range gotIn {
		inIDs = append(inIDs, c.ID)
	}
	if !reflect.DeepEqual(inIDs, []int64{3, 4, 6, 2, 5}) {
		t.Errorf("in-window resign IDs: got %+v, want [3 4 6 2 5]", inIDs)
	}
}

func TestPendingCheckpointCountAndFilterIndices(t *testing.T) {
	entries := []TriageStateEntry{
		{MessageID: 1, State: StateToHandle},
		{MessageID: 2, State: StateToConfirm},
		{MessageID: 3, State: StateToRead},
		{MessageID: 4, State: StateToHandle}, // already signaled
		{MessageID: 5, State: StateClosed},
	}
	if got := PendingCheckpointCount(entries, map[int64]bool{4: true}); got != 3 {
		t.Errorf("PendingCheckpointCount: got %d, want 3", got)
	}

	// 2026-10-16 is a Friday (Python weekday 4).
	now, _ := ParseUTC("2026-10-16T08:05:00Z")
	t08, _ := NewTimeOfDay(8, 0)
	t14, _ := NewTimeOfDay(14, 0)
	defaultSched := Schedule{Days: []int{0, 1, 2, 3, 4}, Times: []TimeOfDay{t08}}
	otherSched := Schedule{Days: []int{0, 1, 2, 3, 4}, Times: []TimeOfDay{t14}}
	a1, a2 := int64(1), int64(2)
	pairs := []CheckpointPairMeta{
		{AccountID: &a1},        // rings at 08:00
		{AccountID: &a2},        // only rings at 14:00
		{ChannelAccountID: &a1}, // rings via channel account
		{},                      // falls back to default (08:00)
	}
	got := FilterIndicesForCheckpoint(pairs, "08:00", now, time.UTC,
		map[int64]Schedule{1: defaultSched, 2: otherSched}, defaultSched)
	if !reflect.DeepEqual(got, []int{0, 2, 3}) {
		t.Errorf("FilterIndicesForCheckpoint: got %+v, want [0 2 3]", got)
	}
}

func TestInitialSectionsAndPostponedRoundTrip(t *testing.T) {
	seed := InitialSectionsForPass(Collection{}, true)
	if !seed["notes"] || !seed["mails"] || len(seed) != 5 {
		t.Errorf("seed initial sections: got %+v", seed)
	}
	explicitEmpty := InitialSectionsForPass(Collection{FirstPass: true, InitialSections: []string{}}, false)
	if len(explicitEmpty) != 0 {
		t.Errorf("explicit empty InitialSections must stay empty: got %+v", explicitEmpty)
	}
	firstPass := InitialSectionsForPass(Collection{FirstPass: true}, false)
	if !firstPass["mails"] || firstPass["notes"] {
		t.Errorf("firstPass default sections: got %+v", firstPass)
	}

	mentions := true
	orig := WakeupMessage{
		ID:              42,
		ChannelID:       7,
		ChannelType:     ChannelTypeGroupChat,
		ReceivedAt:      "2026-10-16T10:00:00Z",
		PostponedAt:     "2026-10-16T10:01:00Z",
		Owner:           false,
		Answered:        true,
		Urgency:         "immediate",
		AutoMandate:     true,
		Incoming:        true,
		ToScope:         false,
		MentionsOwner:   &mentions,
		TopicsToQualify: []int64{3, 9},
	}
	encoded, err := EncodePostponedMessage(orig)
	if err != nil {
		t.Fatalf("EncodePostponedMessage: %v", err)
	}
	decoded, err := DecodePostponedMessage(encoded, orig.ID, orig.PostponedAt)
	if err != nil {
		t.Fatalf("DecodePostponedMessage: %v", err)
	}
	if !reflect.DeepEqual(decoded, orig) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", decoded, orig)
	}

	// Python integer flags (0/1) must also decode cleanly.
	pyJSON := `{"canal_id":9,"canal_type":"chat_1a1","urgence":"normale","recu_le":"2026-10-16T10:00:00Z","de_titulaire":1,"message_entrant":0,"mentionne_titulaire":null,"couvert_par_mandat_auto":0,"sujets_a_qualifier":[],"sujet_a_cadrer":0,"deja_repondu":1}`
	fromPy, err := DecodePostponedMessage(pyJSON, 99, "2026-10-16T10:02:00Z")
	if err != nil {
		t.Fatalf("DecodePostponedMessage Python JSON: %v", err)
	}
	if !fromPy.Owner || !fromPy.Answered || fromPy.ChannelID != 9 {
		t.Errorf("decoded Python payload unexpected: %+v", fromPy)
	}
}
