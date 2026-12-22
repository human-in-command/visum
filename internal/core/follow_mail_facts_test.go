// One pure test per mail fact of the follow rules (visum#821): how a mail carries it, how a rule reads it
// and what is refused.

package core

import (
	"slices"
	"testing"
)

// passingMail is a fictional mail whose sender's domain passed DMARC, every field set.
func passingMail() SourceMailFacts {
	return SourceMailFacts{Kind: MailKindAutoReply, AutoSubmitted: MailAutoReplied, Precedence: MailPrecedenceBulk,
		ListID: "news.example.com", Unsubscribe: MailUnsubscribeOneClick, Importance: MailImportanceHigh,
		ReadReceiptRequested: true, DMARC: MailDMARCPass, NotificationReason: MailReasonReviewRequested, Flagged: true}
}

func mailFeatures(mail *SourceMailFacts) FollowMessageFeatures {
	return FollowMessageFeatures{ChannelType: ChannelMail}.WithStoredFacts(FollowStoredFacts{Mail: mail})
}

func TestMailFacts(t *testing.T) {
	mail := passingMail()
	facts := FollowFactsOf(mailFeatures(&mail))
	forged := mail
	forged.DMARC = MailDMARCFail
	untrusted := FollowFactsOf(mailFeatures(&forged))
	for fact, want := range map[FollowFact]FollowValue{
		FactMailKind: FollowText("auto_reply"), FactAutoSubmitted: FollowText("auto_replied"),
		FactPrecedence: FollowText("bulk"), FactListID: FollowText("news.example.com"),
		FactUnsubscribe: FollowText("one_click"), FactImportance: FollowText("high"),
		FactReadReceiptRequested: FollowBool(true), FactNotificationReason: FollowText("review_requested"),
		FactDMARC: FollowText("pass"), FactFlagged: FollowBool(true),
	} {
		rule := FollowCondition{fact: {want}}
		if !rule.Holds(facts) {
			t.Errorf("%s: got %+v want %+v", fact, facts[fact], want)
		}
		setByProvider := fact == FactDMARC || fact == FactFlagged
		if !setByProvider && untrusted[fact] != nil {
			t.Errorf("%s: carried without a DMARC pass: %+v", fact, untrusted[fact])
		}
	}
}

func TestMailFactsNotCarried(t *testing.T) {
	invitation := SourceMailFacts{Kind: MailKindInvitation, DMARC: MailAbsent}
	got := FollowFactsOf(mailFeatures(&invitation))
	if !slices.Equal(got[FactMailKind], []FollowValue{FollowText("invitation")}) || got[FactDMARC] != nil {
		t.Errorf("an invitation stays one, an absent verdict is no fact: %+v", got)
	}
	for name, facts := range map[string]FollowFacts{
		"a mail without typed fields": FollowFactsOf(mailFeatures(nil)),
		"a chat": FollowFactsOf(FollowMessageFeatures{ChannelType: "chat_1a1"}.
			WithStoredFacts(FollowStoredFacts{Mail: &invitation})),
	} {
		if facts[FactMailKind] != nil || facts[FactFlagged] != nil {
			t.Errorf("%s: %+v", name, facts)
		}
	}
}

func TestMailFactRules(t *testing.T) {
	tr := mustTranslator(t, "en")
	for text, accepted := range map[string]bool{
		`{"when":{"mail_kind":["delivery_report","auto_reply"]},"level":"mute"}`:                      true,
		`{"when":{"list_id":"<News.Example.com>","precedence":"bulk"},"level":"mute"}`:                true,
		`{"when":{"notification_reason":"review_requested"},"level":"urgent"}`:                        true,
		`{"when":{"read_receipt_requested":true,"flagged":false},"level":"follow"}`:                   true,
		`{"when":{"dmarc":["fail","pass"],"unsubscribe":"none","importance":"other"},"level":"mute"}`: true,
		`{"when":{"dmarc":"fail","mail_kind":"invitation","flagged":true},"level":"mute"}`:            true,
		`{"when":{"dmarc":"fail","list_id":"news.example.com"},"level":"mute"}`:                       false,
		`{"when":{"mail_kind":"absent"},"level":"mute"}`:                                              false,
		`{"when":{"auto_submitted":"yes"},"level":"mute"}`:                                            false,
		`{"when":{"list_id":"two words"},"level":"mute"}`:                                             false,
		`{"when":{"flagged":"true"},"level":"mute"}`:                                                  false,
		`{"when":{"precedence":"bulk","channel_type":"group_chat"},"level":"mute"}`:                   false,
		`{"when":{"flagged":true,"event_change":"modified"},"level":"mute"}`:                          false,
	} {
		if err := checkFollowRule(text, FollowRuleContext{}, tr); (err == nil) != accepted {
			t.Errorf("%s: %v", text, err)
		}
	}
}

func TestExplainFollowMail(t *testing.T) {
	rules := []FollowRule{{ID: followPtr(1), Level: "mute", Conditions: &FollowConditions{
		When: FollowCondition{FactListID: {FollowText("news.example.com")}, FactImportance: {FollowText("high")}}}}}
	mail := passingMail()
	why := ExplainFollowMail(rules, mailFeatures(&mail))
	if why == nil || why.DMARC != MailDMARCPass || len(why.Ignored) != 0 {
		t.Errorf("read with a pass: %+v", why)
	}
	mail.DMARC = MailDMARCFail
	why = ExplainFollowMail(rules, mailFeatures(&mail))
	if why == nil || !slices.Equal(why.Ignored, []FollowFact{FactListID, FactImportance}) {
		t.Errorf("carried and tested: %+v", why)
	}
	// A personal mail with no such header: nothing of it is ignored.
	personal := SourceMailFacts{Kind: MailKindOrdinary, AutoSubmitted: MailAbsent, Precedence: MailAbsent,
		Unsubscribe: MailUnsubscribeNone, Importance: MailAbsent, DMARC: MailDMARCFail, NotificationReason: MailAbsent}
	why = ExplainFollowMail(rules, mailFeatures(&personal))
	if why == nil || len(why.Ignored) != 0 || len(personal.IgnoredFields()) != 0 {
		t.Errorf("a header the mail does not carry: %+v %v", why, personal.IgnoredFields())
	}
	if ExplainFollowMail(nil, mailFeatures(&mail)) != nil || ExplainFollowMail(rules, mailFeatures(nil)) != nil {
		t.Error("nothing to say without a mail rule or without mail fields")
	}
}
