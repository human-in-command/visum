package core

import (
	"maps"
	"reflect"
	"strings"
	"testing"
)

func TestSearchStateCensusMatchesMaterializedPlan(t *testing.T) {
	fiches := mustFicheFixtures(t)
	messages := messageFixtures()
	existing, splits := indexFixtureMaps(t, fiches, messages)

	allDocs := append([]IndexedDocument(nil), fiches...)
	for _, m := range messages {
		if doc, ok := MessageDocument(m.id, m.subject, m.body); ok {
			allDocs = append(allDocs, doc)
		}
	}
	wantToDo, wantCounts, wantOrphans := IndexingPlan(allDocs, existing)
	wantPending := map[SearchKey]bool{}
	for _, doc := range wantToDo {
		wantPending[SearchKey{Table: doc.Table, ID: doc.ID}] = true
	}
	wantToSplit := 0
	wantByType := map[string]SearchTypeSummary{}
	wantOrder := []string{}
	for _, doc := range allDocs {
		key := SearchKey{Table: doc.Table, ID: doc.ID}
		if !wantPending[key] && splits[key] != doc.Source {
			wantToSplit++
		}
		if _, seen := wantByType[doc.Table]; !seen {
			wantOrder = append(wantOrder, doc.Table)
		}
		entry := wantByType[doc.Table]
		entry.Documents++
		if wantPending[key] {
			entry.Pending++
		}
		wantByType[doc.Table] = entry
	}
	for table, entry := range wantByType {
		entry.Indexed = entry.Documents - entry.Pending
		wantByType[table] = entry
	}
	want := SearchStateSummary{
		Documents:         len(allDocs),
		Indexed:           len(allDocs) - len(wantToDo),
		Pending:           len(wantToDo),
		ToSplit:           wantToSplit,
		ModifiedToReindex: wantCounts.Modified,
		Orphans:           len(wantOrphans),
		ByType:            wantByType,
		ByTypeOrder:       wantOrder,
	}

	census := NewSearchStateCensus(maps.Clone(existing), maps.Clone(splits))
	for _, doc := range fiches {
		census.AddDocument(doc)
	}
	for _, m := range messages {
		census.AddMessage(m.id, m.subject, m.body)
	}
	got := census.Finish()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("state summary mismatch:\ngot:  %+v\nwant: %+v", got, want)
	}
}

func TestSearchStateCensusOmitsZeroMessageType(t *testing.T) {
	topic, ok := TopicDocument(1, "Budget", "finance")
	if !ok {
		t.Fatal("topic fixture rejected")
	}
	census := NewSearchStateCensus(map[SearchKey]string{}, map[SearchKey]string{})
	census.AddDocument(topic)
	census.AddMessage(10, "", "")
	census.AddMessage(11, "ok", " .. ")
	got := census.Finish()
	if !reflect.DeepEqual(got.ByTypeOrder, []string{"sujet"}) {
		t.Fatalf("ByTypeOrder: got %v, want [sujet]", got.ByTypeOrder)
	}
	if _, hasMsg := got.ByType["message"]; hasMsg {
		t.Fatalf("empty message type must not appear in ByType: %+v", got.ByType)
	}
}

func TestSearchIndexPlannerMatchesMaterializedPlan(t *testing.T) {
	fiches := mustFicheFixtures(t)
	messages := messageFixtures()
	existing, splits := indexFixtureMaps(t, fiches, messages)

	allDocs := append([]IndexedDocument(nil), fiches...)
	for _, m := range messages {
		if doc, ok := MessageDocument(m.id, m.subject, m.body); ok {
			allDocs = append(allDocs, doc)
		}
	}
	wantToDo, wantCounts, wantOrphans := IndexingPlan(allDocs, existing)
	headSet := map[SearchKey]bool{}
	for _, doc := range wantToDo {
		headSet[SearchKey{Table: doc.Table, ID: doc.ID}] = true
	}
	docSet := map[SearchKey]bool{}
	wantToSplit := []IndexedDocument{}
	for _, doc := range allDocs {
		key := SearchKey{Table: doc.Table, ID: doc.ID}
		docSet[key] = true
		if !headSet[key] && splits[key] != doc.Source {
			wantToSplit = append(wantToSplit, doc)
		}
	}
	lostSet := map[SearchKey]bool{}
	wantLost := []SearchKey{}
	for _, key := range wantOrphans {
		if !lostSet[key] {
			lostSet[key] = true
			wantLost = append(wantLost, key)
		}
	}
	for key := range splits {
		if !docSet[key] && !lostSet[key] {
			lostSet[key] = true
			wantLost = append(wantLost, key)
		}
	}
	sortSearchKeys(wantLost)

	planner := NewSearchIndexPlanner(maps.Clone(existing), maps.Clone(splits))
	for _, doc := range fiches {
		planner.AddDocument(doc)
	}
	for _, m := range messages {
		planner.AddMessage(m.id, m.subject, m.body)
	}
	got := planner.Finish()

	if got.DocCount != len(allDocs) {
		t.Errorf("DocCount: got %d, want %d", got.DocCount, len(allDocs))
	}
	if got.Counts != wantCounts {
		t.Errorf("Counts: got %+v, want %+v", got.Counts, wantCounts)
	}
	if !reflect.DeepEqual(got.ToDo, wantToDo) {
		t.Errorf("ToDo mismatch:\ngot:  %+v\nwant: %+v", got.ToDo, wantToDo)
	}
	if !reflect.DeepEqual(got.ToSplit, wantToSplit) {
		t.Errorf("ToSplit mismatch:\ngot:  %+v\nwant: %+v", got.ToSplit, wantToSplit)
	}
	if !reflect.DeepEqual(got.Orphans, wantOrphans) {
		t.Errorf("Orphans mismatch: got %v, want %v", got.Orphans, wantOrphans)
	}
	if !reflect.DeepEqual(got.Lost, wantLost) {
		t.Errorf("Lost mismatch: got %v, want %v", got.Lost, wantLost)
	}
	for _, doc := range got.ToDo {
		key := SearchKey{Table: doc.Table, ID: doc.ID}
		if got.Splits[key] != splits[key] {
			t.Errorf("Splits[%+v]: got %q, want %q", key, got.Splits[key], splits[key])
		}
	}
}

func TestSearchIndexPlannerNilMapsAndEmptyHash(t *testing.T) {
	census := NewSearchStateCensus(nil, nil)
	census.AddMessage(1, "Subject", "Enough useful characters for indexing.")
	summary := census.Finish()
	if summary.Documents != 1 || summary.Pending != 1 || summary.Orphans != 0 {
		t.Fatalf("nil-map census: %+v", summary)
	}

	existing := map[SearchKey]string{{Table: "message", ID: 2}: ""}
	census2 := NewSearchStateCensus(maps.Clone(existing), nil)
	census2.AddMessage(2, "Subject", "Empty existing hash must count as modified.")
	s2 := census2.Finish()
	if s2.ModifiedToReindex != 1 || s2.Pending != 1 || s2.Orphans != 0 {
		t.Fatalf("empty-hash census: %+v", s2)
	}

	planner := NewSearchIndexPlanner(maps.Clone(existing), nil)
	planner.AddMessage(2, "Subject", "Empty existing hash must count as modified.")
	plan := planner.Finish()
	if plan.Counts.Modified != 1 || plan.Counts.New != 0 || len(plan.ToDo) != 1 || len(plan.Orphans) != 0 {
		t.Fatalf("empty-hash planner: %+v", plan)
	}
}

func TestSearchIndexPlannerLargeBodyCapsScratch(t *testing.T) {
	largeBody := strings.Repeat("paragraph word ", 8000)
	doc, ok := MessageDocument(99, "Large", largeBody)
	if !ok {
		t.Fatal("large message rejected")
	}
	existing := map[SearchKey]string{{Table: "message", ID: 99}: doc.Hash}
	splits := map[SearchKey]string{{Table: "message", ID: 99}: doc.Source}
	planner := NewSearchIndexPlanner(existing, splits)
	planner.AddMessage(99, "Large", largeBody)
	plan := planner.Finish()
	if plan.DocCount != 1 || plan.Counts.Unchanged != 1 || len(plan.ToDo) != 0 || len(plan.ToSplit) != 0 {
		t.Fatalf("unexpected large body plan: %+v", plan)
	}
	if planner.scratch != nil {
		t.Fatalf("expected scratch buffer above cap to be released, got cap=%d", cap(planner.scratch))
	}
}

type messageFixture struct {
	id      int64
	subject string
	body    string
}

func mustFicheFixtures(t *testing.T) []IndexedDocument {
	t.Helper()
	d1, ok1 := TopicDocument(1, "Roadmap", "milestones")
	d2, ok2 := NoteDocument(2, "", "Prefers short summaries on Mondays")
	d3, ok3 := RuleDocument(3, "Confirm schedule before sending")
	d4, ok4 := CaseDocument(4, "Storage migration plan", "Infrastructure")
	if !ok1 || !ok2 || !ok3 || !ok4 {
		t.Fatal("fiche fixture rejected")
	}
	return []IndexedDocument{d1, d2, d3, d4}
}

func messageFixtures() []messageFixture {
	return []messageFixture{
		{101, "Quarterly review", "Unchanged message already indexed and already split cleanly."},
		{102, "Split needed", "Unchanged head hash but outdated split source must enter toSplit."},
		{103, "Split missing", "Unchanged head hash with missing embedding_objet enters toSplit."},
		{104, "Updated body", "Modified message with stale head hash and existing split source."},
		{105, "Updated no split", "Modified message with stale head hash and no split source."},
		{106, "Brand new with split", "New message missing from embedding but present in embedding_objet."},
		{107, "Brand new", "New message absent from both embedding and embedding_objet."},
		{108, "Banner mail", "Hello\nAbcdefBannerStart\nIgnore me\nAbcdefBannerEnd\nImportant technical update."},
		{109, "", ""},
		{110, "ok", " .. "},
	}
}

func indexFixtureMaps(t *testing.T, fiches []IndexedDocument, messages []messageFixture) (map[SearchKey]string, map[SearchKey]string) {
	t.Helper()
	existing := map[SearchKey]string{
		{Table: fiches[0].Table, ID: fiches[0].ID}: fiches[0].Hash,
		{Table: fiches[1].Table, ID: fiches[1].ID}: "stale-fiche-hash",
		{Table: fiches[3].Table, ID: fiches[3].ID}: fiches[3].Hash,
		{Table: "message", ID: 901}:                "orphan-emb-only",
		{Table: "message", ID: 903}:                "orphan-both",
		{Table: "note", ID: 999}:                   "orphan-note",
		{Table: "message", ID: 109}:                "stale-empty-msg",
	}
	splits := map[SearchKey]string{
		{Table: fiches[0].Table, ID: fiches[0].ID}: fiches[0].Source,
		{Table: fiches[1].Table, ID: fiches[1].ID}: fiches[1].Source,
		{Table: fiches[3].Table, ID: fiches[3].ID}: "outdated-fiche-source",
		{Table: "message", ID: 902}:                "orphan-split-only",
		{Table: "message", ID: 903}:                "orphan-both-split",
		{Table: "dossier", ID: 999}:                "orphan-case-split",
		{Table: "message", ID: 109}:                "stale-empty-split",
	}
	for _, m := range messages {
		doc, ok := MessageDocument(m.id, m.subject, m.body)
		if !ok {
			continue
		}
		key := SearchKey{Table: "message", ID: m.id}
		switch m.id {
		case 101, 108:
			existing[key] = doc.Hash
			splits[key] = doc.Source
		case 102:
			existing[key] = doc.Hash
			splits[key] = "outdated-source"
		case 103:
			existing[key] = doc.Hash
		case 104:
			existing[key] = "stale-head"
			splits[key] = doc.Source
		case 105:
			existing[key] = "stale-head"
		case 106:
			splits[key] = "stale-source-for-new"
		}
	}
	return existing, splits
}
