// Pure tests of the guardrails proper to a send: each refuses on its own, in Python's order, with Python's shape.
package core

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// TestSendCodesAreGuardrails checks that each code a send adds is a public code of the catalogue that exits 3.
func TestSendCodesAreGuardrails(t *testing.T) {
	for _, code := range []string{CodeForcedMark, CodeMailMark, CodeManualMark, CodeMessageAlreadySent} {
		entry, known := Lookup(code)
		if !known || entry.Public != code {
			t.Errorf("%q is no public code of the catalogue", code)
		}
		if exit := ExitCode(code); exit != 3 {
			t.Errorf("%q exits %d, want 3", code, exit)
		}
	}
}

func TestSendTargetKind(t *testing.T) {
	for _, c := range []struct {
		channel string
		guarded bool
		want    string
	}{
		{ChannelMail, false, TargetMail}, {ChannelMail, true, TargetMail},
		{ChannelTypeChat1a1, false, TargetChat}, {ChannelTypeChat1a1, true, TargetGroup},
		{ChannelNotes, false, TargetChat}, {ChannelTypeGroupChat, false, TargetGroup},
		{ChannelAgenda, false, ""}, {"canal_equipe", false, ""}, //nolint:misspell // channel type shared with Python
	} {
		if got := SendTargetKind(c.channel, c.guarded); got != c.want {
			t.Errorf("SendTargetKind(%q, %v) = %q, want %q", c.channel, c.guarded, got, c.want)
		}
	}
}

// TestSendModeWaitsForTheOwnerOnAnotherTopic is the mode guard of a send: an automatic line on a topic waits for the
// owner when the pre-flight declares no topic or another one, never when it declares the same or when none was given.
func TestSendModeWaitsForTheOwnerOnAnotherTopic(t *testing.T) {
	tr := mustTranslator(t, "en")
	topic := int64(7)
	other := int64(8)
	auto := SendMode{Send: SendAuto, Mark: MarkMarquee, TopicID: &topic}
	msg := MessageForAuto{ID: 42, Status: "nouveau"}
	for _, c := range []struct {
		name     string
		declared SendDeclaredTopic
		want     string
	}{
		{"no pre-flight", SendDeclaredTopic{}, SendAuto},
		{"the same topic", SendDeclaredTopic{Present: true, ID: &topic}, SendAuto},
		{"no topic declared", SendDeclaredTopic{Present: true}, SendProposal},
		{"another topic", SendDeclaredTopic{Present: true, ID: &other}, SendProposal},
	} {
		if got := SendMessageMode(auto, ChannelTypeChat1a1, msg, false, nil, c.declared, tr).Send; got != c.want {
			t.Errorf("%s: mode %q, want %q", c.name, got, c.want)
		}
	}
	if got := SendMessageMode(auto, ChannelNotes, msg, false, nil, SendDeclaredTopic{Present: true}, tr).Send; got != SendAuto {
		t.Errorf("the notes chat never waits for a topic: mode %q", got)
	}
}

func TestLocalSendRefusals(t *testing.T) {
	tr := mustTranslator(t, "en")
	body := "<p>Hello</p>"
	base := LocalSendCheck{HTML: &body, Routed: true, System: "demo", ChannelType: ChannelTypeChat1a1, Mark: MarkMarquee,
		Text: "Hello"}
	for _, c := range []struct {
		name   string
		change func(*LocalSendCheck)
		want   []string
	}{
		{"nothing to say", nil, nil},
		{"no connector sends", func(l *LocalSendCheck) { l.Routed = false }, []string{CodeUnsupportedChannel}},
		{"a channel nothing is sent to", func(l *LocalSendCheck) { l.ChannelType = ChannelAgenda }, []string{CodeUnsupportedChannel}},
		{"a mark written by hand", func(l *LocalSendCheck) {
			l.Mark, l.Text = "ninja", "  "+DefaultMarkText+" hello"
		}, []string{CodeManualMark}},
		{"the mark written by hand, marked anyway", func(l *LocalSendCheck) { l.Text = DefaultMarkText + " hello" }, nil},
		{"sending closed", func(l *LocalSendCheck) { l.Closed = "closed" }, []string{CodeUnsupportedChannel}},
		{"plain text over the limit", func(l *LocalSendCheck) {
			l.HTML, l.Plain, l.Limit, l.MarkedText = nil, true, 3, "Hello"
		}, []string{CodeMessageTooLong}},
		{"all at once, in order", func(l *LocalSendCheck) {
			l.Routed, l.ChannelType, l.Mark, l.Text, l.Closed = false, ChannelAgenda, "ninja", DefaultMarkText, "closed"
		}, []string{CodeUnsupportedChannel, CodeUnsupportedChannel, CodeManualMark, CodeUnsupportedChannel}},
	} {
		check := base
		if c.change != nil {
			c.change(&check)
		}
		got := LocalSendRefusals(check, tr)
		if codes := refusalCodes(got); !reflect.DeepEqual(codes, append([]string{}, c.want...)) {
			t.Errorf("%s: %v, want %v", c.name, codes, c.want)
		}
	}
	closed := LocalSendRefusals(LocalSendCheck{Routed: true, ChannelType: ChannelTypeChat1a1, Mark: MarkMarquee,
		Closed: "closed"}, tr)
	if len(closed) != 1 || !closed[0].RuleFirst || closed[0].Rule != "connecteur" { //nolint:misspell // rule name shared with Python
		t.Errorf("a closed connector puts its rule first: %+v", closed)
	}
}

func TestSendClosedReason(t *testing.T) {
	tr := mustTranslator(t, "en")
	if got := SendClosedReason("whatsapp", false, tr); got != "" {
		t.Errorf("open sending is no refusal: %q", got)
	}
	if got := SendClosedReason("demo", true, tr); got != "" {
		t.Errorf("a connector that says nothing of it is no refusal: %q", got)
	}
	if got := SendClosedReason("whatsapp", true, tr); got == "" || strings.Contains(got, "{prog}") {
		t.Errorf("closed sending is told, program named: %q", got)
	}
}

// TestMarkOverride is the mark guard: a mail has no mark, ninja is imposed by the code in the notes chat and in a guarded
// channel, marked is free, and ninja elsewhere waits for the owner's approval.
func TestMarkOverride(t *testing.T) {
	tr := mustTranslator(t, "en")
	for _, c := range []struct {
		name     string
		override MarkOverride
		mark     string
		want     []string
		approval bool
	}{
		{"none asked", MarkOverride{Default: MarkMarquee, ChannelType: ChannelTypeChat1a1}, "", nil, false},
		{"the matrix mark", MarkOverride{Chosen: "ninja", Default: "ninja", ChannelType: ChannelTypeChat1a1}, "", nil, false},
		{"a mail", MarkOverride{Chosen: "ninja", Default: MarkMarquee, ChannelType: ChannelMail}, "ninja",
			[]string{CodeMailMark}, false},
		{"to marked", MarkOverride{Chosen: MarkMarquee, Default: "ninja", ChannelType: ChannelTypeChat1a1}, MarkMarquee, nil, false},
		{"ninja in the notes chat", MarkOverride{Chosen: "ninja", Default: MarkMarquee, ChannelType: ChannelNotes}, "ninja",
			[]string{CodeForcedMark}, false},
		{"ninja in a guarded channel", MarkOverride{Chosen: "ninja", Default: MarkMarquee, ChannelType: ChannelTypeGroupChat,
			GuardTypes: []string{"terme_interdit"}}, "ninja", []string{CodeForcedMark}, false}, //nolint:misspell // stored guard type
		{"ninja elsewhere", MarkOverride{Chosen: "ninja", Default: MarkMarquee, ChannelType: ChannelTypeChat1a1}, "ninja", nil, true},
	} {
		out := DecideMarkOverride(c.override, tr)
		if out.Mark != c.mark || out.NeedsApproval != c.approval ||
			!reflect.DeepEqual(refusalCodes(out.Refusals), append([]string{}, c.want...)) {
			t.Errorf("%s: %+v", c.name, out)
		}
		for _, r := range out.Refusals {
			if !r.RuleFirst {
				t.Errorf("%s: the rule of %q comes first in Python", c.name, r.Code)
			}
		}
	}
}

// TestMarkOverrideWithoutApproval is the approval guard of a switch to ninja: no approval is a refusal, its reason
// prefixed with the override.
func TestMarkOverrideWithoutApproval(t *testing.T) {
	tr := mustTranslator(t, "en")
	_, err := PlanApproval(ApprovalVerifyNotes, "", nil, tr)
	var refused *RefusalsError
	if !errors.As(err, &refused) || len(refused.Refusals) == 0 {
		t.Fatalf("an absent approval is refused: %v", err)
	}
	prefix := tr.T("msg.services_envoi.override_to_ninja_prefix")
	got := OverrideApprovalRefusals(refused.Refusals, tr)
	if got[0].Code != CodeApprovalMissing || !strings.HasPrefix(got[0].Reason, prefix) {
		t.Errorf("the missing approval behind the override: %+v", got[0])
	}
	if strings.HasPrefix(refused.Refusals[0].Reason, prefix) {
		t.Error("the refusals given are left as they are")
	}
}

// TestSendProposalRefusals is the single-send guard: a proposal already sent or refused by the owner, and a message
// already answered without a proposal, are refused whatever the mode.
func TestSendProposalRefusals(t *testing.T) {
	tr := mustTranslator(t, "en")
	answer := func(a string) *string { return &a }
	for _, c := range []struct {
		name  string
		check SendProposalCheck
		want  []string
	}{
		{"a decided proposal", SendProposalCheck{Proposal: ProposalDecision{Present: true, State: ProposalStateDecided}}, nil},
		{"already sent", SendProposalCheck{Proposal: ProposalDecision{Present: true, State: ProposalStateSent}},
			[]string{CodeProposalNotValidated}},
		{"refused by the owner", SendProposalCheck{Proposal: ProposalDecision{Present: true, State: ProposalStateDecided,
			Answer: answer("refuse")}}, []string{CodeProposalNotValidated}},
		{"dropped by the owner", SendProposalCheck{Proposal: ProposalDecision{Present: true, State: ProposalStateDecided,
			Answer: answer("sans_suite")}}, []string{CodeProposalNotValidated}}, //nolint:misspell // stored answer
		{"already refused once", SendProposalCheck{Proposal: ProposalDecision{Present: true, State: ProposalStateSent},
			AlreadyNotValidated: true}, nil},
		{"a message already answered", SendProposalCheck{MessageSent: true}, []string{CodeMessageAlreadySent}},
		{"a proposal on a message answered", SendProposalCheck{Proposal: ProposalDecision{Present: true,
			State: ProposalStateDecided}, MessageSent: true}, nil},
	} {
		if got := refusalCodes(SendProposalRefusals(c.check, tr)); !reflect.DeepEqual(got, append([]string{}, c.want...)) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestSendMembers(t *testing.T) {
	if !SendMembersRead(ChannelNotes, TargetChat) || !SendMembersRead(ChannelTypeGroupChat, TargetGroup) ||
		SendMembersRead(ChannelMail, TargetMail) {
		t.Error("a send reads the members of a chat and of a group, not of a mail")
	}
	if !OwnNotesChat(ChannelNotes, "48:notes") || OwnNotesChat(ChannelNotes, "48:notes:x") ||
		OwnNotesChat(ChannelTypeChat1a1, "48:notes") {
		t.Error("only the owner's notes chat stands for its members")
	}
	if got := ExpectedSendMembers(ChannelTypeGroupChat, nil, nil); got != nil {
		t.Errorf("a group nobody confirmed has no members expected: %v", got)
	}
	if got := ExpectedSendMembers(ChannelTypeGroupChat, nil, []string{"a@x"}); !reflect.DeepEqual(got, []string{"a@x"}) {
		t.Errorf("a group without a guard expects its confirmed members: %v", got)
	}
	if got := ExpectedSendMembers(ChannelTypeChat1a1, nil, []string{"a@x"}); got == nil || len(got) != 0 {
		t.Errorf("a chat without a guard expects nobody, and says so: %v", got)
	}
	if got := WithOwnerMail([]string{"a@x"}, "me@x"); !reflect.DeepEqual(got, []string{"a@x", "me@x"}) {
		t.Errorf("the owner is expected too: %v", got)
	}
	if got := WithOwnerMail(nil, "me@x"); got != nil {
		t.Errorf("nobody expected stays nobody: %v", got)
	}
}

// TestGuardsByAccount is the members guard by name: a name designates one account, else the guard stays as it is and
// the send is refused.
func TestGuardsByAccount(t *testing.T) {
	guard := "Ida " + noAddressMark
	if !AnyGuardByName([]string{"a@x", guard}) || AnyGuardByName([]string{"a@x"}) {
		t.Fatal("a guard by name is told from an address")
	}
	read := []SourcePerson{{Name: "Ida", AccountID: "acc-1"}, {Name: "Bo", Mail: "bo@x"}}
	if got := GuardsByAccount([]string{"a@x", guard}, read, nil); !reflect.DeepEqual(got, []string{"a@x", guard + " [acc-1]"}) {
		t.Errorf("the only member read under the name: %v", got)
	}
	known := []KnownMemberAccount{{Name: "Ida", Account: "acc-2"}}
	if got := GuardsByAccount([]string{guard}, read, known); !reflect.DeepEqual(got, []string{guard + " [acc-2]"}) {
		t.Errorf("the member noted in the conversation comes first: %v", got)
	}
	twice := append(read, SourcePerson{Name: "Ida", AccountID: "acc-3"})
	if got := GuardsByAccount([]string{guard}, twice, nil); !reflect.DeepEqual(got, []string{guard}) {
		t.Errorf("two accounts under one name leave the guard: %v", got)
	}
}

func TestHasSealedFiles(t *testing.T) {
	for stored, want := range map[string]bool{"": false, "null": false, "[]": false, `[{"nom":"a"}]`: true, "{": true,
		"{}": true} {
		if got := HasSealedFiles(stored); got != want {
			t.Errorf("HasSealedFiles(%q) = %v, want %v", stored, got, want)
		}
	}
}

func TestSendMovedBounds(t *testing.T) {
	if got := EarlierInstant("2026-10-16T10:00:00Z", "2026-10-16T09:00:00+00:00"); got != "2026-10-16T09:00:00+00:00" {
		t.Errorf("the earlier instant: %q", got)
	}
	if got := EarlierInstant("2026-10-16T10:00:00Z", "soon"); got != "2026-10-16T10:00:00Z" {
		t.Errorf("an instant that does not read leaves the first: %q", got)
	}
	created := "2026-10-16T08:00:00Z"
	if got := SendMovedSince(&created, "2026-10-16T09:00:00Z"); got != created {
		t.Errorf("a proposal made before the pre-flight: %q", got)
	}
	if got := SendMovedSince(nil, "2026-10-16T09:00:00Z"); got != "2026-10-16T09:00:00Z" {
		t.Errorf("no proposal: %q", got)
	}
}

// TestSendSummaryKeepsPythonsShape checks the key order of a dry run and of its refusals, internal codes included.
func TestSendSummaryKeepsPythonsShape(t *testing.T) {
	tr := mustTranslator(t, "en")
	refusal := Refusal{Code: CodeMessageAlreadySent, RuleFirst: true, Rule: "r", Reason: "why"}
	value := SendSummaryValue(SendSummary{Mode: SendMode{Send: SendProposal, Mark: MarkMarquee}, DefaultMark: MarkMarquee,
		Simulated: true, TargetKind: TargetChat, MarkedText: "t", Refusals: []Refusal{refusal}, Channel: "c"}, tr)
	keys := value.Object.Keys()
	want := []string{"marque_calculee", "autorise", "simule", "mode", "voie", "marque", "marque_defaut", //nolint:misspell // internal keys
		"marque_surchargee", "type_cible", "texte_final", "html_teams", "refus", "explication_mode", "canal", "preflight"} //nolint:misspell // internal keys
	if !reflect.DeepEqual(keys, want) {
		t.Errorf("keys %v, want %v", keys, want)
	}
	refusals, _ := value.Object.Get("refus") //nolint:misspell // internal key
	first := refusals.List[0].Object
	code, _ := first.Get("code")
	if code.Text != "message_deja_envoye" || !reflect.DeepEqual(first.Keys(), []string{"code", "regle", "raison"}) { //nolint:misspell // internal keys
		t.Errorf("a refusal in data: %v %v", code.Text, first.Keys())
	}
	allowed, _ := value.Object.Get("autorise") //nolint:misspell // internal key
	if allowed.Bool {
		t.Error("a refused send is not allowed")
	}
	preflight, _ := value.Object.Get("preflight")
	if preflight.Text == "" || strings.Contains(preflight.Text, "{prog}") {
		t.Errorf("an absent pre-flight is told, program named: %q", preflight.Text)
	}
}
