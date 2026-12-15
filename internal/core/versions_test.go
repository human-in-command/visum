// Pure unit tests of the one-line version history markers (ported from tests/test_versions.py): marker
// formatting, truncation, `remplace_id` walking, inverted rule links where a merge counts as one step,
// and the style summaries with their English enum names.
package core

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestVersionMarkerAbsentBelowThreeVersions(t *testing.T) {
	for _, chain := range [][]VersionStep{
		{},
		{NewVersionStep("high")},
		{NewVersionStep("high"), NewVersionStep("medium")},
	} {
		if m, ok := VersionMarker(chain, MaxVersionValue); ok {
			t.Errorf("a chain of %d steps must carry no marker, got %q", len(chain), m)
		}
	}
}

func TestVersionMarkerThreeVersions(t *testing.T) {
	m, ok := VersionMarker([]VersionStep{
		NewVersionStep("high"), NewVersionStep("medium"), NewVersionStep("to_qualify"),
	}, MaxVersionValue)
	if !ok || m != "v3 (n-1: medium, n-2: to_qualify)" {
		t.Fatalf("got %q ok=%v", m, ok)
	}
}

func TestVersionMarkerMoreThanThreeShowsTotalAndLastTwo(t *testing.T) {
	chain := []VersionStep{}
	for _, v := range []string{"v1", "v2", "v3", "v4", "v5"} {
		chain = append([]VersionStep{NewVersionStep(v)}, chain...)
	}
	m, _ := VersionMarker(chain, MaxVersionValue)
	if m != "v5 (n-1: v4, n-2: v3)" {
		t.Fatalf("got %q", m)
	}
}

func TestVersionMarkerTruncatesPreviousValues(t *testing.T) {
	exact := strings.Repeat("a", 50)
	tooLong := strings.Repeat("b", 80)
	m, ok := VersionMarker([]VersionStep{
		NewVersionStep("current"), NewVersionStep(exact), NewVersionStep(tooLong),
	}, MaxVersionValue)
	if !ok {
		t.Fatal("three versions must carry a marker")
	}
	want := "v3 (n-1: " + exact + ", n-2: " + strings.Repeat("b", 49) + "…)"
	if m != want {
		t.Fatalf("got %q want %q", m, want)
	}
	if got := TruncateVersion(NewVersionStep(tooLong), MaxVersionValue); utf8.RuneCountInString(got) != 50 {
		t.Errorf("a truncated value is 50 runes, got %d", utf8.RuneCountInString(got))
	}
	// a multi-byte character is never cut in two: the limit counts runes
	accented := strings.Repeat("é", 60)
	got := TruncateVersion(NewVersionStep(accented), MaxVersionValue)
	if utf8.RuneCountInString(got) != 50 {
		t.Errorf("an accented value truncates to 50 runes, got %d", utf8.RuneCountInString(got))
	}
	if !strings.HasSuffix(got, "…") || !strings.HasPrefix(got, "éé") {
		t.Errorf("the truncation keeps whole characters and ends with the ellipsis: %q", got)
	}
}

func TestVersionMarkerCollapsesWhitespace(t *testing.T) {
	m, _ := VersionMarker([]VersionStep{
		NewVersionStep("current"),
		NewVersionStep("line one\n\tline   two"),
		NewVersionStep("first\r\nsecond"),
	}, MaxVersionValue)
	if strings.ContainsAny(m, "\n\r") {
		t.Fatalf("the marker is one line: %q", m)
	}
	if m != "v3 (n-1: line one line two, n-2: first second)" {
		t.Fatalf("got %q", m)
	}
}

func TestVersionMarkerEmptyValues(t *testing.T) {
	m, _ := VersionMarker([]VersionStep{
		NewVersionStep("current"), NewVersionStep(""), NewVersionStep(""),
	}, MaxVersionValue)
	if m != "v3 (n-1: -, n-2: -)" {
		t.Fatalf("got %q", m)
	}
}

func TestVersionMarkerMergedStepCountsAsOneStep(t *testing.T) {
	if _, ok := VersionMarker([]VersionStep{
		NewVersionStep("merged"), {Values: []string{"old A", "old B"}},
	}, MaxVersionValue); ok {
		t.Fatal("a merged step below the threshold carries no marker")
	}
	m, ok := VersionMarker([]VersionStep{
		NewVersionStep("merged"), {Values: []string{"old A", "old B"}}, NewVersionStep("oldest"),
	}, MaxVersionValue)
	if !ok || m != "v3 (n-1: old A + old B, n-2: oldest)" {
		t.Fatalf("got %q ok=%v", m, ok)
	}
}

func TestReplaceChainWalksToTheOldest(t *testing.T) {
	rows := map[int64]VersionRow{
		1: {ID: 1, Value: "Analyst"},
		2: {ID: 2, Value: "Lead", ReplacesID: 1},
		3: {ID: 3, Value: "Director", ReplacesID: 2},
	}
	chain := ReplaceChain(3, rows)
	if len(chain) != 3 || chain[0].Values[0] != "Director" || chain[1].Values[0] != "Lead" ||
		chain[2].Values[0] != "Analyst" {
		t.Fatalf("got %v", chain)
	}
	if m, _ := VersionMarker(chain, MaxVersionValue); m != "v3 (n-1: Lead, n-2: Analyst)" {
		t.Fatalf("got %q", m)
	}
}

func TestReplaceChainGuardsAgainstCycleAndMissingTarget(t *testing.T) {
	cycle := map[int64]VersionRow{
		1: {ID: 1, Value: "A", ReplacesID: 2},
		2: {ID: 2, Value: "B", ReplacesID: 1},
	}
	if chain := ReplaceChain(1, cycle); len(chain) != 2 {
		t.Fatalf("a cycle stops the walk, got %v", chain)
	}
	broken := map[int64]VersionRow{3: {ID: 3, Value: "C", ReplacesID: 99}}
	if chain := ReplaceChain(3, broken); len(chain) != 1 {
		t.Fatalf("a missing target stops the walk, got %v", chain)
	}
}

func TestReplacedLessonsReadsHistoryRows(t *testing.T) {
	rows := []HistoryRow{
		{LineID: 1, After: "lecon:2"}, {LineID: 2, After: "lecon:3"},
		{LineID: 9, After: "obsolete"}, {LineID: 8, After: ""},
	}
	got := ReplacedLessons(rows)
	if len(got) != 2 || got[1] != 2 || got[2] != 3 {
		t.Fatalf("got %v", got)
	}
}

func TestRuleChainLinear(t *testing.T) {
	texts := map[int64]string{1: "First rule", 2: "Second rule", 3: "Third rule"}
	chain := RuleChain(3, texts, Predecessors(map[int64]int64{1: 2, 2: 3}))
	if len(chain) != 3 || chain[0].Values[0] != "Third rule" || chain[1].Values[0] != "Second rule" ||
		chain[2].Values[0] != "First rule" {
		t.Fatalf("got %v", chain)
	}
}

func TestRuleChainMergeCountsAsOneStep(t *testing.T) {
	texts := map[int64]string{1: "Rule A", 2: "Rule B", 3: "Combined rule"}
	chain := RuleChain(3, texts, Predecessors(map[int64]int64{1: 3, 2: 3}))
	if len(chain) != 2 || len(chain[1].Values) != 2 {
		t.Fatalf("got %v", chain)
	}
	if _, ok := VersionMarker(chain, MaxVersionValue); ok {
		t.Fatal("two steps carry no marker")
	}
}

func TestRuleChainMergeThenOlderReachesV3(t *testing.T) {
	texts := map[int64]string{1: "Initial rule", 2: "Refined rule", 3: "Sibling rule", 4: "Merged rule"}
	chain := RuleChain(4, texts, Predecessors(map[int64]int64{1: 2, 2: 4, 3: 4}))
	if len(chain) != 3 {
		t.Fatalf("got %v", chain)
	}
	m, _ := VersionMarker(chain, MaxVersionValue)
	if m != "v3 (n-1: Refined rule + Sibling rule, n-2: Initial rule)" {
		t.Fatalf("got %q", m)
	}
}

func TestRuleChainCycleTerminates(t *testing.T) {
	chain := RuleChain(1, map[int64]string{1: "A", 2: "B"}, Predecessors(map[int64]int64{1: 2, 2: 1}))
	if len(chain) != 2 {
		t.Fatalf("got %v", chain)
	}
}

func TestStyleSummaryUsesEnglishEnumValues(t *testing.T) {
	row := StyleRow{
		Tutoiement: "vous", Registre: "formel", Longueur: "courte", Emojis: "jamais",
		Langue: "en", Opening: "Greetings", Closing: "Regards", Status: "valide",
	}
	if got := StyleSummary(row); got != "formal_address, formal, short, emojis=never, en, opening=Greetings, closing=Regards" {
		t.Fatalf("got %q", got)
	}
}

func TestStyleSummaryFallsBackToNotesOrStatus(t *testing.T) {
	empty := StyleRow{Tutoiement: "inconnu", Registre: "inconnu", Longueur: "inconnu", Emojis: "inconnu"}
	if got := StyleSummary(StyleRow{Tutoiement: empty.Tutoiement, Registre: empty.Registre,
		Longueur: empty.Longueur, Emojis: empty.Emojis, Notes: "Direct and concise"}); got != "Direct and concise" {
		t.Fatalf("got %q", got)
	}
	if got := StyleSummary(StyleRow{Tutoiement: empty.Tutoiement, Registre: empty.Registre,
		Longueur: empty.Longueur, Emojis: empty.Emojis, Status: "propose"}); got != "proposed" {
		t.Fatalf("got %q", got)
	}
	if got := StyleSummary(StyleRow{}); got != "-" {
		t.Fatalf("got %q", got)
	}
}

func TestStyleMarkerSingleAndMultipleLines(t *testing.T) {
	if _, ok := StyleMarker(nil); ok {
		t.Fatal("no row carries no marker")
	}
	if m, _ := StyleMarker([]StyleMarkerLine{{ID: 12, Marker: "v3 (n-1: a, n-2: b)"}}); m != "v3 (n-1: a, n-2: b)" {
		t.Fatalf("got %q", m)
	}
	m, _ := StyleMarker([]StyleMarkerLine{
		{ID: 12, Marker: "v3 (n-1: a, n-2: b)"}, {ID: 3, Marker: "v4 (n-1: c, n-2: d)"},
	})
	if m != "#12: v3 (n-1: a, n-2: b); #3: v4 (n-1: c, n-2: d)" {
		t.Fatalf("got %q", m)
	}
}
