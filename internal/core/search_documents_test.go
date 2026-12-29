package core

import (
	"math"
	"strings"
	"testing"
)

func TestMessageDocument(t *testing.T) {
	doc, ok := MessageDocument(7, "Migration", "Le cluster Kubernetes passe en v2.")
	if !ok {
		t.Fatal("message not indexed")
	}
	if doc.Table != "message" || doc.ID != 7 {
		t.Fatalf("identity: got %+v", doc)
	}
	if doc.Text != "Migration Le cluster Kubernetes passe en v2." {
		t.Fatalf("text: got %q", doc.Text)
	}
	if doc.Hash != "a59ea8ff16f08c5719c849a4c7decae1f9b987bba5a8a63d2ae6c310f9a17773" {
		t.Fatalf("hash: got %q", doc.Hash)
	}
	if doc.Hash != HashSearchText(doc.Text) {
		t.Errorf("hash is not the text hash: %q", doc.Hash)
	}
	if _, ok := MessageDocument(1, "ok", " .. "); ok {
		t.Error("short text indexed")
	}
	if _, ok := MessageDocument(1, "", ""); ok {
		t.Error("empty text indexed")
	}
	long, ok := MessageDocument(1, "", strings.Repeat("mot   ", 1000))
	if !ok {
		t.Fatal("long text not indexed")
	}
	if countSearchRunes(long.Text) > MaxSearchChars || strings.Contains(long.Text, "  ") {
		t.Errorf("long text shape: %d runes", countSearchRunes(long.Text))
	}
	if HashSearchText("") != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Error("empty hash differs")
	}
	if HashSearchText("a") == HashSearchText("b") {
		t.Error("hash insensitive")
	}
}

func TestOtherDocuments(t *testing.T) {
	topic, _ := TopicDocument(1, "Famille", "parents frère")             //nolint:misspell // case shared with Python
	if topic.Text != "Famille parents frère" || topic.Table != "sujet" { //nolint:misspell // case shared with Python
		t.Errorf("topic: got %+v", topic)
	}
	dossier, _ := CaseDocument(1, "Dossier CIR", "")
	if dossier.Table != "dossier" {
		t.Errorf("case: got %+v", dossier)
	}
	rule, _ := RuleDocument(1, "Toujours vouvoyer")
	if rule.Table != "rule" || rule.Body != "Toujours vouvoyer" {
		t.Errorf("rule: got %+v", rule)
	}
	note, _ := NoteDocument(1, "", "Aime les réponses brèves") //nolint:misspell // case shared with Python
	if note.Table != "note" {
		t.Errorf("note: got %+v", note)
	}
	event, _ := EventDocument(1, "Comité de pilotage", "A. B.") //nolint:misspell // case shared with Python
	if event.Text != "Comité de pilotage A. B." {               //nolint:misspell // case shared with Python
		t.Errorf("event: got %+v", event)
	}
}

func TestPersonDocumentAggregates(t *testing.T) {
	doc, ok := PersonDocument(PersonDocumentInput{
		ID: 3, Name: "Karim Nadi", Function: "architecte", Organisation: "Exemple", //nolint:misspell // case shared with Python
		Facts:      []PersonFact{{Attribute: "langue", Value: "fr"}},
		Notes:      []string{"parle de Kubernetes"},
		Subjects:   []PersonSubject{{Text: "Famille (frère)"}}, //nolint:misspell // case shared with Python
		Relations:  []string{"frère de Camille"},               //nolint:misspell // case shared with Python
		Confidence: "haute",
	})
	if !ok {
		t.Fatal("person not indexed")
	}
	for _, part := range []string{"Karim Nadi", "architecte", "Exemple", "langue : fr", "Kubernetes", "Famille", "frère de Camille", "confiance haute"} { //nolint:misspell // case shared with Python
		if !strings.Contains(doc.Text, part) {
			t.Errorf("person text misses %q: %q", part, doc.Text)
		}
	}
	if doc.Table != "personne" {
		t.Errorf("person table: got %q", doc.Table)
	}
}

func TestPersonDocumentIdentityFirst(t *testing.T) {
	doc, ok := PersonDocument(PersonDocumentInput{
		ID: 1, Name: "B M", Function: "Manager", Organisation: "Exemple", //nolint:misspell // case shared with Python
		Facts: []PersonFact{
			{Attribute: "style_ton", Value: "direct"},
			{Attribute: "lien_titulaire", Value: "Père de Camille"}, //nolint:misspell // stored attribute and case, shared with Python
		},
		Relations: []string{RelationText("parent_de", "Camille", true)},
	})
	if !ok {
		t.Fatal("person not indexed")
	}
	owner := strings.Index(doc.Text, "Père de Camille") //nolint:misspell // case shared with Python
	job := strings.Index(doc.Text, "Manager")
	tone := strings.Index(doc.Text, "style ton")
	if owner < 0 || owner >= job || job >= tone {
		t.Fatalf("order: owner %d job %d tone %d in %q", owner, job, tone, doc.Text)
	}
	if got := RelationText("manager_de", "X", false); got != "managé par X" { //nolint:misspell // gloss shared with Python
		t.Errorf("relation gloss: got %q", got)
	}
	if got := RelationText("autre_type", "X", true); got != "autre type X" {
		t.Errorf("relation fallback: got %q", got)
	}
}

func TestDocumentPassagesAndTitle(t *testing.T) {
	short, _ := MessageDocument(1, "", "See you tomorrow.")
	if got := PassageTexts(short); len(got) != 0 {
		t.Fatalf("short text passages: got %q", got)
	}
	event, _ := EventDocument(1, "Steering committee", "")
	if got := PassageTexts(event); len(got) != 0 {
		t.Fatalf("event passages: got %q", got)
	}
	longBody := "First paragraph, long enough to stand alone when it is read.\n\nSecond paragraph, long enough to stand alone as well, surely." +
		"\n\n" + strings.Repeat("filler words ", 400) + "\n\nThe very end of the mail, which counts too."
	doc, _ := MessageDocument(1, "Budget", longBody)
	passages := PassageTexts(doc)
	if len(passages) == 0 || !strings.Contains(passages[len(passages)-1], "The very end of the mail, which counts too.") {
		t.Fatalf("passages: got %q", passages)
	}
	if got := PassageText(doc.Title, passages[0]); !strings.HasPrefix(got, "Budget. ") {
		t.Errorf("titled passage: got %q", got)
	}
	if countSearchRunes(doc.Text) > MaxSearchChars {
		t.Errorf("head too long: %d", countSearchRunes(doc.Text))
	}
	if PassageText("", "line") != "line" {
		t.Error("untitled passage changed")
	}
	n1, _ := NoteDocument(1, "", strings.Repeat("filler ", 400)+"a")
	n2, _ := NoteDocument(1, "", strings.Repeat("filler ", 400)+"b")
	if n1.Hash != n2.Hash {
		t.Error("tail change moved the head hash")
	}
	if n1.Source == n2.Source {
		t.Error("tail change kept the source hash")
	}
}

func TestStripBannerOnlyBetweenItsMarks(t *testing.T) {
	doc, _ := MessageDocument(1, "Order", "Salut\nAbcdefBannerStart\nBe careful\nAbcdefBannerEnd\nthe order is ready")
	if strings.Contains(doc.Text+doc.Body, "careful") {
		t.Errorf("banner content kept: %q", doc.Text)
	}
	if !strings.Contains(doc.Body, "the order is ready") {
		t.Errorf("after banner lost: %q", doc.Body)
	}
	for _, text := range []string{
		"Be careful with links",
		"AbcdefBannerStart be careful",
		"AbcdefBannerStart x GhijklBannerEnd",
		"", "plain text stays",
	} {
		if got := StripBanner(text); got != text {
			t.Errorf("unmarked text changed: %q -> %q", text, got)
		}
	}
}

func TestLatestProposalVersions(t *testing.T) {
	kept := func(xs ...ProposalVersion) []int64 {
		out := []int64{}
		for _, version := range LatestProposalVersions(xs) {
			out = append(out, version.ID)
		}
		return out
	}
	equalIDs := func(a, b []int64) bool {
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
	msg := func(id int64) *int64 { return &id }
	sameAnswer := kept(
		ProposalVersion{ID: 1, ChannelID: 1, MessageID: msg(7), Text: "yes"},
		ProposalVersion{ID: 2, ChannelID: 1, MessageID: msg(7), Text: "no, another day"},
		ProposalVersion{ID: 3, ChannelID: 1, MessageID: msg(8), Text: "yes"},
	)
	if !equalIDs(sameAnswer, []int64{2, 3}) {
		t.Fatalf("last answer: got %v", sameAnswer)
	}
	sent := kept(
		ProposalVersion{ID: 1, ChannelID: 1, MessageID: msg(7), Text: "a"},
		ProposalVersion{ID: 2, ChannelID: 1, MessageID: msg(7), Text: "b", Sent: true},
		ProposalVersion{ID: 3, ChannelID: 1, MessageID: msg(7), Text: "c"},
		ProposalVersion{ID: 4, ChannelID: 1, MessageID: msg(7), Text: "d"},
	)
	if !equalIDs(sent, []int64{2, 4}) {
		t.Fatalf("sent then new text: got %v", sent)
	}
	alike := kept(
		ProposalVersion{ID: 1, ChannelID: 1, Text: "the meeting is moved to Monday morning"},
		ProposalVersion{ID: 2, ChannelID: 1, Text: "the meeting is moved to Tuesday morning"},
		ProposalVersion{ID: 3, ChannelID: 2, Text: "the meeting is moved to Tuesday morning"},
		ProposalVersion{ID: 4, ChannelID: 1, Text: "thanks"},
	)
	if !equalIDs(alike, []int64{2, 3, 4}) {
		t.Fatalf("alike texts: got %v", alike)
	}
}

func TestIndexingPlanAndBudgets(t *testing.T) {
	docs := []IndexedDocument{
		{Table: "message", ID: 1, Hash: "h1"},
		{Table: "message", ID: 2, Hash: "h2"},
		{Table: "message", ID: 3, Hash: "h3"},
		{Table: "message", ID: 4, Hash: "h4"},
	}
	existing := map[SearchKey]string{
		{Table: "message", ID: 1}: "h1",
		{Table: "message", ID: 2}: "AUTRE",
		{Table: "message", ID: 9}: "h9",
	}
	todo, counts, orphans := IndexingPlan(docs, existing)
	ids := []int64{}
	for _, doc := range todo {
		ids = append(ids, doc.ID)
	}
	if len(ids) != 3 || ids[0] != 2 || ids[1] != 3 || ids[2] != 4 {
		t.Fatalf("plan: got %v", ids)
	}
	if counts.New != 2 || counts.Modified != 1 || counts.Unchanged != 1 {
		t.Fatalf("counts: got %+v", counts)
	}
	if len(orphans) != 1 || orphans[0].ID != 9 {
		t.Fatalf("orphans: got %v", orphans)
	}
	if IndexingDecision("", false, "a") != IndexingNew ||
		IndexingDecision("a", true, "b") != IndexingModified ||
		IndexingDecision("a", true, "a") != IndexingUnchanged {
		t.Error("decision differs")
	}
	if got := ChunkSlice([]int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}, 4); len(got) != 3 || len(got[2]) != 2 {
		t.Errorf("chunks: got %v", got)
	}
	if got := ChunkSlice([]int{1, 2}, 0); len(got) != 2 {
		t.Errorf("unit chunks: got %v", got)
	}
	limit := 20.0
	if RemainingBudget(&limit, 5) != 15 || RemainingBudget(&limit, 30) != 0 {
		t.Error("remaining budget differs")
	}
	if !math.IsInf(RemainingBudget(nil, 30), 1) {
		t.Error("unbounded budget differs")
	}
	if PassBudget(true, 20, 100) != 20 || PassBudget(true, 20, 7) != 7 ||
		PassBudget(false, 20, 100) != 5 || PassBudget(true, 20, -3) != 0 {
		t.Error("pass budget differs")
	}
}

func TestSearchTextHelpers(t *testing.T) {
	if got := CleanSearchText("  a \n\n b\tc "); got != "a b c" {
		t.Errorf("clean: got %q", got)
	}
	for text, want := range map[string]string{
		"": "", " \n ": "", "a b": "a b", "a b ": "a b", " a": "a", "a  b": "a b", "\u00e9\u00a0\u2003b": "\u00e9 b",
		"a\x1cb": "a b", "a\xff\xfe b": "a\ufffd\ufffd b", "\xff": "\ufffd", "a\u200b b": "a\u200b b",
	} {
		if got := CleanSearchText(text); got != want {
			t.Errorf("clean %q: got %q, want %q", text, got, want)
		}
	}
	if got := ReadableSearchText("caf&eacute; &#65;"); got != "café A" { //nolint:misspell // case shared with Python
		t.Errorf("readable: got %q", got)
	}
	if got := ReadableSearchText("a\u200bb"); got != "ab" {
		t.Errorf("invisibles kept: got %q", got)
	}
	if got := FullDocumentText(IndexedDocument{Text: "head only"}); got != "head only" {
		t.Errorf("full text: got %q", got)
	}
	if got := FullDocumentText(IndexedDocument{Text: "head", Title: "T", Body: "B"}); got != "T B" {
		t.Errorf("full text: got %q", got)
	}
	if got := UsefulSearchChars("合同已签"); got != 8 {
		t.Errorf("UsefulSearchChars 4 Han: got %d, want 8", got)
	}
	if got := UsefulSearchChars("预算审批已通过"); got != 14 {
		t.Errorf("UsefulSearchChars 7 Han: got %d, want 14", got)
	}
	if got := UsefulSearchChars("收到"); got != 4 {
		t.Errorf("UsefulSearchChars 2 Han: got %d, want 4", got)
	}
	if _, ok := MessageDocument(10, "", "合同已签"); !ok {
		t.Error("4-char Chinese message not indexed")
	}
	if _, ok := MessageDocument(11, "", "预算审批已通过"); !ok {
		t.Error("7-char Chinese message not indexed")
	}
	if _, ok := MessageDocument(12, "", "好"); ok {
		t.Error("1-char Chinese message indexed")
	}
	if _, ok := MessageDocument(13, "", "收到"); ok {
		t.Error("2-char Chinese message indexed")
	}
}
