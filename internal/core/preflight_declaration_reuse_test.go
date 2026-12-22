package core

import (
	"errors"
	"testing"
)

func TestBindProposal(t *testing.T) {
	tr := mustTranslator(t, "en")
	decided := ProposalToBind{ID: 4, State: ProposalStateDecided, Answer: "valide_tel_quel", Text: " Draft \r\nline "}
	bound, err := BindProposal(decided, tr)
	if err != nil || bound != (BoundProposal{ID: 4, Text: "Draft \nline"}) {
		t.Errorf("approved as is: %+v, %v", bound, err)
	}
	corrected := decided
	corrected.Answer, corrected.FinalText = "corrige", "Corrected"
	if bound, err = BindProposal(corrected, tr); err != nil || bound.Text != "Corrected" {
		t.Errorf("corrected: %+v, %v", bound, err)
	}
	for name, change := range map[string]func(*ProposalToBind){
		"open":      func(p *ProposalToBind) { p.State, p.Answer = "ouverte", "" },
		"refused":   func(p *ProposalToBind) { p.Answer = AnswerRefused },
		"dropped":   func(p *ProposalToBind) { p.Answer = AnswerNoFollowUp },
		"sent":      func(p *ProposalToBind) { p.State = ProposalStateSent },
		"abandoned": func(p *ProposalToBind) { p.State = "abandonnee" },
	} {
		p := decided
		change(&p)
		_, err := BindProposal(p, tr)
		var refusals *RefusalsError
		if !errors.As(err, &refusals) || refusals.Refusals[0].Code != CodeProposalNotValidated || refusals.Refusals[0].Fix == nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		checkSentence(t, name, refusals.Refusals[0].Reason)
	}
}

func TestBoundProposalContext(t *testing.T) {
	context := NewOrderedObject()
	if _, ok := BoundProposalOf(context); ok {
		t.Error("an empty context is bound")
	}
	want := BoundProposal{ID: 9, Text: "Hello"}
	SetBoundProposal(&context, want)
	stored, err := PythonJSON(ObjectValue(context))
	if err != nil {
		t.Fatal(err)
	}
	read, _, ok := ParseConfirmContext(stored)
	if got, bound := BoundProposalOf(read); !ok || !bound || got != want {
		t.Errorf("read back: %+v", got)
	}
}

func TestSentBytesAreSealedBytes(t *testing.T) {
	tr := mustTranslator(t, "en")
	sealed := SealedText("Bonjour,\r\ndeux lignes é  \n")
	seal := SealText(sealed)
	for name, given := range map[string]string{
		"nothing given":   "",
		"the same":        sealed,
		"windows endings": "Bonjour,\r\ndeux lignes é",
		"outer blanks":    "  " + sealed + "\n",
	} {
		sent := SendBytes(given, sealed, seal)
		if sent != sealed || sealOf(sent) != seal {
			t.Errorf("%s: sent %q", name, sent)
		}
		if given != "" {
			if err := BoundTextRefusal(sealed, given, tr); err != nil {
				t.Errorf("%s: refused: %v", name, err)
			}
		}
	}
	other := sealed + "!"
	if sent := SendBytes(other, sealed, seal); sent != other || SealText(sent) == seal {
		t.Errorf("a different text is replaced: %q", sent)
	}
	var refusals *RefusalsError
	if err := BoundTextRefusal(sealed, other, tr); !errors.As(err, &refusals) || refusals.Refusals[0].Code != CodePreflightTextDifferent {
		t.Errorf("one character more is accepted: %v", err)
	}
	if CodeTopicMissing != PublicCode(CodeTopicMissing) || ExitCode(CodeTopicMissing) != ExitGuardrail {
		t.Error("topic_missing is not a guardrail of the catalogue")
	}
}
