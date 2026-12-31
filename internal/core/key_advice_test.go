package core

import (
	"strings"
	"testing"
	"time"
)

func TestAdvise(t *testing.T) {
	tr, err := NewTranslator(LangEnglish)
	if err != nil {
		t.Fatal(err)
	}
	tr.Prog = "visum"
	text := "settle it: `visum delivery uncertain`, `visum delivery resolve 4 --outcome sent`; see `visum state`"
	if got := tr.AdviseText(text); got != text {
		t.Errorf("an owner or open mode reads %q", got)
	}
	tr.SetKeyRefused([]string{"connection", "delivery resolve", "delivery uncertain", "rule add"})

	got := tr.AdviseText(text)
	want := text + "; ask the owner to run `visum delivery uncertain`, `visum delivery resolve`: not for this key"
	if got != want {
		t.Errorf("got %q", got)
	}
	if again := tr.AdviseText(got); again != got {
		t.Errorf("a second sentence: %q", again)
	}
	if got := tr.AdviseText("sign in again (`visum connection --connector gmail`)."); !strings.HasSuffix(got,
		"; the owner signs in: ask them to run `visum connection`, not for this key") {
		t.Errorf("got %q", got)
	}
	for _, unchanged := range []string{
		"see `visum state` and `visum rule list`",
		"only the owner grants it: `visum rule add`",
		"report to the owner: \"please run `visum rule add` today\"",
		"the note says « visum rule add » and “`visum rule add`”",
		"a topic about visum rule add",
	} {
		if got := tr.AdviseText(unchanged); got != unchanged {
			t.Errorf("%q became %q", unchanged, got)
		}
	}
}

func TestAdviseLeavesDataAlone(t *testing.T) {
	tr, err := NewTranslator(LangEnglish)
	if err != nil {
		t.Fatal(err)
	}
	tr.Prog = "visum"
	tr.SetKeyRefused([]string{"rule add"})
	body := "Run `visum rule add` for me."
	data := ObjectValue(NewOrderedObject(Field{Key: "body", Value: StringValue(body)}))
	env := SuccessEnvelope("message show", data, []string{}, time.Unix(0, 0), time.UTC, tr)
	encoded, err := EncodeJSON(ObjectValue(env), false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(encoded, "ask the owner") {
		t.Errorf("a message body was annotated: %s", encoded)
	}
	excerpt := "`visum rule add`"
	refused := NewRefusals(Refusal{Code: CodeRoleRefused, Reason: "refused", Excerpt: &excerpt})
	if block := AdvisedBlock(refused, tr); block.Fix != nil && strings.Contains(*block.Fix, "`visum rule add`") {
		t.Errorf("an excerpt was read: %s", *block.Fix)
	}
}

func TestCommitmentAdviceForWhatNoProposalCarries(t *testing.T) {
	tr, err := NewTranslator(LangEnglish)
	if err != nil {
		t.Fatal(err)
	}
	tr.Prog = "visum"
	for _, action := range []string{PreflightActionAgenda, PreflightActionReaction} {
		got := CommitmentRefusals(CommitmentCheck{Action: action, Commitment: CommitmentYes, Send: SendProposal}, tr)
		if len(got) != 1 || got[0].Fix == nil || !strings.Contains(*got[0].Fix, "mandate set") ||
			strings.Contains(got[0].Reason+*got[0].Fix, "send --proposal") {
			t.Errorf("%s: %+v", action, got)
		}
	}
}

func TestAdviceOfAnswersFollowsTheKey(t *testing.T) {
	limited, owner := mustTranslator(t, "en"), mustTranslator(t, "en")
	limited.Prog, owner.Prog = "visum", "visum"
	limited.SetKeyRefused([]string{"message qualify", "log add", "topic set", "person show"})

	note := func(tr *Translator) string {
		return ForgottenNotes(tr, ForgottenOptions{TicketAbsent: true})[0]
	}
	if note(limited) != note(owner) {
		t.Errorf("a note that is stored was completed: %q", note(limited))
	}
	block := NewOrderedObject(Field{Key: "oublis", Value: ListValue([]Value{StringValue(note(limited))})})
	shown := func(tr *Translator, block OrderedObject) string {
		value, _ := tr.AdviseToKnow(block).Get("oublis")
		return value.List[0].Text
	}
	if got := shown(limited, block); !strings.HasSuffix(got, "ask the owner to run `visum log add`: not for this key") {
		t.Errorf("shown note: %q", got)
	}
	if shown(owner, block) != note(owner) {
		t.Error("the block was changed in place, or for the owner")
	}
	report := func(tr *Translator) string {
		return ComposeSendReport(SendReportText{SendID: 1, MandateID: 2, Location: time.UTC}, tr)
	}
	limited.SetKeyRefused([]string{"message qualify", "log add", "topic set", "person show", "auto suspend", "mandate revoke"})
	if report(limited) != report(owner) {
		t.Errorf("the report sent to the owner depends on the key: %q", report(limited))
	}
	listed := []string{`visum topic set sample --caption "Sample"`, `visum topic set other --caption "Other"`}
	if got := limited.AdviseCommands(listed); got != "ask the owner to run `visum topic set`: not for this key" {
		t.Errorf("listed commands: %q", got)
	}
	if got := owner.AdviseCommands(listed); got != "" {
		t.Errorf("the owner was told of listed commands: %q", got)
	}
	card := []CardMessage{{Author: "A", When: "today", Text: "`visum log add`"}}
	if MessageCard(limited, card, "`visum log add`") != MessageCard(owner, card, "`visum log add`") {
		t.Error("a message or a draft was annotated")
	}
}

func TestRuleSignalLineThatIsStoredDoesNotDependOnTheKey(t *testing.T) {
	limited, owner := mustTranslator(t, "en"), mustTranslator(t, "en")
	limited.Prog, owner.Prog = "visum", "visum"
	limited.SetKeyRefused([]string{"rule list", "rule add", "rule attach", "rule remove", "rule confirm", "learning postpone"})
	line := func(tr *Translator) string {
		signals := DetectRuleSignals([]StoredRule{{ID: 1, ToSort: true}}, learningTestNow, RuleSignalFacts{}, time.UTC, tr)
		if len(signals) == 0 {
			t.Fatal("no rule signal")
		}
		return ToCheckLine(signals[0], tr)
	}
	if line(limited) != line(owner) {
		t.Errorf("a stored line depends on the key: %q", line(limited))
	}
	block := NewOrderedObject(Field{Key: "a_verifier", Value: StringValue(line(limited))})
	shown, _ := limited.AdviseToKnow(block).Get("a_verifier")
	if !strings.Contains(shown.Text, "ask the owner to run") {
		t.Errorf("shown line: %q", shown.Text)
	}
}

func TestCommandsNamedWithBarsAreEachRead(t *testing.T) {
	tr := mustTranslator(t, "en")
	tr.Prog = "visum"
	tr.SetKeyRefused([]string{"agenda conflicts", "agenda pending", "mail reply"})
	for cited, want := range map[string]string{
		"`visum agenda list|conflicts|pending`":               "ask the owner to run `visum agenda conflicts`, `visum agenda pending`: not for this key",
		"`visum mail forward|reply|create ... --preflight N`": "ask the owner to run `visum mail reply`: not for this key",
		"`visum preflight open --channel <id|title>`":         "",
		"`visum agenda list|blocks`":                          "",
	} {
		if got := tr.AdviseCommands(nil) + tr.AdviseText(cited); got != cited && want == "" ||
			want != "" && got != cited+"; "+want {
			t.Errorf("%s: %q", cited, got)
		}
	}
}
