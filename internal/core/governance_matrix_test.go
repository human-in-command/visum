// Pure unit tests of the send matrix (ported from the matrix cases of the Python suite):
// specificity, the explicit never, mail defaults, commitment cover, the automatic-answer
// obstacles, and the topics that would qualify a context.
package core

import (
	"strings"
	"testing"
)

func govInt64(v int64) *int64 { return &v }
func govStr(v string) *string { return &v }

func govRule(id int64, send, mark string) SendRule {
	return SendRule{ID: id, Send: send, Mark: mark}
}

func govCtx(channelID int64, channelType string, personID, topicID int64) SendContext {
	ctx := SendContext{Interlocutors: []SendInterlocutor{{PersonID: govInt64(personID)}}}
	if channelID != 0 {
		ctx.ChannelID = govInt64(channelID)
	}
	if channelType != "" {
		ctx.ChannelType = govStr(channelType)
	}
	if topicID != 0 {
		ctx.TopicID = govInt64(topicID)
	}
	return ctx
}

func TestSendMatrixSpecificityOrder(t *testing.T) {
	channelRule := govRule(1, SendAuto, MarkNinja)
	channelRule.ChannelType = govStr("chat_1a1")
	personRule := govRule(2, SendProposal, MarkMarquee)
	personRule.PersonID = govInt64(7)
	topicRule := govRule(3, SendAuto, MarkMarquee)
	topicRule.TopicID = govInt64(9)
	rules := []SendRule{channelRule, personRule, topicRule}

	mode := ResolveSendMode(rules, govCtx(0, "chat_1a1", 7, 9), "")
	if mode.Send != SendAuto || mode.RuleID == nil || *mode.RuleID != 3 {
		t.Fatalf("the topic rule wins: %+v", mode)
	}
	mode = ResolveSendMode(rules, govCtx(0, "chat_1a1", 7, 0), "")
	if mode.Send != SendProposal || *mode.RuleID != 2 {
		t.Fatalf("the person rule wins without a topic: %+v", mode)
	}
	mode = ResolveSendMode(rules, govCtx(0, "chat_1a1", 8, 0), "")
	if *mode.RuleID != 1 {
		t.Fatalf("the type rule wins for another contact: %+v", mode)
	}
}

func TestSendMatrixExplicitNeverWins(t *testing.T) {
	neverRule := govRule(1, SendNever, MarkNinja)
	neverRule.PersonID = govInt64(7)
	autoRule := govRule(2, SendAuto, MarkMarquee)
	autoRule.TopicID = govInt64(9)
	autoRule.ChannelID = govInt64(3)
	mode := ResolveSendMode([]SendRule{autoRule, neverRule}, govCtx(3, "", 7, 9), "")
	if mode.Send != SendNever || *mode.RuleID != 1 {
		t.Fatalf("a scoped never beats a more specific auto: %+v", mode)
	}
	joined := strings.Join(mode.Explanation, "\n")
	if !strings.Contains(joined, "an explicit \"never\" always wins") {
		t.Fatalf("the explanation says why: %s", joined)
	}
}

func TestSendMatrixNeverExceptionSameMandate(t *testing.T) {
	neverRule := govRule(1, SendNever, MarkNinja)
	neverRule.PersonID = govInt64(7)
	neverRule.MandateID = govInt64(5)
	neverRule.MandateState = govStr(MandateStateActive)
	sibling := govRule(2, SendAuto, MarkMarquee)
	sibling.PersonID = govInt64(7)
	sibling.TopicID = govInt64(9)
	sibling.MandateID = govInt64(5)
	sibling.MandateState = govStr(MandateStateActive)
	mode := ResolveSendMode([]SendRule{neverRule, sibling}, govCtx(0, "", 7, 9), "")
	if mode.Send != SendAuto || *mode.RuleID != 2 {
		t.Fatalf("a refined sibling of the same mandate may speak: %+v", mode)
	}
	// Without the topic the sibling does not match and the never stands.
	mode = ResolveSendMode([]SendRule{neverRule, sibling}, govCtx(0, "", 7, 0), "")
	if mode.Send != SendNever {
		t.Fatalf("the never stands outside the refined scope: %+v", mode)
	}
}

func TestSendMatrixInactiveMandateIgnored(t *testing.T) {
	rule := govRule(1, SendAuto, MarkNinja)
	rule.MandateID = govInt64(5)
	rule.MandateState = govStr(MandateStateProposed)
	rule.TopicID = govInt64(9)
	mode := ResolveSendMode([]SendRule{rule}, govCtx(0, "", 7, 9), "")
	if mode.RuleID != nil || mode.Send != SendProposal || mode.Mark != MarkMarquee {
		t.Fatalf("a proposed mandate rule does not count, coded default applies: %+v", mode)
	}
	rule.MandateState = govStr(MandateStateActive)
	mode = ResolveSendMode([]SendRule{rule}, govCtx(0, "", 7, 9), "")
	if *mode.RuleID != 1 || mode.Send != SendAuto {
		t.Fatalf("an active mandate rule counts: %+v", mode)
	}
}

func TestSendMatrixMostConservativeContactWins(t *testing.T) {
	autoRule := govRule(1, SendAuto, MarkNinja)
	autoRule.PersonID = govInt64(7)
	proposalRule := govRule(2, SendProposal, MarkMarquee)
	proposalRule.PersonID = govInt64(8)
	ctx := SendContext{Interlocutors: []SendInterlocutor{{PersonID: govInt64(7)}, {PersonID: govInt64(8)}}}
	mode := ResolveSendMode([]SendRule{autoRule, proposalRule}, ctx, "")
	if mode.Send != SendProposal || *mode.RuleID != 2 {
		t.Fatalf("the most conservative contact wins: %+v", mode)
	}
	if !strings.Contains(strings.Join(mode.Explanation, "\n"), "multiple contacts") {
		t.Fatalf("the explanation says so: %v", mode.Explanation)
	}
}

func TestSendMatrixCodedDefaultMark(t *testing.T) {
	mode := ResolveSendMode(nil, govCtx(0, "", 7, 0), MarkNinja)
	if mode.Send != SendProposal || mode.Mark != MarkNinja || mode.WithoutTopic {
		t.Fatalf("the coded default with the plain mark: %+v", mode)
	}
	if _, err := CheckedDefaultMark("sparkly"); err == nil {
		t.Fatal("an unknown default mark is refused")
	}
	if m, err := CheckedDefaultMark(""); err != nil || m != MarkMarquee {
		t.Fatalf("an empty default mark is the marked one: %q %v", m, err)
	}
}

func TestSendMatrixMailAdjustments(t *testing.T) {
	systemNever := govRule(1, SendNever, MarkMarquee)
	systemNever.SystemDefault = true
	systemNever.ChannelType = govStr(ChannelMail)
	marked := "Signed"
	autoRule := govRule(2, SendAuto, MarkMarquee)
	autoRule.ChannelType = govStr(ChannelMail)
	autoRule.MarkedText = &marked
	rules := []SendRule{systemNever, autoRule}
	mode := ResolveSendMode(rules, govCtx(0, ChannelMail, 7, 0), "")
	if mode.Send != SendAuto || mode.Mark != MarkNinja || mode.MarkedText != nil {
		t.Fatalf("mail drops the coded never and the mark: %+v", mode)
	}
	personNever := govRule(3, SendNever, MarkNinja)
	personNever.ChannelType = govStr(ChannelMail)
	personNever.PersonID = govInt64(7)
	mode = ResolveSendMode([]SendRule{systemNever, personNever, autoRule}, govCtx(0, ChannelMail, 7, 0), "")
	if mode.Send != SendNever {
		t.Fatalf("a specific never still forbids mail: %+v", mode)
	}
}

func TestSendMatrixCommitmentCover(t *testing.T) {
	rule := govRule(1, SendAuto, MarkNinja)
	rule.MandateID = govInt64(5)
	rule.MandateState = govStr(MandateStateActive)
	rule.MandateCommitment = true
	rule.PersonID = govInt64(7)
	ctx := govCtx(0, "", 7, 0)
	mode := ResolveSendMode([]SendRule{rule}, ctx, "")
	if mode.CommitmentMandateID == nil || *mode.CommitmentMandateID != 5 {
		t.Fatalf("an active commitment mandate covers: %+v", mode)
	}
	if !ResolveCommitment([]SendRule{rule}, ctx, nil, "") {
		t.Fatal("the cover is answered without a handed-in mode too")
	}
	rule.MandateCommitment = false
	mode = ResolveSendMode([]SendRule{rule}, ctx, "")
	if mode.CommitmentMandateID != nil {
		t.Fatalf("no commitment flag, no cover: %+v", mode)
	}
	neverRule := govRule(2, SendNever, MarkNinja)
	neverRule.PersonID = govInt64(7)
	neverRule.MandateID = govInt64(5)
	neverRule.MandateState = govStr(MandateStateActive)
	neverRule.MandateCommitment = true
	withNever := []SendRule{neverRule, rule}
	rule.MandateCommitment = true
	mode = ResolveSendMode(withNever, ctx, "")
	if mode.CommitmentMandateID != nil {
		t.Fatalf("a never mode leaves no way for a commitment: %+v", mode)
	}
}

func TestAutoObstacleAndAgreement(t *testing.T) {
	mode := SendMode{Send: SendAuto, Mark: MarkNinja, TopicID: govInt64(9), Explanation: []string{"base"}}
	msg := &MessageForAuto{ID: 4, Status: "a_repondre", Sender: govStr("autrui")}
	if got := AutoObstacle(mode, "chat_1a1", msg, false, []int64{9}); got != "" {
		t.Fatalf("nothing stands in the way: %q", got)
	}
	if got := AutoObstacle(mode, "chat_1a1", msg, true, []int64{9}); got != AutoObstacleAlreadyAnswered {
		t.Fatalf("already answered: %q", got)
	}
	closed := &MessageForAuto{ID: 4, Status: "clos", Sender: govStr("autrui")}
	if got := AutoObstacle(mode, "chat_1a1", closed, false, []int64{9}); got != AutoObstacleClosed {
		t.Fatalf("closed: %q", got)
	}
	if got := AutoObstacle(mode, "chat_1a1", nil, false, []int64{9}); got != AutoObstacleNobodyWaiting {
		t.Fatalf("nobody waiting: %q", got)
	}
	own := &MessageForAuto{ID: 4, Status: "nouveau", Sender: govStr("assistant")}
	if got := AutoObstacle(mode, "chat_1a1", own, false, []int64{9}); got != AutoObstacleNobodyWaiting {
		t.Fatalf("our own message: %q", got)
	}
	if got := AutoObstacle(mode, "chat_1a1", msg, false, []int64{3}); got != AutoObstacleTopicToDeclare {
		t.Fatalf("a different declared topic: %q", got)
	}
	noTopic := mode
	noTopic.WithoutTopic = true
	noTopic.TopicID = nil
	if got := AutoObstacle(noTopic, "chat_1a1", msg, false, nil); got != AutoObstacleNoTopic {
		t.Fatalf("no topic: %q", got)
	}
	if got := AutoObstacle(mode, ChannelNotes, msg, true, nil); got != "" {
		t.Fatalf("notes are out of scope: %q", got)
	}
	converted := OnOwnerAgreement(mode, AutoObstacleAlreadyAnswered, govInt64(4))
	if converted.Send != SendProposal || !strings.Contains(converted.OnOwnerAgreement, "visum propose 4") {
		t.Fatalf("the mode becomes a proposal with its reason: %+v", converted)
	}
	if got := OnOwnerAgreement(mode, "", nil); got.Send != SendAuto {
		t.Fatalf("no obstacle, the mode stands: %+v", got)
	}
}

func TestAutoTopicsIfQualified(t *testing.T) {
	rule := govRule(1, SendAuto, MarkMarquee)
	rule.TopicID = govInt64(9)
	rule.MandateID = govInt64(5)
	rule.MandateState = govStr(MandateStateActive)
	topics := AutoTopicsIfQualified([]SendRule{rule}, govCtx(0, "chat_1a1", 7, 0), nil, "")
	if len(topics) != 1 || topics[0].TopicID != 9 || *topics[0].MandateID != 5 {
		t.Fatalf("one qualifying topic: %+v", topics)
	}
	if got := AutoTopicsIfQualified([]SendRule{rule}, govCtx(0, "chat_1a1", 7, 9), nil, ""); len(got) != 0 {
		t.Fatalf("a context that already carries a topic qualifies nothing: %+v", got)
	}
	if got := AutoTopicsIfQualified([]SendRule{rule}, govCtx(0, ChannelNotes, 7, 0), nil, ""); len(got) != 0 {
		t.Fatalf("notes qualify nothing: %+v", got)
	}
}

func TestApplyMarkOnce(t *testing.T) {
	if got := ApplyMark("a reply text", MarkMarquee, nil); got != DefaultMarkText+"\na reply text" {
		t.Fatalf("the mark goes on: %q", got)
	}
	if got := ApplyMark(DefaultMarkText+"\na reply text", MarkMarquee, nil); got != DefaultMarkText+"\na reply text" {
		t.Fatalf("the mark stays once: %q", got)
	}
	if got := ApplyMark("\u3000\x1f "+DefaultMarkText+" Hi", MarkMarquee, nil); got != "\u3000\x1f "+DefaultMarkText+" Hi" {
		t.Errorf("the blanks Python skips before the mark are not skipped: %q", got)
	}
	if got := ApplyMark("a reply text", MarkNinja, nil); got != "a reply text" {
		t.Fatalf("the plain mark changes nothing: %q", got)
	}
	custom := "Signed"
	if got := ApplyMark("a reply text", MarkMarquee, &custom); got != "Signed\na reply text" {
		t.Fatalf("a custom mark text: %q", got)
	}
}
