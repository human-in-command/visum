package core

import (
	"strings"
	"testing"
)

const preflightNow = "2026-10-16T10:00:00Z"

// confirmedSeal is the seal of the text every pre-flight of these tests confirms.
var confirmedSeal = SealText("Good evening")

// confirmedPreflight is a pre-flight every check lets go with allowedUse.
func confirmedPreflight(change func(*SealedPreflight)) *SealedPreflight {
	p := &SealedPreflight{ID: 12, State: PreflightStateConfirmed, ExpiresAt: "2026-10-16T10:20:00Z", Action: PreflightActionMessage,
		ChannelID: 5, SpaceID: ptr(int64(1)), AccountID: ptr(int64(1)), MessageID: ptr(int64(40)), Commitment: CommitmentNo, TextSeal: confirmedSeal,
		Recipients: []PreflightRecipient{{PersonID: ptr(int64(2)), Name: "Ida"}, {Name: "someone"}}}
	if change != nil {
		change(p)
	}
	return p
}

// allowedUse is the write that confirmedPreflight was confirmed for.
func allowedUse(change func(*PreflightUse)) PreflightUse {
	u := PreflightUse{Action: PreflightActionMessage, ChannelID: 5, SpaceID: ptr(int64(1)), AccountID: ptr(int64(1)), MessageID: ptr(int64(40)),
		TextSeal: confirmedSeal, RecipientIDs: []int64{2, 1}, OwnerIDs: []int64{1}, Now: preflightNow}
	if change != nil {
		change(&u)
	}
	return u
}

func TestEvaluatePreflightUse(t *testing.T) {
	members, seal := []string{"a@example.com", "b@example.com"}, SealMembers([]string{"a@example.com", "b@example.com"})
	group := func(p *SealedPreflight) { p.Members, p.MemberSeal = members, seal }
	id := func(n int64) *int64 { return &n }
	for _, c := range []struct {
		name      string
		preflight func(*SealedPreflight)
		use       func(*PreflightUse)
		want      []string
	}{
		// What goes.
		{"confirmed, as declared", nil, nil, nil},
		{"last second", nil, func(u *PreflightUse) { u.Now = "2026-10-16T10:19:59Z" }, nil},
		{"the source names nobody", nil, func(u *PreflightUse) { u.RecipientIDs = nil }, nil},
		{"only the owner is named", nil, func(u *PreflightUse) { u.RecipientIDs = []int64{1} }, nil},
		{"the same person twice", nil, func(u *PreflightUse) { u.RecipientIDs = []int64{2, 2} }, nil},
		{"opened for no message", func(p *SealedPreflight) { p.MessageID = nil }, nil, nil},
		{"opened before spaces and accounts", func(p *SealedPreflight) { p.SpaceID, p.AccountID = nil, nil }, nil, nil},
		{"confirmed members", group, func(u *PreflightUse) { u.MemberSeal = SealMembers([]string{"B@example.com", "a@example.com"}) }, nil},
		{"committing, under a mandate", func(p *SealedPreflight) { p.Commitment = CommitmentYes }, func(u *PreflightUse) { u.CommitmentMandate = true }, nil},
		{"committing, on the owner's agreement", func(p *SealedPreflight) { p.Commitment = CommitmentYes }, func(u *PreflightUse) { u.Agreement = OwnerAgreement{Checked: true} }, nil},

		// The state.
		{"ends now", nil, func(u *PreflightUse) { u.Now = "2026-10-16T10:20:00Z" }, []string{CodePreflightExpired}},
		{"over", nil, func(u *PreflightUse) { u.Now = "2026-10-17T10:00:00Z" }, []string{CodePreflightExpired}},
		{"stored as expired", func(p *SealedPreflight) { p.State = PreflightStateExpired }, nil, []string{CodePreflightExpired}},
		{"end that does not read", func(p *SealedPreflight) { p.ExpiresAt = "soon" }, nil, []string{CodePreflightExpired}},
		{"no end", func(p *SealedPreflight) { p.ExpiresAt = "" }, nil, []string{CodePreflightExpired}},
		{"no current instant", nil, func(u *PreflightUse) { u.Now = "" }, []string{CodePreflightExpired}},
		{"end in another zone, over", func(p *SealedPreflight) { p.ExpiresAt = "2026-10-16T11:50:00+02:00" }, nil, []string{CodePreflightExpired}},
		{"opened", func(p *SealedPreflight) { p.State, p.TextSeal = PreflightStateOpen, "" }, nil, []string{CodePreflightNotConfirmed}},
		{"cancelled", func(p *SealedPreflight) { p.State = PreflightStateCancelled }, nil, []string{CodePreflightNotConfirmed}},
		{"state nobody knows", func(p *SealedPreflight) { p.State = "CONFIRME" }, nil, []string{CodePreflightNotConfirmed}},
		{"no state", func(p *SealedPreflight) { p.State = "" }, nil, []string{CodePreflightNotConfirmed}},
		{"used", func(p *SealedPreflight) { p.State, p.SendID = PreflightStateConsumed, id(9) }, nil, []string{CodePreflightAlreadyUsed}},
		{"used, send not known", func(p *SealedPreflight) { p.State = PreflightStateConsumed }, nil, []string{CodePreflightAlreadyUsed}},
		{"confirmed but tied to a send", func(p *SealedPreflight) { p.SendID = id(9) }, nil, []string{CodePreflightAlreadyUsed}},
		{"opened, over", func(p *SealedPreflight) { p.State = PreflightStateOpen }, func(u *PreflightUse) { u.Now = "2026-10-17T10:00:00Z" }, []string{CodePreflightExpired}},

		// The target.
		{"another action", nil, func(u *PreflightUse) { u.Action = PreflightActionMail }, []string{CodePreflightActionDifferent}},
		{"action nobody knows, on both sides", func(p *SealedPreflight) { p.Action = "call" }, func(u *PreflightUse) { u.Action = "call" }, []string{CodePreflightActionDifferent}},
		{"another channel", nil, func(u *PreflightUse) { u.ChannelID = 6 }, []string{CodePreflightChannelDifferent}},
		{"no channel, on both sides", func(p *SealedPreflight) { p.ChannelID = 0 }, func(u *PreflightUse) { u.ChannelID = 0 }, []string{CodePreflightChannelDifferent}},
		{"another space", nil, func(u *PreflightUse) { u.SpaceID = id(2) }, []string{CodePreflightSpaceDifferent}},
		{"space not said", nil, func(u *PreflightUse) { u.SpaceID = nil }, []string{CodePreflightSpaceDifferent}},
		{"another account", nil, func(u *PreflightUse) { u.AccountID = id(3) }, []string{CodePreflightAccountDifferent}},
		{"account not said", nil, func(u *PreflightUse) { u.AccountID = nil }, []string{CodePreflightAccountDifferent}},
		{"another event", func(p *SealedPreflight) { p.EventID = id(4) }, func(u *PreflightUse) { u.EventID = id(5) }, []string{CodePreflightEventDifferent}},
		{"event not said", func(p *SealedPreflight) { p.EventID = id(4) }, nil, []string{CodePreflightEventDifferent}},
		{"event not declared", nil, func(u *PreflightUse) { u.EventID = id(4) }, []string{CodePreflightEventDifferent}},
		{"another message", nil, func(u *PreflightUse) { u.MessageID = id(41) }, []string{CodePreflightMessageDifferent}},
		{"message not said", nil, func(u *PreflightUse) { u.MessageID = nil }, []string{CodePreflightMessageDifferent}},

		// The recipients.
		{"one more", nil, func(u *PreflightUse) { u.RecipientIDs = []int64{3, 2, 1} }, []string{CodePreflightRecipientsDifferent}},
		{"one fewer", func(p *SealedPreflight) { p.Recipients = append(p.Recipients, PreflightRecipient{PersonID: id(3)}) }, nil, []string{CodePreflightRecipientsDifferent}},
		{"somebody else", nil, func(u *PreflightUse) { u.RecipientIDs = []int64{3} }, []string{CodePreflightRecipientsDifferent}},
		{"nobody declared", func(p *SealedPreflight) { p.Recipients = nil }, nil, []string{CodePreflightRecipientsDifferent}},

		// The text.
		{"another text", nil, func(u *PreflightUse) { u.TextSeal = SealText("Good evening!") }, []string{CodePreflightTextDifferent}},
		{"text not said", nil, func(u *PreflightUse) { u.TextSeal = "" }, []string{CodePreflightTextDifferent}},
		{"confirmed without a seal", func(p *SealedPreflight) { p.TextSeal = "" }, nil, []string{CodePreflightTextDifferent}},
		{"no seal on either side", func(p *SealedPreflight) { p.TextSeal = "" }, func(u *PreflightUse) { u.TextSeal = "" }, []string{CodePreflightTextDifferent}},
		{"seals that are no seal", func(p *SealedPreflight) { p.TextSeal = "x" }, func(u *PreflightUse) { u.TextSeal = "x" }, []string{CodePreflightTextDifferent}},
		{"over, with another text", nil, func(u *PreflightUse) { u.Now, u.TextSeal = "2026-10-17T10:00:00Z", SealText("no") }, []string{CodePreflightExpired, CodePreflightTextDifferent}},

		// The members.
		{"somebody joined", group, func(u *PreflightUse) { u.MemberSeal = SealMembers(append([]string{"c@example.com"}, members...)) }, []string{CodePreflightMembersDifferent}},
		{"members not read", group, nil, []string{CodePreflightMembersDifferent}},
		{"seal that is not the one of the members", func(p *SealedPreflight) { p.Members, p.MemberSeal = members, SealMembers([]string{"x"}) },
			func(u *PreflightUse) { u.MemberSeal = SealMembers([]string{"x"}) }, []string{CodePreflightMembersDifferent}},

		// The commitment.
		{"committing, no mandate", func(p *SealedPreflight) { p.Commitment = CommitmentYes }, nil, []string{CodeCommitmentWithoutMandate}},
		{"commitment not declared", func(p *SealedPreflight) { p.Commitment = "" }, nil, []string{CodeCommitmentWithoutMandate}},
		{"committing, agreement with a gap", func(p *SealedPreflight) { p.Commitment = CommitmentYes },
			func(u *PreflightUse) { u.Agreement = OwnerAgreement{Checked: true, Gaps: []string{AgreementGapText}} }, []string{CodeCommitmentWithoutMandate}},

		// Every refusal is told, in order.
		{"everything at once", func(p *SealedPreflight) {
			p.State, p.SendID, p.Commitment, p.EventID = PreflightStateConsumed, id(9), CommitmentYes, id(4)
		},
			func(u *PreflightUse) {
				*u = PreflightUse{Action: PreflightActionMail, ChannelID: 6, RecipientIDs: []int64{3}, Now: preflightNow}
			}, []string{CodePreflightAlreadyUsed, CodePreflightActionDifferent, CodePreflightChannelDifferent, CodePreflightSpaceDifferent,
				CodePreflightAccountDifferent, CodePreflightEventDifferent, CodePreflightMessageDifferent, CodePreflightRecipientsDifferent,
				CodePreflightTextDifferent, CodeCommitmentWithoutMandate}},
	} {
		for _, lang := range []string{"en", "fr"} {
			checkRefusals(t, lang+", "+c.name, EvaluatePreflightUse(confirmedPreflight(c.preflight), allowedUse(c.use), mustTranslator(t, lang)), c.want...)
		}
	}
}

// TestEmptyPreflightUse checks that nothing filled in authorizes nothing.
func TestEmptyPreflightUse(t *testing.T) {
	tr := mustTranslator(t, "en")
	checkRefusals(t, "no pre-flight", EvaluatePreflightUse(nil, allowedUse(nil), tr), CodePreflightMissing)
	if got := EvaluatePreflightUse(&SealedPreflight{}, PreflightUse{}, tr); len(got) == 0 {
		t.Error("an empty pre-flight authorizes an empty write")
	}
	if got := EvaluatePreflightUse(confirmedPreflight(nil), PreflightUse{}, tr); len(got) == 0 {
		t.Error("a confirmed pre-flight authorizes an empty write")
	}
}

// TestPreflightUseReasons holds the sentences Python writes for the same refusals.
func TestPreflightUseReasons(t *testing.T) {
	tr := mustTranslator(t, "en")
	for _, c := range []struct {
		name      string
		preflight func(*SealedPreflight)
		use       func(*PreflightUse)
		want      string
	}{
		{"recipients", nil, func(u *PreflightUse) { u.RecipientIDs = []int64{3, 2, 1} }, "declared recipients [2], actual recipients [2, 3]"},
		{"nobody declared", func(p *SealedPreflight) { p.Recipients = nil }, nil, "declared recipients (none), actual recipients [2]"},
		{"used", func(p *SealedPreflight) { p.SendID = ptr(int64(9)) }, nil, "pre-flight already consumed (send #9): each pre-flight token is single-use"},
		{"event not said", func(p *SealedPreflight) { p.EventID = ptr(int64(4)) }, nil, "pre-flight opened for event #4, write targets event #None"},
		{"event not declared", nil, func(u *PreflightUse) { u.EventID = ptr(int64(4)) }, "pre-flight opened for event #None, write targets event #4"},
		{"space", nil, func(u *PreflightUse) { u.SpaceID = ptr(int64(2)) }, "pre-flight opened for space #1, not #2"},
		{"account", nil, func(u *PreflightUse) { u.AccountID = ptr(int64(3)) }, "pre-flight opened for account #1, not #3"},
		{"action", nil, func(u *PreflightUse) { u.Action = PreflightActionMail }, "pre-flight action is message, send action is mail"},
		{"channel", nil, func(u *PreflightUse) { u.ChannelID = 6 }, "pre-flight opened for channel #5, send targets channel #6"},
		{"message", nil, func(u *PreflightUse) { u.MessageID = ptr(int64(41)) }, "pre-flight opened for message #40, send targets message #41"},
	} {
		got := EvaluatePreflightUse(confirmedPreflight(c.preflight), allowedUse(c.use), tr)
		if len(got) != 1 || got[0].Reason != c.want || got[0].Rule != "pre-flight" {
			t.Errorf("%s: %+v, want %q", c.name, got, c.want)
		}
	}
}

func TestCommitmentRefusals(t *testing.T) {
	tr := mustTranslator(t, "en")
	gap := func(gaps ...string) OwnerAgreement { return OwnerAgreement{Checked: true, Gaps: gaps} }
	for _, c := range []struct {
		name  string
		check CommitmentCheck
		want  []string
	}{
		{"no commitment", CommitmentCheck{Commitment: CommitmentNo}, nil},
		{"no commitment, mode never", CommitmentCheck{Commitment: CommitmentNo, Send: SendNever}, nil},
		{"mandate", CommitmentCheck{Commitment: CommitmentYes, Mandate: true}, nil},
		{"agreement", CommitmentCheck{Commitment: CommitmentYes, Agreement: gap()}, nil},
		{"nothing", CommitmentCheck{Commitment: CommitmentYes}, []string{CodeCommitmentWithoutMandate}},
		{"agreement nobody looked for", CommitmentCheck{Commitment: CommitmentYes, Agreement: OwnerAgreement{}}, []string{CodeCommitmentWithoutMandate}},
		{"mode never, under a mandate", CommitmentCheck{Commitment: CommitmentYes, Mandate: true, Send: SendNever}, []string{CodeCommitmentWithoutMandate}},
		{"mode never, with an agreement", CommitmentCheck{Commitment: CommitmentYes, Agreement: gap(), Send: SendNever}, []string{CodeCommitmentWithoutMandate}},
		{"not declared", CommitmentCheck{}, []string{CodeCommitmentWithoutMandate}},
		{"declared in English", CommitmentCheck{Commitment: "no"}, []string{CodeCommitmentWithoutMandate}},
	} {
		checkRefusals(t, c.name, CommitmentRefusals(c.check, tr), c.want...)
	}
	for _, c := range []struct {
		name, operation, want string
		gaps                  []string
	}{
		{"message", "", "What is missing: no proposal they agreed to, with an accepted approval; the text is not the one they agreed to; nothing confirms who is in this group.",
			[]string{AgreementGapApproval, AgreementGapText, AgreementGapMembers}},
		{"new mail", MailCreate, "What is missing: the owner's approval (`--approval`, accepted).", []string{AgreementGapApproval}},
		{"reply", MailReply, "What is missing: no proposal they agreed to, with an accepted approval; the recipients are not the ones they agreed to; an image or a file was added, which the proposal does not show.",
			[]string{AgreementGapApproval, AgreementGapRecipients, AgreementGapAdditions}},
	} {
		got := CommitmentRefusals(CommitmentCheck{Commitment: CommitmentYes, Agreement: gap(c.gaps...), MailOperation: c.operation}, tr)
		if len(got) != 1 || !strings.HasSuffix(got[0].Reason, c.want) {
			t.Errorf("%s: %+v, want a reason that ends with %q", c.name, got, c.want)
		}
	}
	if got := CommitmentRefusals(CommitmentCheck{Send: SendNever}, tr); len(got) != 1 || got[0].Fix == nil || *got[0].Fix == "" {
		t.Errorf("mode never: no way out is told: %+v", got)
	}
}
