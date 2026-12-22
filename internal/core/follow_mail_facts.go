// The typed fields of a mail as facts of the follow rules (visum#821): their names, their closed values, how
// a mail carries them and what `--why` says of them. What the sender sets is read through
// SourceMailFacts.Trusted only, so that a forged header matches no rule. Pure.

package core

import (
	"regexp"
	"slices"
	"strings"
)

// The mail facts, all qualifiers.
const (
	FactMailKind             FollowFact = "mail_kind"
	FactAutoSubmitted        FollowFact = "auto_submitted"
	FactPrecedence           FollowFact = "precedence"
	FactListID               FollowFact = "list_id"
	FactUnsubscribe          FollowFact = "unsubscribe"
	FactImportance           FollowFact = "importance"
	FactReadReceiptRequested FollowFact = "read_receipt_requested"
	FactDMARC                FollowFact = "dmarc"
	FactNotificationReason   FollowFact = "notification_reason"
	FactFlagged              FollowFact = "flagged"
)

// followSenderFacts are the facts the sender sets: without a DMARC pass a mail does not carry them, an
// invitation aside, which stays one.
var followSenderFacts = []FollowFact{FactMailKind, FactAutoSubmitted, FactPrecedence, FactListID, FactUnsubscribe,
	FactImportance, FactReadReceiptRequested, FactNotificationReason}

func isFollowMailFact(fact FollowFact) bool {
	return fact == FactDMARC || fact == FactFlagged || slices.Contains(followSenderFacts, fact)
}

// followUntrustedMismatch names a sender-set fact beside a `dmarc` that never passes: no mail carries both.
func followUntrustedMismatch(c FollowCondition) (FollowFact, bool) {
	if len(c[FactDMARC]) == 0 || slices.Contains(c[FactDMARC], FollowText(MailDMARCPass)) {
		return "", false
	}
	for _, fact := range followSenderFacts {
		invitation := fact == FactMailKind && slices.Contains(c[fact], FollowText(MailKindInvitation))
		if len(c[fact]) > 0 && !invitation {
			return fact, true
		}
	}
	return "", false
}

// followMailValues is a vocabulary a rule can name: all but "absent", which is a fact the mail does not carry.
func followMailValues(vocabulary []string) []string {
	return slices.DeleteFunc(slices.Clone(vocabulary), func(value string) bool { return value == MailAbsent })
}

var followListIDPattern = regexp.MustCompile("^[a-z0-9.!#$%&'*+=?^_`{|}~-]{1,255}$")

// normalizeFollowListID is a list identifier as a condition holds it: trimmed, lower case, no angle brackets.
func normalizeFollowListID(id string) string {
	return strings.ToLower(strings.TrimSpace(strings.Trim(strings.TrimSpace(id), "<>")))
}

// addFollowMailFacts adds what a mail carries to the facts of its message.
func addFollowMailFacts(facts FollowFacts, mail *SourceMailFacts) {
	if mail == nil {
		return
	}
	trusted := mail.Trusted()
	for _, field := range []struct {
		fact  FollowFact
		value string
	}{
		{FactMailKind, trusted.Kind}, {FactAutoSubmitted, trusted.AutoSubmitted}, {FactPrecedence, trusted.Precedence},
		{FactListID, trusted.ListID}, {FactUnsubscribe, trusted.Unsubscribe}, {FactImportance, trusted.Importance},
		{FactDMARC, trusted.DMARC}, {FactNotificationReason, trusted.NotificationReason},
	} {
		if field.value != "" && field.value != MailAbsent {
			facts[field.fact] = []FollowValue{FollowText(field.value)}
		}
	}
	// A bool has no "absent": the one the sender sets is left out when it cannot be trusted.
	if mail.SenderFieldsTrusted() {
		facts[FactReadReceiptRequested] = []FollowValue{FollowBool(trusted.ReadReceiptRequested)}
	}
	facts[FactFlagged] = []FollowValue{FollowBool(trusted.Flagged)}
}

// IgnoredFields are the sender-set fields a mail carries that are not read, for lack of a DMARC pass. An
// ordinary kind and no offer to unsubscribe are what a mail without the header holds: they are not carried.
func (f SourceMailFacts) IgnoredFields() []FollowFact {
	trusted := f.Trusted()
	out := []FollowFact{}
	for _, field := range []struct {
		fact         FollowFact
		stored, read string
	}{
		{FactMailKind, f.Kind, trusted.Kind}, {FactAutoSubmitted, f.AutoSubmitted, trusted.AutoSubmitted},
		{FactPrecedence, f.Precedence, trusted.Precedence}, {FactListID, f.ListID, trusted.ListID},
		{FactUnsubscribe, f.Unsubscribe, trusted.Unsubscribe}, {FactImportance, f.Importance, trusted.Importance},
		{FactNotificationReason, f.NotificationReason, trusted.NotificationReason},
	} {
		silent := []string{"", MailAbsent, MailKindOrdinary, MailUnsubscribeNone}
		if field.stored != field.read && !slices.Contains(silent, field.stored) {
			out = append(out, field.fact)
		}
	}
	if f.ReadReceiptRequested && !trusted.ReadReceiptRequested {
		out = append(out, FactReadReceiptRequested)
	}
	return out
}

// FollowMailWhy is what `--why` says of the mail fields of a message, beside what the rules matched.
type FollowMailWhy struct {
	DMARC   string       // the verdict the mail was read with
	Ignored []FollowFact // fields the mail carries, some rule tests, and are not read for lack of a DMARC pass
}

// ExplainFollowMail is nil for a message with no mail fields, or when no rule tests one.
func ExplainFollowMail(rules []FollowRule, m FollowMessageFeatures) *FollowMailWhy {
	if m.Mail == nil {
		return nil
	}
	tested := followTestedMailFacts(rules)
	if len(tested) == 0 {
		return nil
	}
	out := &FollowMailWhy{DMARC: m.Mail.DMARC}
	for _, fact := range m.Mail.IgnoredFields() {
		if tested[fact] {
			out.Ignored = append(out.Ignored, fact)
		}
	}
	return out
}

// followTestedMailFacts are the mail facts some rule tests, in `when` or in `unless`.
func followTestedMailFacts(rules []FollowRule) map[FollowFact]bool {
	tested := map[FollowFact]bool{}
	for _, rule := range rules {
		compiled := followCompiled(rule)
		for _, clause := range append([]FollowCondition{compiled.When}, compiled.Unless...) {
			for _, fact := range clause.facts() {
				if isFollowMailFact(fact) {
					tested[fact] = true
				}
			}
		}
	}
	return tested
}
