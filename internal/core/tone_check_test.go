package core

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

// The drafts and histories below are invented. The expected values are the answers of the Python module on the same texts.
const (
	toneModerateDraft = "Good morning,\n\nHere is what you asked for:\n- The new version is planned on Thursday morning on the target server\n- The checks are over and everything is as expected\n- The whole report will be sent as soon as it is online\n\nDo not hesitate if you have the slightest question!"
	toneStrongDraft   = "## Status\n\nGood morning,\n\nHere is the summary of where we are:\n- **First batch**: over and approved; online tomorrow.\n- **Second batch**: in progress; answer expected on Friday.\n- **Third batch**: waiting for a confirmation.\n\nPlease tell me if that suits you!"
)

// toneHistories are what the owner wrote before, by name.
func toneHistories() map[string][]string {
	mails := []string{
		"Good morning,\n\nHere are the points to follow:\n- First batch checked.\n- Review of the second one on Thursday.\n\nThanks for your answer.\n\nBest regards",
		"Good morning,\n\nAfter our call, here is the summary:\n- The budget is settled.\n- The team starts next Monday.\n\nBest regards",
		"Good morning,\n\nAs for the meeting now:\n- Please check the figures.\n- I will share the new version before 4pm.\n\nBest regards",
	}
	return map[string][]string{
		"none": nil,
		"chat": {
			"Yes, works for me, let us do that", "Ok thanks", "I will look at it early afternoon", "Can you send me the link again?", "Perfect, see you tomorrow at 10", "No worries, keep me posted", "Seen, I am on it", "Let us say Thursday morning if that suits you", "Got it, thanks", "I will be there in 5 min", "Yes, good for me", "Thanks for the answer", "I will check with them later today", "Great, thanks", "Ok, we go with that option", "I will tell you at the end of the day", "Noted", "Yes, we can move it to 2pm", "Nice, thanks", "I will have a look and tell you",
		},
		"mail":  append(append([]string{}, mails...), mails...),
		"emoji": repeatText("Great thanks \U0001f44d", 25),
		"lists": repeatText("Notes:\n- item one\n- item two", 30),
	}
}

func repeatText(text string, n int) []string {
	out := []string{}
	for i := 0; i < n; i++ {
		out = append(out, text)
	}
	return out
}

func TestExtractToneTraits(t *testing.T) {
	for _, c := range []struct {
		text    string
		length  int
		present string
	}{
		{"", 0, ""},
		{"   \n\t  ", 0, ""},
		{"- first item\n- second item", 26, "bullets"},
		{"* first item", 12, "bullets"},
		{"\u2022 point one", 11, "bullets"},
		{"\u2013 dash", 6, "bullets"},
		{"1. first\n2. second", 18, "bullets"},
		{"1) first\n2) second", 18, "bullets"},
		{"\u0661. one\n\u0662. two", 13, "bullets"},
		{"Temperature is -5 today", 23, ""},
		{"---\nseparator", 13, ""},
		{"**bold** and *italic*", 21, "bold"},
		{"1. single line without colon", 28, ""},
		{"Points:\n- one\n- two", 19, "bullets colon_list"},
		{"Points :\n\n- one", 15, "bullets colon_list"},
		{"Points:\n\n\n- one", 15, "bullets"},
		{"Steps:\n1. first", 15, "bullets colon_list"},
		{"Meeting at 14:30 tomorrow", 25, ""},
		{"Note:\nLooks good to me", 22, ""},
		{"This is **important** now", 25, "bold"},
		{"This is __important__ now", 25, "bold"},
		{"snake__case__identifier", 23, ""},
		{"__a__", 5, "bold"},
		{"** spaced **", 12, ""},
		{"**a", 3, ""},
		{"only *italic* here", 18, ""},
		{"## Summary\nAll done", 19, "headings"},
		{"# Title", 7, "headings"},
		{"####### seven", 13, ""},
		{"#general", 8, ""},
		{"See issue #20 and #general", 26, ""},
		{"Done; next step tomorrow", 24, "semicolons"},
		{"Done;", 5, "semicolons"},
		{"See you tomorrow ;)", 19, ""},
		{"A &amp; B &nbsp; C", 18, ""},
		{"Link https://example.com/a;b?x=1!y", 34, ""},
		{"mailto:a@example.com;b!", 23, ""},
		{"Looks good!", 11, "exclamation"},
		{"Check x != y before merging", 27, ""},
		{"Really !!= no", 13, "exclamation"},
		{"Thanks \U0001f44d", 8, "emoji"},
		{"Done \u2705", 6, "emoji"},
		{"Flag \U0001f1eb\U0001f1f7", 7, "emoji"},
		{"\u2b50", 1, "emoji"},
		{"a \u2192 b \u2026 \u2022 100 \u20ac", 15, ""},
		{"one\r\n- two\r- three", 17, "bullets"},
		{"\u00a0caf\u00e9\u00a0", 4, ""},
	} {
		traits := ExtractToneTraits(c.text)
		present := []string{}
		for _, feature := range toneFeatures {
			if traits.Present[feature] {
				present = append(present, feature)
			}
		}
		if got := strings.Join(present, " "); traits.Length != c.length || got != c.present {
			t.Errorf("ExtractToneTraits(%q) = %d characters, %q, want %d, %q", c.text, traits.Length, got, c.length, c.present)
		}
	}
}

// contributionsText writes contributions as "feature=value", in their order.
func contributionsText(check ToneCheck) string {
	parts := []string{}
	for _, c := range check.Contributions {
		value, err := json.Marshal(c.Value)
		if err != nil {
			return err.Error()
		}
		parts = append(parts, c.Feature+"="+string(value))
	}
	return strings.Join(parts, " ")
}

func TestEvaluateTone(t *testing.T) {
	histories := toneHistories()
	for _, c := range []struct {
		name, text, channelType, history string
		styles                           []ToneStyle
		threshold                        float64
		want                             ToneCheck
		contributions                    string
	}{
		{"plain draft", "Yes, works for me, let us say tomorrow around 10.", ChannelTypeChat1a1, "chat", nil, 0.3, ToneCheck{Score: 0, Threshold: 0.3, Alert: false, SampleSize: 20}, ""},
		{"exclamation alone", "Great, thanks a lot!", ChannelTypeChat1a1, "chat", nil, 0.3, ToneCheck{Score: 0.046, Threshold: 0.3, Alert: false, SampleSize: 20}, "exclamation=0.046"},
		{"emoji alone", "Thanks \U0001f44d", ChannelTypeChat1a1, "chat", nil, 0.3, ToneCheck{Score: 0.056, Threshold: 0.3, Alert: false, SampleSize: 20}, "emoji=0.056"},
		{"moderate", toneModerateDraft, ChannelTypeChat1a1, "chat", nil, 0.3, ToneCheck{Score: 0.569, Threshold: 0.3, Alert: true, SampleSize: 20}, "bullets=0.217 colon_list=0.178 relative_length=0.128 exclamation=0.046"},
		{"strong", toneStrongDraft, ChannelTypeChat1a1, "chat", nil, 0.3, ToneCheck{Score: 0.894, Threshold: 0.3, Alert: true, SampleSize: 20}, "bullets=0.217 colon_list=0.178 bold=0.148 headings=0.119 relative_length=0.116 semicolons=0.069 exclamation=0.046"},
		{"strong, no history", toneStrongDraft, ChannelTypeChat1a1, "none", nil, 0.3, ToneCheck{Score: 0.792, Threshold: 0.3, Alert: true, SampleSize: 0}, "bullets=0.204 colon_list=0.171 bold=0.142 headings=0.117 semicolons=0.065 relative_length=0.062 exclamation=0.031"},
		{"short, no history", "Ok thanks", ChannelTypeChat1a1, "none", nil, 0.3, ToneCheck{Score: 0, Threshold: 0.3, Alert: false, SampleSize: 0}, ""},
		{"list alone", "Here are the points:\n- first one done\n- second one tomorrow", ChannelTypeChat1a1, "chat", nil, 0.3, ToneCheck{Score: 0.395, Threshold: 0.3, Alert: true, SampleSize: 20}, "bullets=0.217 colon_list=0.178"},
		{"moderate in a mail", toneModerateDraft, ChannelMail, "mail", nil, 0.3, ToneCheck{Score: 0.044, Threshold: 0.3, Alert: false, SampleSize: 6}, "exclamation=0.044"},
		{"strong in a group", toneStrongDraft, ChannelTypeGroupChat, "chat", nil, 0.3, ToneCheck{Score: 0.89, Threshold: 0.3, Alert: true, SampleSize: 20}, "bullets=0.214 colon_list=0.177 bold=0.148 headings=0.119 relative_length=0.116 semicolons=0.069 exclamation=0.046"},
		{"strong in a team", toneStrongDraft, ChannelTypeTeam, "none", nil, 0.3, ToneCheck{Score: 0.629, Threshold: 0.3, Alert: true, SampleSize: 0}, "bullets=0.165 colon_list=0.144 bold=0.12 headings=0.108 semicolons=0.061 exclamation=0.031"},
		{"strong in the notes", toneStrongDraft, ChannelNotes, "none", nil, 0.3, ToneCheck{Score: 0.679, Threshold: 0.3, Alert: true, SampleSize: 0}, "bullets=0.165 colon_list=0.144 bold=0.131 headings=0.111 semicolons=0.061 exclamation=0.038 relative_length=0.029"},
		{"strong, unknown channel", toneStrongDraft, "", "none", nil, 0.3, ToneCheck{Score: 0.706, Threshold: 0.3, Alert: true, SampleSize: 0}, "bullets=0.193 colon_list=0.162 bold=0.135 headings=0.114 semicolons=0.063 exclamation=0.031 relative_length=0.008"},
		{"higher threshold", toneModerateDraft, ChannelTypeChat1a1, "chat", nil, 0.9, ToneCheck{Score: 0.569, Threshold: 0.9, Alert: false, SampleSize: 20}, "bullets=0.217 colon_list=0.178 relative_length=0.128 exclamation=0.046"},
		{"rounded threshold", toneModerateDraft, ChannelTypeChat1a1, "chat", nil, 0.12345, ToneCheck{Score: 0.569, Threshold: 0.123, Alert: true, SampleSize: 20}, "bullets=0.217 colon_list=0.178 relative_length=0.128 exclamation=0.046"},
		{"habit of lists", "Points:\n- first\n- second", ChannelTypeChat1a1, "lists", nil, 0.3, ToneCheck{Score: 0, Threshold: 0.3, Alert: false, SampleSize: 30}, ""},
		{"habit of emoji", "Thanks \U0001f44d", ChannelTypeChat1a1, "emoji", nil, 0.3, ToneCheck{Score: 0, Threshold: 0.3, Alert: false, SampleSize: 25}, ""},
		{"emoji never, not validated", "Thanks \U0001f44d", ChannelTypeChat1a1, "emoji", []ToneStyle{{"non_validee", "", "", "jamais"}}, 0.3, ToneCheck{Score: 0, Threshold: 0.3, Alert: false, SampleSize: 25}, ""},                                   //nolint:misspell // stored style value shared with Python
		{"emoji never", "Thanks \U0001f44d", ChannelTypeChat1a1, "emoji", []ToneStyle{{"valide", "", "", "jamais"}}, 0.3, ToneCheck{Score: 0.06, Threshold: 0.3, Alert: false, SampleSize: 25}, "emoji=0.06"},                                          //nolint:misspell // stored style value shared with Python
		{"emoji rare", "Thanks \U0001f44d", ChannelTypeChat1a1, "emoji", []ToneStyle{{"valide", "", "", "rare"}}, 0.3, ToneCheck{Score: 0.052, Threshold: 0.3, Alert: false, SampleSize: 25}, "emoji=0.052"},                                           //nolint:misspell // stored style value shared with Python
		{"emoji often", "Thanks \U0001f44d", ChannelTypeChat1a1, "chat", []ToneStyle{{"valide", "", "", "frequent"}}, 0.3, ToneCheck{Score: 0, Threshold: 0.3, Alert: false, SampleSize: 20}, ""},                                                      //nolint:misspell // stored style value shared with Python
		{"never wins over often", "Thanks \U0001f44d", ChannelTypeChat1a1, "chat", []ToneStyle{{"valide", "", "", "frequent"}, {"valide", "", "", "jamais"}}, 0.3, ToneCheck{Score: 0.06, Threshold: 0.3, Alert: false, SampleSize: 20}, "emoji=0.06"}, //nolint:misspell // stored style value shared with Python
		{"short wanted", toneModerateDraft, ChannelMail, "mail", []ToneStyle{{"valide", "", "courte", ""}}, 0.3, ToneCheck{Score: 0.058, Threshold: 0.3, Alert: false, SampleSize: 6}, "exclamation=0.044 relative_length=0.014"},                      //nolint:misspell // stored style value shared with Python
		{"detail wanted", toneModerateDraft, ChannelTypeChat1a1, "chat", []ToneStyle{{"valide", "", "detaillee", ""}}, 0.3, ToneCheck{Score: 0.441, Threshold: 0.3, Alert: true, SampleSize: 20}, "bullets=0.217 colon_list=0.178 exclamation=0.046"},  //nolint:misspell // stored style value shared with Python
		{"informal wanted", toneModerateDraft, ChannelMail, "mail", []ToneStyle{{"valide", "familier", "", ""}}, 0.3, ToneCheck{Score: 0.394, Threshold: 0.3, Alert: true, SampleSize: 6}, "bullets=0.193 colon_list=0.158 exclamation=0.044"},         //nolint:misspell // stored style value shared with Python
		{"formal wanted", "Thanks \U0001f44d!", ChannelTypeChat1a1, "emoji", []ToneStyle{{"valide", "formel", "", ""}}, 0.3, ToneCheck{Score: 0.104, Threshold: 0.3, Alert: false, SampleSize: 25}, "emoji=0.057 exclamation=0.047"},                   //nolint:misspell // stored style value shared with Python
		{"blank draft", " \n ", ChannelTypeChat1a1, "chat", nil, 0.3, ToneCheck{Score: 0, Threshold: 0.3, Alert: false, SampleSize: 20}, ""},
	} {
		got := EvaluateTone(c.text, c.channelType, histories[c.history], c.styles, c.threshold)
		if got.Score != c.want.Score || got.Threshold != c.want.Threshold || got.Alert != c.want.Alert || got.SampleSize != c.want.SampleSize {
			t.Errorf("%s: score %v, threshold %v, alert %v, sample %d, want %v, %v, %v, %d", c.name,
				got.Score, got.Threshold, got.Alert, got.SampleSize, c.want.Score, c.want.Threshold, c.want.Alert, c.want.SampleSize)
		}
		if contributions := contributionsText(got); contributions != c.contributions {
			t.Errorf("%s: contributions %q, want %q", c.name, contributions, c.contributions)
		}
		if len(got.Features) != len(got.Contributions) {
			t.Errorf("%s: %d features for %d contributions", c.name, len(got.Features), len(got.Contributions))
		}
	}
}

// TestSumContributions holds sums of Python's `sum`, where a plain addition ends one bit away.
func TestSumContributions(t *testing.T) {
	for _, c := range []struct {
		values []float64
		want   float64
	}{
		{nil, 0},
		{[]float64{0.1, 0.2, 0.3}, 0.6},
		{[]float64{0.1, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1}, 1.0},
		{[]float64{0.165, 0.144, 0.12, 0.108, 0.061250000000000006, 0.03125}, 0.6295},
		{[]float64{0.25, 1e16, -1e16}, 0.25},
	} {
		contributions := []ToneContribution{}
		for _, value := range c.values {
			contributions = append(contributions, ToneContribution{Value: value})
		}
		if got := sumContributions(contributions); got != c.want {
			t.Errorf("sumContributions(%v) = %v, want %v", c.values, got, c.want)
		}
	}
}

func TestToneWeightsSumToOne(t *testing.T) {
	total := 0.0
	for _, feature := range append([]string{toneRelativeLength}, toneFeatures...) {
		total += toneWeights[feature]
	}
	if math.Abs(total-1) > 1e-9 || len(toneWeights) != len(toneFeatures)+1 {
		t.Errorf("weights sum to %v over %d features", total, len(toneWeights))
	}
}

// TestBuildToneReference covers the mix of a history and its prior, and a message that lost its line breaks.
func TestBuildToneReference(t *testing.T) {
	flat := "Good morning, " + strings.Repeat("here is where we are and what comes next this week; ", 5) + "bye!"
	listed := "Good day,\n\nPoints:\n- one\n- two"
	for _, c := range []struct {
		name        string
		history     []string
		channelType string
		bullets     float64
		semicolons  float64
		length      float64
		size        int
	}{
		{"flattened messages keep the prior of the structure", repeatText(flat, 30), ChannelMail, 0.2, 0.8714285714285714, 288.2857142857143, 30},
		{"flattened messages and structured ones", append(repeatText(flat, 30), repeatText(listed, 5)...), ChannelMail, 0.6, 0.7625, 287, 35},
		{"one message does not erase the prior", []string{"- one\n- two"}, ChannelTypeChat1a1, 0.19166666666666665, 0.024999999999999998, 68.5, 1},
		{"even number of messages, blank one aside", []string{strings.Repeat("a", 100), " \n", strings.Repeat("b", 200)}, ChannelTypeChat1a1, 0.02142857142857143, 0.02142857142857143, 100, 2},
		{"nothing", nil, ChannelMail, 0.2, 0.1, 350, 0},
		{"a habit of short words", repeatText("ok", 40), ChannelTypeChat1a1, 0.003333333333333333, 0.003333333333333333, toneMinLength, 40},
	} {
		ref := BuildToneReference(c.history, c.channelType, nil)
		if math.Abs(ref.Rates[toneBullets]-c.bullets) > 1e-9 || math.Abs(ref.Rates[toneSemicolons]-c.semicolons) > 1e-9 ||
			math.Abs(ref.Length-c.length) > 1e-9 || ref.SampleSize != c.size {
			t.Errorf("%s: %+v", c.name, ref)
		}
	}
}

// TestParseToneCheck covers every way a stored check is not to be trusted.
func TestParseToneCheck(t *testing.T) {
	const stored = `{"score": 0.5, "threshold": 0.3, "alert": true, "features": ["bullets", "bold"], "contributions": {"bold": 0.1, "bullets": 0.4}, "sample_size": 12}`
	check, ok := ParseToneCheck(stored)
	if !ok || check.Score != 0.5 || check.Threshold != 0.3 || !check.Alert || check.SampleSize != 12 || contributionsText(check) != "bullets=0.4 bold=0.1" {
		t.Errorf("ParseToneCheck = %+v, %v", check, ok)
	}
	for _, change := range [][2]string{
		{stored, ""}, {stored, "null"}, {stored, "[]"}, {stored, "{}"}, {stored, "{"},
		{`"score": 0.5, `, ""}, {`"score": 0.5`, `"score": null`}, {`"score": 0.5`, `"score": "0.5"`}, {`"score": 0.5`, `"score": -0.1`}, {`"score": 0.5`, `"score": 1.1`},
		{`"threshold": 0.3, `, ""}, {`"threshold": 0.3`, `"threshold": 0`}, {`"threshold": 0.3`, `"threshold": -1`},
		{`"alert": true, `, ""}, {`"alert": true`, `"alert": 1`}, {`"features": ["bullets", "bold"], `, ""}, {`["bullets", "bold"]`, "null"}, {`["bullets", "bold"]`, "[null]"}, {`["bullets", "bold"]`, "[1]"},
		{`{"bold": 0.1, "bullets": 0.4}`, "null"}, {`{"bold": 0.1, "bullets": 0.4}`, `{"bold": null}`}, {`{"bold": 0.1, "bullets": 0.4}`, `{"bold": "x"}`},
		{`, "sample_size": 12`, ""}, {`"sample_size": 12`, `"sample_size": -1`}, {`"sample_size": 12`, `"sample_size": 1.5`},
	} {
		corrupt := strings.Replace(stored, change[0], change[1], 1)
		if got, ok := ParseToneCheck(corrupt); ok {
			t.Errorf("ParseToneCheck(%q) = %+v, want nothing", corrupt, got)
		}
	}
}

func TestReusableToneCheck(t *testing.T) {
	const stored = `{"score": 0, "threshold": 0.3, "alert": false, "features": [], "contributions": {}, "sample_size": 0}`
	for _, c := range []struct {
		name, stored, at, style, message string
		want                             bool
	}{
		{"nothing since", stored, guardNow, "", "", true},
		{"older changes", stored, guardNow, "2026-10-16T08:00:00Z", "2026-10-16T08:30:00Z", true},
		{"same instant", stored, guardNow, guardNow, guardNow, true},
		{"a style rule since", stored, guardNow, "2026-10-16T09:00:01Z", "", false},
		{"a message of the owner since", stored, guardNow, "", "2026-10-16T09:00:01Z", false},
		{"no date", stored, " ", "", "", false},
		{"nothing stored", "", guardNow, "", "", false},
		{"incomplete", `{"score": 0}`, guardNow, "", "", false},
	} {
		if _, ok := ReusableToneCheck(c.stored, c.at, c.style, c.message); ok != c.want {
			t.Errorf("%s: %v, want %v", c.name, ok, c.want)
		}
	}
}

func TestToneWarning(t *testing.T) {
	tr := mustTranslator(t, "en")
	check := ToneCheck{Score: 0.569, Threshold: 0.3, Alert: true, Features: []string{toneBullets, toneBold}}
	if got := ToneWarning(check, tr); !strings.Contains(got, "tone alert (score 0.57 >= 0.30, features: bullets, bold)") || strings.Contains(got, "\n") {
		t.Errorf("ToneWarning = %q", got)
	}
	check.Features = nil
	if got := ToneWarning(check, tr); !strings.Contains(got, "features: -)") {
		t.Errorf("ToneWarning without a feature = %q", got)
	}
	check.Alert = false
	if got := ToneWarning(check, tr); got != "" {
		t.Errorf("ToneWarning without an alert = %q", got)
	}
}
