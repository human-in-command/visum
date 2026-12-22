package main

import "testing"

// TestEditDistance checks the Levenshtein distance on known pairs. Pure.
func TestEditDistance(t *testing.T) {
	cases := map[[2]string]int{
		{"kitten", "sitting"}: 3, {"anwser", "answer"}: 2, {"refusd", "refused"}: 1, {"", "abc"}: 3, {"same", "same"}: 0,
	}
	for pair, want := range cases {
		if got := editDistance(pair[0], pair[1]); got != want {
			t.Errorf("editDistance(%q, %q) = %d, want %d", pair[0], pair[1], got, want)
		}
	}
}

// TestDidYouMean checks the suggestion: the closest name within two edits, none beyond, the first on a tie. Pure.
func TestDidYouMean(t *testing.T) {
	choices := []string{"validated_as_is", "corrected", "refused", "no_follow_up"}
	if got := didYouMean("refusd", choices); got != ", did you mean refused?" {
		t.Errorf("refusd: %q", got)
	}
	if got := didYouMean("qwertyuiop", choices); got != "" {
		t.Errorf("a far value got a suggestion: %q", got)
	}
	if got := didYouMean("ab", []string{"ax", "bx"}); got != ", did you mean ax?" {
		t.Errorf("tie: %q", got)
	}
}

// TestUnknownFlagHint checks that a mistyped option is named after the declared flag it is close to. Pure.
func TestUnknownFlagHint(t *testing.T) {
	decl := commandDecl{options: []optDecl{{flag: "--answer"}, {flag: "--approval"}}}
	if got := unknownFlagHint([]string{"--anwser"}, decl); got != ", did you mean --answer?" {
		t.Errorf("--anwser: %q", got)
	}
	if got := unknownFlagHint([]string{"--anwser=refused"}, decl); got != ", did you mean --answer?" {
		t.Errorf("--anwser=value: %q", got)
	}
	if got := unknownFlagHint([]string{"--zzzzzzzz"}, decl); got != "" {
		t.Errorf("a far option got a suggestion: %q", got)
	}
}
