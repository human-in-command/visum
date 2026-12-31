package core

import (
	"reflect"
	"testing"
)

func TestTrustMandateOfAutomaticMandateFlags(t *testing.T) {
	flagsOf := func(flags ...string) []string { return append([]string{}, flags...) }
	cases := []struct {
		name  string
		facts TrustMandateFacts
		ok    bool
		flags []string
	}{
		{
			name:  "proposal only is not automatic",
			facts: TrustMandateFacts{ID: 1, Supervision: SupervisionNone, HasExpiry: true, Rules: []TrustRule{{Send: SendProposal, Mark: MarkMarquee}}},
			ok:    false,
		},
		{
			name:  "never sends is not automatic",
			facts: TrustMandateFacts{ID: 2, Rules: []TrustRule{{Send: SendNever, Mark: MarkNinja}}},
			ok:    false,
		},
		{
			name:  "automatic, marked, supervised, expiring: no flag",
			facts: TrustMandateFacts{ID: 3, Supervision: SupervisionAfterEach, HasExpiry: true, Rules: []TrustRule{{Send: SendAuto, Mark: MarkMarquee}}},
			ok:    true,
			flags: flagsOf(),
		},
		{
			name:  "unmarked automatic rule",
			facts: TrustMandateFacts{ID: 4, Supervision: SupervisionAfterEach, HasExpiry: true, Rules: []TrustRule{{Send: SendAuto, Mark: MarkNinja}}},
			ok:    true,
			flags: flagsOf(TrustFlagUnmarked),
		},
		{
			name: "every flag, in report order",
			facts: TrustMandateFacts{ID: 5, Commitment: true, Supervision: SupervisionNone, HasExpiry: false,
				Rules: []TrustRule{{Send: SendProposal, Mark: MarkMarquee}, {Send: SendAuto, Mark: MarkNinja}}},
			ok:    true,
			flags: flagsOf(TrustFlagUnmarked, TrustFlagAllowsCommitment, TrustFlagUnsupervised, TrustFlagNoExpiry),
		},
		{
			name:  "a marked auto rule next to an unmarked proposal does not count as unmarked",
			facts: TrustMandateFacts{ID: 6, Supervision: SupervisionPerPhase, HasExpiry: true, Rules: []TrustRule{{Send: SendAuto, Mark: MarkMarquee}, {Send: SendProposal, Mark: MarkNinja}}},
			ok:    true,
			flags: flagsOf(),
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mandate, ok := TrustMandateOf(c.facts)
			if ok != c.ok {
				t.Fatalf("automatic: got %v, want %v", ok, c.ok)
			}
			if !ok {
				return
			}
			if mandate.ID != c.facts.ID {
				t.Errorf("id: got %d, want %d", mandate.ID, c.facts.ID)
			}
			if !reflect.DeepEqual(mandate.Flags, c.flags) {
				t.Errorf("flags: got %v, want %v", mandate.Flags, c.flags)
			}
		})
	}
}

func TestTrustPostureWarnsOnlyForDeclaredAutomaticMandates(t *testing.T) {
	auto := []TrustMandate{{ID: 7, Flags: []string{}}}
	cases := []struct {
		name    string
		in      TrustInput
		warning bool
	}{
		{"declared approvals under an automatic mandate", TrustInput{ApprovalVerify: ApprovalVerifyNone, AutoMandates: auto, AutoInForce: true}, true},
		{"verified by notes, automatic mandate", TrustInput{ApprovalVerify: ApprovalVerifyNotes, AutoMandates: auto, AutoInForce: true}, false},
		{"verified by bridge, automatic mandate", TrustInput{ApprovalVerify: ApprovalVerifyBridge, AutoMandates: auto, AutoInForce: true}, false},
		{"a mandate where nothing can leave alone", TrustInput{ApprovalVerify: ApprovalVerifyNone, AutoMandates: auto}, false},
		{"declared approvals, no automatic mandate", TrustInput{ApprovalVerify: ApprovalVerifyNone}, false},
		{"unknown approval mode is not declared", TrustInput{ApprovalVerify: "", AutoMandates: auto, AutoInForce: true}, false},
		{"a key with no reach is told", TrustInput{ApprovalVerify: ApprovalVerifyNone, AutoMandates: auto, AutoInForce: true,
			KeyReach: &TrustKeyReach{}}, true},
		{"a key with a reach is not told of the mandates", TrustInput{ApprovalVerify: ApprovalVerifyNone,
			AutoMandates: auto, AutoInForce: true, KeyReach: &TrustKeyReach{Accounts: []string{"home-mail"}}}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := TrustPostureOf(c.in).DeclaredAutoWarning; got != c.warning {
				t.Errorf("warning: got %v, want %v", got, c.warning)
			}
		})
	}
}

func TestTrustPostureKeepsEveryFactAsGiven(t *testing.T) {
	readable := false
	in := TrustInput{
		ApprovalVerify: ApprovalVerifyBridge, AccessMode: AccessModeProtected, ServedBySocket: true,
		DatabaseReadable: &readable, AutoBlockAttachments: true,
		AutoMandates: []TrustMandate{{ID: 9, Flags: []string{TrustFlagNoExpiry}}},
	}
	got := TrustPostureOf(in)
	if got.ApprovalVerify != ApprovalVerifyBridge || got.AccessMode != AccessModeProtected || !got.ServedBySocket ||
		got.DatabaseReadable == nil || *got.DatabaseReadable || !got.AutoBlockAttachments {
		t.Errorf("facts changed: %+v", got)
	}
	if !reflect.DeepEqual(got.AutoMandates, in.AutoMandates) {
		t.Errorf("mandates changed: %+v", got.AutoMandates)
	}
	if got.DeclaredAutoWarning {
		t.Errorf("verified approvals raise no warning")
	}
}
