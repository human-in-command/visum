// Pure tests of what a client key with a reach may never write (#794), one for each: a conversation out of reach, an
// account out of reach or none, a target out of reach told apart from a missing one, a cap or an approval got round,
// and a write not opened by name. No database is opened.

package core

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

// scopedReach reaches account 1 (`alpha`) of space 10, and space 10 itself.
func scopedReach() *Reach {
	return ResolveReach([]ReachEntry{{SpaceID: 10}},
		[]ReachAccount{{ID: 1, SpaceID: 10, Slug: "alpha"}, {ID: 2, SpaceID: 20, Slug: "beta"}}, nil, nil)
}

func TestScopedKeyNeverWritesOnAConversationOutOfReach(t *testing.T) {
	cases := []struct {
		name  string
		reach *Reach
		ch    ReachChannel
		ok    bool
	}{
		{"in reach by account", scopedReach(), ReachChannel{ID: 1, AccountID: reachID(1)}, true},
		{"in reach by space", scopedReach(), ReachChannel{ID: 2, SpaceID: reachID(10)}, true},
		{"account out of reach", scopedReach(), ReachChannel{ID: 3, AccountID: reachID(2), SpaceID: reachID(10)}, false},
		{"space out of reach", scopedReach(), ReachChannel{ID: 4, SpaceID: reachID(20)}, false},
		{"no account nor space", scopedReach(), ReachChannel{ID: 5}, false},
		{"unscoped key", nil, ReachChannel{ID: 6, AccountID: reachID(2)}, true},
		{"unscoped key, nothing", nil, ReachChannel{ID: 7}, true},
	}
	for _, c := range cases {
		err := WriteReach(c.reach, WriteTarget{Conversation: &c.ch})
		if (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

func TestScopedKeyNeverSendsThroughAnAccountOutOfReach(t *testing.T) {
	inReach := ReachChannel{ID: 1, AccountID: reachID(1)}
	cases := []struct {
		name    string
		reach   *Reach
		account *Compte
		ok      bool
	}{
		{"account in reach", scopedReach(), &Compte{Slug: "alpha"}, true},
		{"account out of reach, the default one included", scopedReach(), &Compte{Slug: "beta"}, false},
		{"a connector no account names", scopedReach(), nil, false},
		{"unscoped key", nil, nil, true},
	}
	for _, c := range cases {
		// a new mail has no conversation: the account alone decides; a conversation in reach changes nothing
		for _, conv := range []*ReachChannel{nil, &inReach} {
			err := WriteReach(c.reach, WriteTarget{Conversation: conv, Sends: true, Account: c.account})
			if (err == nil) != c.ok {
				t.Errorf("%s (conversation %v): %v", c.name, conv != nil, err)
			}
		}
	}
	if WriteReach(scopedReach(), WriteTarget{}) == nil {
		t.Error("a write that names neither a conversation nor an account decides nothing: refused")
	}
}

func TestScopedKeyCannotTellOutOfReachFromMissing(t *testing.T) {
	r := scopedReach()
	missing := WriteTargetFound(r, false)
	outOfReach := WriteReach(r, WriteTarget{Conversation: &ReachChannel{ID: 3, AccountID: reachID(2)}})
	account := WriteReach(r, WriteTarget{Sends: true, Account: &Compte{Slug: "beta"}})
	for _, err := range []error{missing, outOfReach, account} {
		var app *AppError
		if !errors.As(err, &app) || app.Code != CodeOutsideReach || app.Exit() != 7 || app.Reason != missing.Error() {
			t.Errorf("refusal: %#v", err)
		}
	}
	if !strings.Contains(missing.Error(), "alpha") || strings.Contains(missing.Error(), "beta") {
		t.Errorf("the fix names the reach and nothing else: %s", missing.Error())
	}
	if WriteTargetFound(r, true) != nil || WriteTargetFound(nil, false) != nil {
		t.Error("a found target, or an unscoped key, is not refused here")
	}
}

func TestScopedKeyCapRefusalGivesNoNumber(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	refusals := EvaluateAutoSendCaps(AutoSendCaps{Hourly: 2, Daily: 3},
		[]string{"2026-01-02T11:30:00Z", "2026-01-02T11:40:00Z", "2026-01-02T11:50:00Z"}, now, time.UTC, tr)
	scoped := ScopedCapRefusals(refusals, tr)
	if len(scoped) != len(refusals) || len(scoped) != 2 {
		t.Fatalf("the cap still refuses: %d of %d", len(scoped), len(refusals))
	}
	for _, r := range scoped {
		if r.Code != CodeAutoSendCapReached || strings.ContainsAny(r.Reason, "0123456789") {
			t.Errorf("refusal: %+v", r)
		}
	}
}

func TestScopedKeyApprovalSaysOnlyAcceptedOrRefused(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	now := "2026-01-02T12:00:00Z"
	owner := NotesMessage{ChannelType: ChannelNotes, FromOwner: true, Text: "yes, send it",
		ReceivedAt: "2026-01-02T11:00:00Z"}
	if check, err := VerifyScopedApproval(&owner, false, now, tr); err != nil || check.Quote == "" {
		t.Fatalf("an owner's fresh unused message is accepted: %v", err)
	}
	notOwner, elsewhere, byApp, old := owner, owner, owner, owner
	notOwner.FromOwner = false
	elsewhere.ChannelType = ChannelTypeGroupChat
	byApp.SentByApplication = true
	old.ReceivedAt = "2025-12-01T11:00:00Z"
	_, missing := VerifyScopedApproval(nil, false, now, tr)
	if missing == nil {
		t.Fatal("a missing message is refused")
	}
	for name, c := range map[string]struct {
		msg  *NotesMessage
		used bool
	}{"not the owner's": {&notOwner, false}, "another conversation": {&elsewhere, false},
		"sent by the application": {&byApp, false}, "too old": {&old, false}, "already used": {&owner, true}} {
		check, err := VerifyScopedApproval(c.msg, c.used, now, tr)
		if err == nil || check.Quote != "" || !reflect.DeepEqual(err, missing) {
			t.Errorf("%s: %v", name, err)
		}
		if err != nil && strings.Contains(err.Error(), owner.Text) {
			t.Errorf("%s: the message is shown", name)
		}
	}
}

func TestMailUncertainRefusalCitesNoHiddenDelivery(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	if r := MailUncertainRefusal(0, tr); strings.ContainsAny(r.Reason, "0123456789#") {
		t.Errorf("a delivery out of reach is not named: %s", r.Reason)
	}
}
