package core

import (
	"strings"
	"testing"
)

func equalWords(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestUsefulWords(t *testing.T) {
	cases := []struct {
		text string
		want []string
	}{
		{"Venir à Québec faire des ateliers", []string{"venir", "quebec", "atelier"}},                   //nolint:misspell // case shared with Python
		{"un RFI pour le CE, en 24 ou 2026, de ma tante", []string{"rfi", "ce", "24", "2026", "tante"}}, //nolint:misspell // case shared with Python
		{"le un de", []string{}}, //nolint:misspell // case shared with Python
	}
	for _, c := range cases {
		if got := UsefulWords(c.text); !equalWords(got, c.want) {
			t.Errorf("words of %q: got %q want %q", c.text, got, c.want)
		}
	}
	if got := LexicalQuery([]string{"quebec", "ce"}); got != `"quebec"* OR "ce"` {
		t.Errorf("lexical query: got %q", got)
	}
}

func TestWeightedWordsPart(t *testing.T) {
	weights := WordWeights(map[string]int64{"atelier": 400, "quebec": 3, "venir": 900}, 7000)
	words := NewWeightedWords(weights, false)
	rare := words.Part("the Quebec office")
	common := words.Part("je vais venir aux ateliers")
	if !(rare > common) {
		t.Errorf("rare word does not weigh more: rare %v common %v", rare, common)
	}
	if got := words.Part("nothing here"); got != 0 {
		t.Errorf("no word: got %v", got)
	}
	if got := words.Part("venir à Québec, des ateliers"); got < 0.999 { //nolint:misspell // case shared with Python
		t.Errorf("all words: got %v", got)
	}
	if got := NewWeightedWords(map[string]float64{}, false).Part("anything"); got != 0 {
		t.Errorf("empty weights: got %v", got)
	}
	var nilWords *WeightedWords
	if got := nilWords.Part("anything"); got != 0 {
		t.Errorf("nil weights: got %v", got)
	}
}

func TestWeightedWordsDeterministicOrder(t *testing.T) {
	weights := map[string]float64{"big": 1.0, "tiny1": 1e-16, "tiny2": 1e-16}
	orderedBigFirst := NewWeightedWordsOrdered([]string{"big", "tiny1", "missing", "tiny1", "tiny2"}, weights, false)
	orderedTinyFirst := NewWeightedWordsOrdered([]string{"tiny1", "tiny2", "big"}, weights, false)

	gotBigFirst := make([]string, len(orderedBigFirst.entries))
	for i, e := range orderedBigFirst.entries {
		gotBigFirst[i] = e.word
	}
	if !equalWords(gotBigFirst, []string{"big", "tiny1", "tiny2"}) {
		t.Fatalf("ordered entries (big first): got %v", gotBigFirst)
	}
	gotTinyFirst := make([]string, len(orderedTinyFirst.entries))
	for i, e := range orderedTinyFirst.entries {
		gotTinyFirst[i] = e.word
	}
	if !equalWords(gotTinyFirst, []string{"tiny1", "tiny2", "big"}) {
		t.Fatalf("ordered entries (tiny first): got %v", gotTinyFirst)
	}
	if !(orderedTinyFirst.total > orderedBigFirst.total) {
		t.Fatalf("expected non-associative float sum to follow order: tinyFirst=%v bigFirst=%v",
			orderedTinyFirst.total, orderedBigFirst.total)
	}
	if orderedBigFirst.Part("big") != 1.0 || !(orderedTinyFirst.Part("big") < 1.0) {
		t.Fatalf("unexpected Part shares: bigFirst=%v tinyFirst=%v",
			orderedBigFirst.Part("big"), orderedTinyFirst.Part("big"))
	}

	first := NewWeightedWords(weights, false)
	wantSorted := []string{"big", "tiny1", "tiny2"}
	for run := 0; run < 50; run++ {
		got := NewWeightedWords(weights, false)
		names := make([]string, len(got.entries))
		for i, e := range got.entries {
			names[i] = e.word
		}
		if !equalWords(names, wantSorted) {
			t.Fatalf("run %d sorted entries: got %v want %v", run, names, wantSorted)
		}
		if got.total != first.total || got.Part("big") != first.Part("big") {
			t.Fatalf("run %d non-deterministic sum/share: total %v vs %v", run, got.total, first.total)
		}
	}
}

func TestCompositeNamePatterns(t *testing.T) {
	patterns := CompositeNamePatterns("Jean-Luc Picard") //nolint:misspell // case shared with Python
	if len(patterns) != 1 {
		t.Fatalf("patterns: got %d", len(patterns))
	}
	for _, text := range []string{"jean-luc", "jean luc", "jeanluc", "jean-lucs"} {
		if !patterns[0].MatchString(text) {
			t.Errorf("pattern does not read %q", text)
		}
	}
	if patterns[0].MatchString("first second") {
		t.Error("pattern reads another name")
	}
	nonLatin := CompositeNamePatterns("Анна-Мария Иванова")
	if len(nonLatin) != 1 {
		t.Fatalf("non-latin patterns: got %d", len(nonLatin))
	}
	for _, text := range []string{"анна-мария", "анна мария", "аннамария"} {
		if !nonLatin[0].MatchString(text) {
			t.Errorf("non-latin pattern does not match %q", text)
		}
	}
	if nonLatin[0].MatchString("другое имя") || nonLatin[0].MatchString("поданна-мария") {
		t.Error("non-latin pattern matched inside another word")
	}
}

func TestWeightedWordsPartUnicode(t *testing.T) {
	cyrillic := WithoutAccent("Отчёт")
	arabic := WithoutAccent("الاجتماع")
	greek := WithoutAccent("Αναφορά")
	hebrew := WithoutAccent("פגישה")
	shortCyrillic := WithoutAccent("мир")

	weights := map[string]float64{
		cyrillic:      1.0,
		arabic:        1.0,
		greek:         1.0,
		hebrew:        1.0,
		shortCyrillic: 1.0,
	}

	prefixWords := NewWeightedWords(weights, false)
	if got := prefixWords.Part("Отчёт по проекту"); got == 0 {
		t.Errorf("cyrillic exact match failed: got %v", got)
	}
	if got := prefixWords.Part("Отчёты за неделю"); got == 0 {
		t.Errorf("cyrillic prefix match failed: got %v", got)
	}
	if got := prefixWords.Part("подотчётный документ"); got != 0 {
		t.Errorf("cyrillic substring inside another word matched: got %v", got)
	}
	if got := prefixWords.Part("мир и согласие"); got == 0 {
		t.Errorf("short cyrillic exact match failed: got %v", got)
	}
	if got := prefixWords.Part("мирный договор"); got != 0 {
		t.Errorf("short cyrillic prefix matched: got %v", got)
	}

	if got := prefixWords.Part("تقرير الاجتماع الأسبوعي"); got == 0 {
		t.Errorf("arabic exact match failed: got %v", got)
	}
	if got := prefixWords.Part("جدول الاجتماعات"); got == 0 {
		t.Errorf("arabic prefix match failed: got %v", got)
	}
	if got := prefixWords.Part("نبدأ بالاجتماع"); got != 0 {
		t.Errorf("arabic substring inside another word matched: got %v", got)
	}

	if got := prefixWords.Part("Αναφορά προόδου"); got == 0 {
		t.Errorf("greek exact match failed: got %v", got)
	}
	if got := prefixWords.Part("αναφοράς έργου"); got == 0 {
		t.Errorf("greek prefix match failed: got %v", got)
	}
	if got := prefixWords.Part("παραναφορά"); got != 0 {
		t.Errorf("greek substring inside another word matched: got %v", got)
	}

	if got := prefixWords.Part("סיכום פגישה"); got == 0 {
		t.Errorf("hebrew exact match failed: got %v", got)
	}
	if got := prefixWords.Part("הפגישה נדחתה"); got != 0 {
		t.Errorf("hebrew substring inside another word matched: got %v", got)
	}

	wholeWords := NewWeightedWords(weights, true)
	if got := wholeWords.Part("Отчёт и الاجتماع ו-פגישה"); got == 0 {
		t.Errorf("wholeWords exact match failed: got %v", got)
	}
	if got := wholeWords.Part("Отчёты за неделю"); got != 0 {
		t.Errorf("wholeWords matched prefix: got %v", got)
	}
	if got := wholeWords.Part("جدول الاجتماعات"); got != 0 {
		t.Errorf("wholeWords matched arabic prefix: got %v", got)
	}
}

func TestWithoutAccent(t *testing.T) {
	cases := map[string]string{
		"Québec":   "quebec", //nolint:misspell // case shared with Python
		"ÀÉÎ":      "aei",    //nolint:misspell // case shared with Python
		"côté":     "cote",   //nolint:misspell // case shared with Python
		"e\u0301":  "e",
		"plain":    "plain",
		"İstanbul": "istanbul",
	}
	for given, want := range cases {
		if got := WithoutAccent(given); got != want {
			t.Errorf("fold %q: got %q want %q", given, got, want)
		}
	}
	if !strings.Contains(WithoutAccent("Événement"), "evenement") { //nolint:misspell // case shared with Python
		t.Error("fold keeps a marked letter")
	}
}

func TestCJKDetectionAndSegmentation(t *testing.T) {
	for _, s := range []string{"预算", "请看飞书API文档", "ひらがな", "カタカナ"} {
		if !ContainsCJK(s) {
			t.Errorf("ContainsCJK(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"", "Quebec budget", "한국어 테스트", "Отчёт", "الاجتماع"} {
		if ContainsCJK(s) {
			t.Errorf("ContainsCJK(%q) = true, want false", s)
		}
		if got := SegmentCJKForFTS(s); got != s {
			t.Errorf("SegmentCJKForFTS(%q) = %q, want unchanged", s, got)
		}
	}
	cases := []struct {
		in   string
		want string
	}{
		{"税", "税"},
		{"预算", "预 算"},
		{"项目 预算", "项 目 预 算"},
		{"请看飞书API文档", "请 看 飞 书 API 文 档"},
		{"Q3预算报告", "Q3 预 算 报 告"},
		{"API文档", "API 文 档"},
		{"カタカナとひらがな", "カ タ カ ナ と ひ ら が な"},
	}
	for _, c := range cases {
		if got := SegmentCJKForFTS(c.in); got != c.want {
			t.Errorf("SegmentCJKForFTS(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestCJKTokensUsefulWordsAndLexicalQuery(t *testing.T) {
	if got := searchWordTokens("飞书API文档"); !equalWords(got, []string{"飞书", "API", "文档"}) {
		t.Errorf("searchWordTokens mixed: got %q", got)
	}
	if got := searchWordTokens("Q3预算报告"); !equalWords(got, []string{"Q3", "预算报告"}) {
		t.Errorf("searchWordTokens Q3: got %q", got)
	}
	cases := []struct {
		text string
		want []string
	}{
		{"税", []string{"税"}},
		{"预算", []string{"预算"}},
		{"讨论项目预算", []string{"讨论", "论项", "项目", "目预", "预算"}},
		{"预算预算", []string{"预算", "算预"}},
		{"飞书IT文档", []string{"飞书", "it", "文档"}},
		{"Q3预算", []string{"q3", "预算"}},
		{"请看飞书API文档", []string{"请看", "看飞", "飞书", "api", "文档"}},
		{"IT DOCUMENTS", []string{"document"}},
	}
	for _, c := range cases {
		if got := UsefulWords(c.text); !equalWords(got, c.want) {
			t.Errorf("UsefulWords(%q) = %q, want %q", c.text, got, c.want)
		}
	}
	if got := usefulWordsWithMax("讨论项目预算审批流程", 3); !equalWords(got, []string{"讨论", "论项", "项目"}) {
		t.Errorf("usefulWordsWithMax cap: got %q", got)
	}
	if got := LexicalQuery([]string{"预算", "api", "quebec"}); got != `"预 算" OR "api" OR "quebec"*` {
		t.Errorf("LexicalQuery mixed: got %q", got)
	}
	if got := LexicalQuery([]string{"税"}); got != `"税"` {
		t.Errorf("LexicalQuery single CJK: got %q", got)
	}
}

func TestWeightedWordsAndCompositePatternsWithCJK(t *testing.T) {
	weights := map[string]float64{"预算": 1.0, "api": 1.0}
	ww := NewWeightedWords(weights, false)
	if got := ww.Part("明天讨论项目预算"); got <= 0 || got >= 1 {
		t.Errorf("CJK substring weight: got %v, want 0.5", got)
	}
	if got := ww.Part("请看飞书API文档和预算"); got < 0.999 {
		t.Errorf("mixed CJK+Latin both match: got %v", got)
	}
	if got := ww.Part("rapid response"); got != 0 {
		t.Errorf("latin substring inside word matched: got %v", got)
	}
	if got := ww.Part("明天讨论项目"); got != 0 {
		t.Errorf("missing CJK term matched: got %v", got)
	}
	whole := NewWeightedWords(map[string]float64{"api": 1.0, "预算": 1.0}, true)
	if got := whole.Part("请看飞书API文档"); got <= 0 {
		t.Errorf("wholeWords latin adjacent to CJK failed: got %v", got)
	}
	if got := whole.Part("rapid"); got != 0 {
		t.Errorf("wholeWords latin inside word matched: got %v", got)
	}
	patterns := CompositeNamePatterns("Jean-Luc Picard") //nolint:misspell // case shared with Python
	if len(patterns) != 1 {
		t.Fatalf("patterns: got %d", len(patterns))
	}
	if !patterns[0].MatchString(WithoutAccent("请看Jean-Luc的报告")) {
		t.Error("composite name adjacent to CJK did not match")
	}
}

func TestCJKJapaneseMarksAndHalfWidthKatakana(t *testing.T) {
	cases := []struct {
		text      string
		segmented string
		words     []string
		lexical   string
	}{
		{"サーバー", "サ ー バ ー", []string{"サー", "ーバ", "バー"}, `"サ ー" OR "ー バ" OR "バ ー"`},
		{"データ", "デ ー タ", []string{"デー", "ータ"}, `"デ ー" OR "ー タ"`},
		{"ｶﾀｶﾅ", "ｶ ﾀ ｶ ﾅ", []string{"ｶﾀ", "ﾀｶ", "ｶﾅ"}, `"ｶ ﾀ" OR "ﾀ ｶ" OR "ｶ ﾅ"`},
		{"ｻｰﾊﾞｰ", "ｻ ｰ ﾊ ﾞ ｰ", []string{"ｻｰ", "ｰﾊ", "ﾊﾞ", "ﾞｰ"}, `"ｻ ｰ" OR "ｰ ﾊ" OR "ﾊ ﾞ" OR "ﾞ ｰ"`},
		{"ﾊﾟﾝ", "ﾊ ﾟ ﾝ", []string{"ﾊﾟ", "ﾟﾝ"}, `"ﾊ ﾟ" OR "ﾟ ﾝ"`},
		{"日々", "日 々", []string{"日々"}, `"日 々"`},
	}
	for _, c := range cases {
		if !ContainsCJK(c.text) {
			t.Errorf("ContainsCJK(%q) = false, want true", c.text)
		}
		if got := SegmentCJKForFTS(c.text); got != c.segmented {
			t.Errorf("SegmentCJKForFTS(%q) = %q, want %q", c.text, got, c.segmented)
		}
		words := UsefulWords(c.text)
		if !equalWords(words, c.words) {
			t.Errorf("UsefulWords(%q) = %q, want %q", c.text, words, c.words)
		}
		if got := LexicalQuery(words); got != c.lexical {
			t.Errorf("LexicalQuery(%q) = %q, want %q", words, got, c.lexical)
		}
		if got, err := FTSQuery(c.text); err != nil || got != `"`+c.segmented+`"` {
			t.Errorf("FTSQuery(%q) = %q, %v, want %q", c.text, got, err, `"`+c.segmented+`"`)
		}
	}
}

func TestWeightedWordsLatinNextToJapaneseMarks(t *testing.T) {
	words := NewWeightedWords(map[string]float64{"api": 1.0}, false)
	for _, text := range []string{"サーバーapi", "apiー", "ｻｰapi", "apiｰ", "ﾊﾞapi", "apiﾞ", "ﾊﾟapi", "apiﾟ"} {
		if got := words.Part(text); got < 0.999 {
			t.Errorf("Part(%q) = %v, want a match", text, got)
		}
	}
}
