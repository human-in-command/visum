//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type searchAutomatedSet struct {
	messages map[int64]bool
	people   map[int64]bool
}

func (d *DB) searchAutomatedSet(ctx context.Context, withAutomated bool) (searchAutomatedSet, error) {
	if withAutomated {
		return searchAutomatedSet{messages: map[int64]bool{}, people: map[int64]bool{}}, nil
	}
	messages, people, err := d.SearchAutomatedIDs(ctx)
	if err != nil {
		return searchAutomatedSet{}, err
	}
	return searchAutomatedSet{messages: messages, people: people}, nil
}

func (a searchAutomatedSet) has(key core.SearchKey) bool {
	if key.Table == "message" {
		return a.messages[key.ID]
	}
	if key.Table == "personne" {
		return a.people[key.ID]
	}
	return false
}

func (a searchAutomatedSet) factor(key core.SearchKey) float64 {
	if a.has(key) {
		return core.AutomatedFactor
	}
	return 1
}

func (d *DB) searchMessageCandidates(ctx context.Context, query string, semantics searchSemantics,
	auto searchAutomatedSet, admitted func(core.SearchKey) bool) (map[int64]bool, error) {
	candidateIDs := map[int64]bool{}
	if semantics.queryVector != nil {
		orderedMessages := map[core.SearchKey]float64{}
		for key, score := range semantics.best {
			if key.Table == "message" {
				orderedMessages[key] = score
			}
		}
		ranked := core.OrderScores(orderedMessages, -1, nil)
		keptCount := map[bool]int{}
		for _, scored := range ranked {
			isAuto := auto.has(scored.Key)
			if keptCount[isAuto] >= searchCandidatesCap {
				continue
			}
			keptCount[isAuto]++
			candidateIDs[scored.Key.ID] = true
		}
	}
	keys, err := d.SearchLexical(ctx, query, searchCandidatesCap*searchLexicalTripleCap)
	if err != nil {
		return nil, err
	}
	for _, key := range keys {
		if admitted(key) {
			candidateIDs[key.ID] = true
		}
	}
	return candidateIDs, nil
}

func (d *DB) searchCandidateDocuments(ctx context.Context, query string, types []string, semantics searchSemantics,
	auto searchAutomatedSet, admitted func(core.SearchKey) bool) (map[core.SearchKey]core.IndexedDocument, error) {
	var candidateIDs map[int64]bool
	if containsString(types, "message") {
		ids, err := d.searchMessageCandidates(ctx, query, semantics, auto, admitted)
		if err != nil {
			return nil, err
		}
		candidateIDs = ids
	}
	ficheTypes := make([]string, 0, len(types))
	for _, table := range types {
		if table != "message" {
			ficheTypes = append(ficheTypes, table)
		}
	}
	docs := map[core.SearchKey]core.IndexedDocument{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		fiches, qerr := d.loadSearchFicheDocuments(ctx, c, ficheTypes, admitted)
		if qerr != nil {
			return qerr
		}
		for key, doc := range fiches {
			docs[key] = doc
		}
		if len(candidateIDs) > 0 {
			messages, qerr := d.loadSearchMessageDocuments(ctx, c, candidateIDs)
			if qerr != nil {
				return qerr
			}
			for key, doc := range messages {
				docs[key] = doc
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read the search documents: %w", err)
	}
	return docs, nil
}

type searchRanking struct {
	docs    map[core.SearchKey]core.IndexedDocument
	best    map[core.SearchKey]float64
	notes   map[core.SearchKey]float64
	ranks   map[core.SearchKey]int
	byWords map[core.SearchKey]bool
}

func rankSearchDocuments(docs map[core.SearchKey]core.IndexedDocument, semantics searchSemantics,
	weighted *core.WeightedWords) searchRanking {
	out := searchRanking{
		docs:    docs,
		best:    semantics.best,
		notes:   map[core.SearchKey]float64{},
		ranks:   map[core.SearchKey]int{},
		byWords: map[core.SearchKey]bool{},
	}
	scale := core.ScaleOfCosines(bestValues(semantics.best))
	scratchCosines := map[int]float64{}
	for key, doc := range docs {
		cosines := semantics.cosinesInto(key, scratchCosines)
		var texts map[int]string
		if weighted.Part(core.FullDocumentText(doc)) > 0 {
			out.byWords[key] = true
			texts = searchDocTexts(doc, cosines)
		}
		note, rank, _ := core.ScoreObject(cosines, texts, weighted, scale)
		if note > 0 {
			out.notes[key] = note
			out.ranks[key] = rank
		}
	}
	return out
}

func (r searchRanking) item(key core.SearchKey, meta *SearchMeta, automated bool) (SearchResultItem, float64) {
	item := SearchResultItem{
		Type:       key.Table,
		ID:         key.ID,
		Lexical:    r.byWords[key],
		Automated:  automated,
		Date:       meta.Date,
		Person:     meta.Person,
		PersonID:   meta.PersonID,
		Channel:    meta.Channel,
		Sender:     meta.Sender,
		Agent:      meta.Agent,
		State:      meta.State,
		Answer:     meta.Answer,
		Attachment: meta.Attachment,
		MessageID:  meta.MessageID,
		Author:     meta.Author,
		Source:     meta.RuleSource,
		NoteAuthor: meta.NoteAuthor,
		Link:       meta.Link,
	}
	var itemScore float64
	if score, present := r.best[key]; present {
		rounded := roundSearchScore(score)
		item.Score = &rounded
		itemScore = rounded
	}
	// The excerpt is the best passage, secrets hidden.
	if excerpt := searchPassageExcerpt(r.docs[key], r.ranks[key]); excerpt != "" {
		item.Excerpt = &excerpt
	} else {
		item.Excerpt = meta.Excerpt
	}
	return item, itemScore
}

type searchBoard struct {
	separate    bool
	limit       int
	results     []SearchResultItem
	records     []SearchResultItem
	automated   []SearchResultItem
	peopleOrder []int64
	tally       map[int64]*SearchPersonSummary
}

func newSearchBoard(separate bool, limit int) *searchBoard {
	return &searchBoard{
		separate:    separate,
		limit:       limit,
		results:     []SearchResultItem{},
		records:     []SearchResultItem{},
		automated:   []SearchResultItem{},
		peopleOrder: []int64{},
		tally:       map[int64]*SearchPersonSummary{},
	}
}

func (b *searchBoard) listFor(key core.SearchKey, automated bool) (*[]SearchResultItem, int) {
	switch {
	case b.separate && key.Table != "message":
		return &b.records, searchRecordsCap
	case b.separate && automated:
		return &b.automated, searchAutomatedCap
	default:
		return &b.results, b.limit
	}
}

func (b *searchBoard) person(id int64, name *string) *SearchPersonSummary {
	entry, seen := b.tally[id]
	if !seen {
		entry = &SearchPersonSummary{PersonID: id, Name: name}
		b.tally[id] = entry
		b.peopleOrder = append(b.peopleOrder, id)
	}
	return entry
}

func (b *searchBoard) credit(key core.SearchKey, meta *SearchMeta, score float64) {
	switch key.Table {
	case "message":
		for _, who := range meta.interlocutors {
			entry := b.person(who.ID, who.Name)
			entry.Messages++
			if score > entry.BestScore {
				entry.BestScore = score
			}
		}
	case "personne":
		entry := b.person(key.ID, meta.Person)
		entry.Card = true
		if score > entry.BestScore {
			entry.BestScore = score
		}
	}
}

func (d *DB) fillSearchBoard(ctx context.Context, board *searchBoard, ranking searchRanking,
	auto searchAutomatedSet, loc *time.Location) error {
	for _, scored := range core.OrderScores(ranking.notes, len(ranking.notes), auto.factor) {
		key := scored.Key
		list, place := board.listFor(key, auto.has(key))
		if len(*list) >= place {
			continue
		}
		meta, err := d.SearchMeta(ctx, key, loc)
		if err != nil {
			return err
		}
		if meta == nil {
			continue
		}
		item, itemScore := ranking.item(key, meta, auto.has(key))
		*list = append(*list, item)
		if list == &board.automated {
			continue
		}
		board.credit(key, meta, itemScore)
	}
	return nil
}

func (b *searchBoard) fallBack() {
	if len(b.results) > 0 {
		return
	}
	if len(b.automated) > 0 {
		b.results = b.automated
		b.automated = []SearchResultItem{}
		return
	}
	b.results = b.records
	b.records = []SearchResultItem{}
	b.automated = []SearchResultItem{}
}

func (b *searchBoard) topPeople() []SearchPersonSummary {
	people := make([]SearchPersonSummary, 0, len(b.peopleOrder))
	for _, id := range b.peopleOrder {
		people = append(people, *b.tally[id])
	}
	sort.SliceStable(people, func(i, j int) bool {
		if people[i].Messages != people[j].Messages {
			return people[i].Messages > people[j].Messages
		}
		return people[i].BestScore > people[j].BestScore
	})
	if len(people) > 10 {
		people = people[:10]
	}
	return people
}
