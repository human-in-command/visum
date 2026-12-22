// Pure tests of what belongs to one client key (#797): its mandates, its automatic-send caps, its suspension. Each
// one proves something a key must never do through another.

package core

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func keyID(id int64) *int64 { return &id }

func TestOnlyOwnerAdminAndACallWithoutAKeyGovern(t *testing.T) {
	if !(KeyCaller{}).Unrestricted() {
		t.Error("a call without a key governs")
	}
	governs := map[string]bool{RoleReader: false, RoleDrafter: false, RoleSender: false, RoleOwner: true, RoleAdmin: true}
	if len(governs) != len(ClientRoles) {
		t.Fatalf("a role is missing here: %v", ClientRoles)
	}
	for role, want := range governs {
		if got := (KeyCaller{ID: 4, Role: role}).Unrestricted(); got != want {
			t.Errorf("role %s: got %v, want %v", role, got, want)
		}
		if got := RoleAllows(role, ClassGovernance); got != want {
			t.Errorf("role %s reaches the governance commands: got %v, want %v", role, got, want)
		}
	}
	for _, role := range []string{"", "root"} {
		if (KeyCaller{ID: 4, Role: role}).Unrestricted() {
			t.Errorf("the role %q must not govern", role)
		}
	}
}

func TestMandateServesItsKeyOnly(t *testing.T) {
	const a, b = 4, 5
	for _, c := range []struct {
		name  string
		scope KeyCaller
		key   *int64 // the key of the mandate, nil for none
		want  bool
	}{
		{"mandate of A, key A", KeyCaller{ID: a, Role: RoleSender}, keyID(a), true},
		{"mandate of A, key B", KeyCaller{ID: b, Role: RoleSender}, keyID(a), false},
		{"mandate of A, an owner key", KeyCaller{ID: b, Role: RoleOwner}, keyID(a), false},
		{"mandate of A, an admin key", KeyCaller{ID: b, Role: RoleAdmin}, keyID(a), false},
		{"mandate of A, no key", KeyCaller{}, keyID(a), false},
		{"a mandate naming key 0, no key", KeyCaller{}, keyID(0), false},
		{"no key named, no key", KeyCaller{}, nil, true},
		{"no key named, an owner key", KeyCaller{ID: b, Role: RoleOwner}, nil, true},
		{"no key named, an admin key", KeyCaller{ID: b, Role: RoleAdmin}, nil, true},
		{"no key named, a sender key", KeyCaller{ID: b, Role: RoleSender}, nil, false},
		{"no key named, a drafter key", KeyCaller{ID: b, Role: RoleDrafter}, nil, false},
		{"no key named, a reader key", KeyCaller{ID: b, Role: RoleReader}, nil, false},
		{"no key named, a key with an empty role", KeyCaller{ID: b}, nil, false},
		{"no key named, a key with an unknown role", KeyCaller{ID: b, Role: "root"}, nil, false},
	} {
		if got := c.scope.HoldsMandate(c.key); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// scopedRule is a mode line on the channel 7 under an active mandate that allows commitments.
func scopedRule(id, mandate int64, key *int64, send string) SendRule {
	active, channel := MandateStateActive, int64(7)
	return SendRule{ID: id, ChannelID: &channel, Send: send, Mark: MarkMarquee, MandateID: &mandate,
		MandateState: &active, MandateKeyID: key, MandateCommitment: true}
}

func modeOnChannel7(rules []SendRule) SendMode {
	channel := int64(7)
	return ResolveSendMode(rules, SendContext{ChannelID: &channel}, "")
}

func TestAutomaticModeOfAKeyNeverServesAnother(t *testing.T) {
	rules := []SendRule{scopedRule(1, 10, keyID(4), SendAuto), scopedRule(2, 11, nil, SendAuto)}
	for _, c := range []struct {
		name    string
		scope   KeyCaller
		send    string
		mandate int64 // 0 for none
	}{
		{"key A sends under its own mandate", KeyCaller{ID: 4, Role: RoleSender}, SendAuto, 10},
		{"a new sender key starts with none", KeyCaller{ID: 5, Role: RoleSender}, SendProposal, 0},
		{"an owner key sends under the mandate with no key", KeyCaller{ID: 6, Role: RoleOwner}, SendAuto, 11},
		{"a call without a key too", KeyCaller{}, SendAuto, 11},
	} {
		mode := modeOnChannel7(ScopeSendRules(rules, c.scope))
		if mode.Send != c.send {
			t.Errorf("%s: %s, want %s", c.name, mode.Send, c.send)
		}
		for what, got := range map[string]*int64{"mandate": mode.MandateID, "commitment": mode.CommitmentMandateID} {
			if (got == nil) != (c.mandate == 0) || (got != nil && *got != c.mandate) {
				t.Errorf("%s: %s %v, want %d", c.name, what, got, c.mandate)
			}
		}
	}
}

func TestNeverWithoutAKeyHoldsEveryKey(t *testing.T) {
	own := scopedRule(1, 10, keyID(4), SendAuto)
	own.TopicID = keyID(3) // more specific than the owner's never, which still wins
	rules := []SendRule{own, scopedRule(2, 11, nil, SendNever), scopedRule(3, 12, keyID(5), SendNever)}
	kept := ScopeSendRules(rules, KeyCaller{ID: 4, Role: RoleSender})
	if ids := ruleIDs(kept); !slices.Equal(ids, []int64{1, 2}) {
		t.Fatalf("lines kept %v, want its own and the owner's never", ids)
	}
	if kept[1].MandateCommitment {
		t.Error("a never kept for another key must not carry a commitment")
	}
	if !rules[1].MandateCommitment {
		t.Error("the lines given must not change")
	}
	channel := int64(7)
	mode := ResolveSendMode(kept, SendContext{ChannelID: &channel, TopicID: keyID(3)}, "")
	if mode.Send != SendNever || mode.CommitmentMandateID != nil {
		t.Errorf("mode %s, commitment %v: the owner's never holds", mode.Send, mode.CommitmentMandateID)
	}
	// the never of key 5 says nothing of the others
	if got := modeOnChannel7(ScopeSendRules(rules[2:], KeyCaller{})).Send; got != SendProposal {
		t.Errorf("a never of another key gave %s to a call without a key", got)
	}
}

func TestRulesWithoutAMandateServeEveryKey(t *testing.T) {
	rules := []SendRule{{ID: 1, Send: SendProposal, Mark: MarkNinja, SystemDefault: true}, {ID: 2, Send: SendNever}}
	for _, scope := range []KeyCaller{{}, {ID: 4, Role: RoleReader}, {ID: 4}} {
		if got := ruleIDs(ScopeSendRules(rules, scope)); !slices.Equal(got, []int64{1, 2}) {
			t.Errorf("%+v: %v", scope, got)
		}
	}
}

func TestCollectionSeesTheAutomaticLinesOfEveryKey(t *testing.T) {
	rules := []SendRule{scopedRule(1, 10, keyID(4), SendAuto), scopedRule(2, 11, keyID(4), SendNever),
		scopedRule(3, 12, keyID(5), SendProposal), scopedRule(4, 13, nil, SendNever), {ID: 5, Send: SendProposal}}
	if got := ruleIDs(CollectionSendRules(rules)); !slices.Equal(got, []int64{1, 4, 5}) {
		t.Errorf("lines kept %v: what restricts one key must not hide the automatic channel of another", got)
	}
}

func TestWhatTheCollectionWokeForReadsAsTheCallersOwn(t *testing.T) {
	ofA, keyless := scopedRule(1, 10, keyID(4), SendAuto), scopedRule(2, 11, nil, SendAuto)
	restricted := scopedRule(3, 12, keyID(5), SendProposal)
	a, b := KeyCaller{ID: 4, Role: RoleSender}, KeyCaller{ID: 5, Role: RoleSender}
	onChannel := func(id int64) []WokenMessage {
		return []WokenMessage{{Send: SendContext{ChannelID: &id, Interlocutors: []SendInterlocutor{{}}}}}
	}
	elsewhere := scopedRule(4, 13, keyID(5), SendAuto)
	elsewhere.ChannelID = keyID(8)
	for _, c := range []struct {
		name  string
		rules []SendRule
		scope KeyCaller
		want  string
	}{
		{"key A reads its own automatic channel", []SendRule{ofA}, a, WakeupAutoChannel},
		{"key B never reads automatic under the mandate of A", []SendRule{ofA, restricted}, b, WakeupIncoming},
		{"nor when B has an automatic channel elsewhere", []SendRule{ofA, elsewhere}, b, WakeupIncoming},
		{"nor a call without a key", []SendRule{ofA}, KeyCaller{}, WakeupIncoming},
		{"nor an owner key", []SendRule{ofA}, KeyCaller{ID: 6, Role: RoleOwner}, WakeupIncoming},
		{"nor key B under a mandate with no key", []SendRule{keyless}, b, WakeupIncoming},
		{"nor key B once that mandate has ended", nil, b, WakeupIncoming},
		{"single agent: as before", []SendRule{keyless}, KeyCaller{}, WakeupAutoChannel},
		{"single agent, the mandate ended since: as before", nil, KeyCaller{}, WakeupAutoChannel},
	} {
		if got := ShownWakeupReason(WakeupAutoChannel, c.rules, c.scope, onChannel(7)); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
		if got := ShownWakeupReason(WakeupUrgent, c.rules, c.scope, onChannel(7)); got != WakeupUrgent {
			t.Errorf("%s: another reason became %s", c.name, got)
		}
	}
	both := append(onChannel(7), onChannel(8)...)
	if got := ShownWakeupReason(WakeupAutoChannel, []SendRule{ofA, elsewhere}, b, both); got != WakeupAutoChannel {
		t.Errorf("a wake-up with a message of B's own automatic channel reads %s", got)
	}
	// and the mode the same readers show is resolved on the lines of the caller alone
	if got := modeOnChannel7(ScopeSendRules([]SendRule{ofA}, b)); got.Send != SendProposal || got.MandateID != nil {
		t.Errorf("key B reads mode %s under mandate %v", got.Send, got.MandateID)
	}
}

func TestAKeyWithAReachSuspendsItselfOrEveryKeyNeverAnotherByName(t *testing.T) {
	reach := &Reach{}
	if err := KeySuspensionInReach(nil, 0, 5); err != nil {
		t.Errorf("without a reach any key may be named: %v", err)
	}
	if err := KeySuspensionInReach(reach, 4, 4); err != nil {
		t.Errorf("its own key: %v", err)
	}
	other, missing := KeySuspensionInReach(reach, 4, 5), KeySuspensionInReach(reach, 4, 999)
	var refusal *AppError
	if !errors.As(other, &refusal) || refusal.Code != CodeOutsideReach {
		t.Fatalf("another key: %v", other)
	}
	if missing == nil || missing.Error() != other.Error() {
		t.Errorf("a key that does not exist must answer as another one: %v, %v", missing, other)
	}
	if KeySuspensionInReach(reach, 0, 0) == nil {
		t.Error("no key is never the key named")
	}
}

func TestListingsShowTheMandatesOfTheCaller(t *testing.T) {
	for _, c := range []struct {
		scope KeyCaller
		key   *int64
		want  bool
	}{
		{KeyCaller{}, keyID(4), true}, {KeyCaller{ID: 6, Role: RoleOwner}, keyID(4), true},
		{KeyCaller{ID: 4, Role: RoleReader}, keyID(4), true}, {KeyCaller{ID: 5, Role: RoleSender}, keyID(4), false},
		{KeyCaller{ID: 5, Role: RoleSender}, nil, false},
	} {
		if got := c.scope.SeesMandate(c.key); got != c.want {
			t.Errorf("%+v, mandate of %v: %v, want %v", c.scope, c.key, got, c.want)
		}
	}
}

func ruleIDs(rules []SendRule) []int64 {
	ids := []int64{}
	for _, r := range rules {
		ids = append(ids, r.ID)
	}
	return ids
}

func TestSuspensionOfAKeyNeverLiftsTheGlobalOne(t *testing.T) {
	for _, c := range []struct{ global, key, want bool }{
		{false, false, false}, {false, true, true}, {true, false, true}, {true, true, true},
	} {
		if got := (AutoSuspension{Global: c.global, Key: c.key}).On(); got != c.want {
			t.Errorf("global %v, key %v: suspended %v, want %v", c.global, c.key, got, c.want)
		}
	}
}

func TestCapsCountEachKeyApart(t *testing.T) {
	now := time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC)
	en := mustTranslator(t, "en")
	at := func(minutes int) string { return ToUTCISO(now.Add(-time.Duration(minutes) * time.Minute)) }
	// three sends of key 4, one of key 5, one without a key
	sends := []AutoSend{{at(50), 4}, {at(40), 4}, {at(30), 4}, {at(20), 5}, {at(10), 0}}
	for _, c := range []struct {
		name string
		caps ScopedCaps
		key  int64
		want []string // a word of each refusal, in order
	}{
		{"key 4 reached its own cap", ScopedCaps{Key: AutoSendCaps{Hourly: 3}}, 4, []string{"this client key"}},
		{"the sends of key 4 do not spend the cap of key 5", ScopedCaps{Key: AutoSendCaps{Hourly: 2}}, 5, nil},
		{"key 5 reached its own", ScopedCaps{Key: AutoSendCaps{Daily: 1}}, 5, []string{"this client key"}},
		{"a call without a key has no key cap", ScopedCaps{Key: AutoSendCaps{Hourly: 1}}, 0, nil},
		{"a high cap of the key stays under the global one",
			ScopedCaps{Global: AutoSendCaps{Hourly: 5}, Key: AutoSendCaps{Hourly: 100}}, 5, []string{"5/5"}},
		{"both reached, the global one first",
			ScopedCaps{Global: AutoSendCaps{Hourly: 5}, Key: AutoSendCaps{Hourly: 3}}, 4, []string{"5/5", "3/3"}},
		{"the global cap counts every key", ScopedCaps{Global: AutoSendCaps{Hourly: 6}}, 4, nil},
		{"no cap", ScopedCaps{}, 4, nil},
	} {
		refusals := EvaluateScopedCaps(c.caps, sends, c.key, now, time.UTC, en)
		if len(refusals) != len(c.want) {
			t.Errorf("%s: %d refusals %+v, want %d", c.name, len(refusals), refusals, len(c.want))
			continue
		}
		for i, word := range c.want {
			if refusals[i].Code != CodeAutoSendCapReached || !strings.Contains(refusals[i].Reason, word) {
				t.Errorf("%s: refusal %+v, want %q", c.name, refusals[i], word)
			}
		}
	}
}

func TestSingleAgentCapsAnswerAsBefore(t *testing.T) {
	now := time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC)
	en := mustTranslator(t, "en")
	times := []string{ToUTCISO(now.Add(-30 * time.Minute)), ToUTCISO(now.Add(-5 * time.Minute))}
	sends := []AutoSend{{AtUTC: times[0]}, {AtUTC: times[1]}}
	caps := AutoSendCaps{Hourly: 2, Daily: 2}
	before := EvaluateAutoSendCaps(caps, times, now, time.UTC, en)
	after := EvaluateScopedCaps(ScopedCaps{Global: caps}, sends, 0, now, time.UTC, en)
	if !slices.EqualFunc(before, after, func(a, b Refusal) bool { return a.Code == b.Code && a.Reason == b.Reason && a.Rule == b.Rule }) {
		t.Errorf("without a key: %+v, before %+v", after, before)
	}
}

func TestKeyCapsChangeAsksTheOwnerOnlyToWiden(t *testing.T) {
	for _, c := range []struct {
		name     string
		old, new AutoSendCaps
		want     bool
	}{
		{"set from none", AutoSendCaps{}, AutoSendCaps{Hourly: 5, Daily: 20}, false},
		{"lower both", AutoSendCaps{Hourly: 5, Daily: 20}, AutoSendCaps{Hourly: 2, Daily: 10}, false},
		{"unchanged", AutoSendCaps{Hourly: 5}, AutoSendCaps{Hourly: 5}, false},
		{"raise the hourly one", AutoSendCaps{Hourly: 5, Daily: 20}, AutoSendCaps{Hourly: 6, Daily: 20}, true},
		{"raise the daily one while lowering the other", AutoSendCaps{Hourly: 5, Daily: 20}, AutoSendCaps{Hourly: 1, Daily: 21}, true},
		{"remove one", AutoSendCaps{Hourly: 5, Daily: 20}, AutoSendCaps{Hourly: 5}, true},
	} {
		if got := KeyCapsRequireApproval(c.old, c.new); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
