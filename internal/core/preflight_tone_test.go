package core

import (
	"slices"
	"strings"
	"testing"
)

func TestToneStylesOfKeepsOnlyValidatedRules(t *testing.T) {
	styles, err := DecodeJSON(`[{"validation":"valide","style":{"registre":"familier","emojis":"rare"}},` +
		`{"validation":"non_validee","style":{"emojis":"jamais"}},{"validation":"valide","longueur":"courte"},"junk"]`)
	if err != nil {
		t.Fatal(err)
	}
	want := []ToneStyle{{Validation: "valide", Register: "familier", Emojis: "rare"}, {Validation: "valide", Length: "courte"}}
	if got := ToneStylesOf(styles); !slices.Equal(got, want) {
		t.Fatalf("styles = %+v, want %+v", got, want)
	}
	single, _ := DecodeJSON(`{"validation":"valide","emojis":"jamais"}`)
	if got := ToneStylesOf(single); len(got) != 1 || got[0].Emojis != "jamais" {
		t.Fatalf("a single rule must count, got %+v", got)
	}
	if got := ToneStylesOf(NullValue()); len(got) != 0 {
		t.Fatalf("no rule, got %+v", got)
	}
}

func TestToneCheckValueIsWhatTheContextStores(t *testing.T) {
	check := ToneCheck{Score: 0.2, Threshold: 0.3, Features: []string{"emoji"},
		Contributions: []ToneContribution{{"emoji", 0.2}}, SampleSize: 12}
	text, err := PythonJSON(ToneCheckValue(check))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"score": 0.2, "threshold": 0.3, "alert": false, "features": ["emoji"], "contributions": {"emoji": 0.2}, "sample_size": 12}`
	if text != want {
		t.Fatalf("tone check = %s\nwant %s", text, want)
	}
	plain, _ := PythonJSON(ToneCheckValue(EvaluateTone("Hello", ChannelTypeChat1a1, nil, nil, ToneAlertThreshold)))
	if !strings.HasPrefix(plain, `{"score": 0, "threshold"`) {
		t.Fatalf("no feature that weighs is the whole number 0, got %s", plain)
	}
	empty, _ := PythonJSON(ToneCheckValue(EvaluateTone("", ChannelTypeChat1a1, nil, nil, ToneAlertThreshold)))
	if empty != `{"score": 0.0, "threshold": 0.3, "alert": false, "features": [], "contributions": {}, "sample_size": 0}` {
		t.Fatalf("empty text check = %s", empty)
	}
}
