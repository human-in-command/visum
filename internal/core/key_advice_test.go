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
