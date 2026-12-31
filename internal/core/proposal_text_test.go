package core

import "testing"

func TestShownProposalText(t *testing.T) {
	draft, corrected, empty := "I will answer tomorrow.", "I will answer on Monday.", ""
	for name, c := range map[string]struct {
		draft   *string
		answer  string
		decided *string
		want    *string
	}{
		"no answer keeps the draft":         {&draft, "", nil, &draft},
		"an empty decision keeps the draft": {&draft, AnswerCorrected, &empty, &draft},
		"a correction replaces the draft":   {&draft, AnswerCorrected, &corrected, &corrected},
		"a validated text is the shown one": {&draft, AnswerValidatedAsIs, &corrected, &corrected},
		"a refusal keeps the draft":         {&draft, AnswerRefused, &corrected, &draft},
		"no follow-up keeps the draft":      {&draft, AnswerNoFollowUp, &corrected, &draft},
		"a decided text without a draft":    {nil, AnswerCorrected, &corrected, &corrected},
		"nothing written, nothing is shown": {nil, "", nil, nil},
	} {
		if got := ShownProposalText(c.draft, c.answer, c.decided); got != c.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
}
