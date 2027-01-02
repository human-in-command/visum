package core

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strconv"
)

const searchHashScratchCap = 64 * 1024

type SearchTypeSummary struct {
	Documents int
	Indexed   int
	Pending   int
}

type SearchStateSummary struct {
	Documents         int
	Indexed           int
	Pending           int
	ToSplit           int
	ModifiedToReindex int
	Orphans           int
	ByType            map[string]SearchTypeSummary
	ByTypeOrder       []string
}

type SearchStateCensus struct {
	existing map[SearchKey]string
	splits   map[SearchKey]string
	summary  SearchStateSummary
	scratch  []byte
}

func NewSearchStateCensus(existing, splits map[SearchKey]string) *SearchStateCensus {
	return &SearchStateCensus{
		existing: existing,
		splits:   splits,
		summary: SearchStateSummary{
			ByType:      map[string]SearchTypeSummary{},
			ByTypeOrder: []string{},
		},
	}
}

func (c *SearchStateCensus) AddDocument(doc IndexedDocument) {
	key := SearchKey{Table: doc.Table, ID: doc.ID}
	existingHash, has := c.existing[key]
	if has {
		delete(c.existing, key)
	}
	switch IndexingDecision(existingHash, has, doc.Hash) {
	case IndexingNew:
		c.record(doc.Table, true, false, false)
	case IndexingModified:
		c.record(doc.Table, true, true, false)
	case IndexingUnchanged:
		c.record(doc.Table, false, false, c.splits[key] != doc.Source)
	}
}

func (c *SearchStateCensus) AddMessage(id int64, subject, bodyText string) {
	body := StripBanner(bodyText)
	text, ok := indexedHead(messageHeadPieces(subject, body), MaxSearchChars)
	if !ok {
		return
	}
	key := SearchKey{Table: "message", ID: id}
	existingHash, has := c.existing[key]
	if !has {
		c.record("message", true, false, false)
		return
	}
	delete(c.existing, key)
	var headHex [sha256.Size * 2]byte
	c.scratch = hashTextHexInto(c.scratch, text, &headHex)
	if string(headHex[:]) != existingHash {
		c.record("message", true, true, false)
		return
	}
	var sourceHex [sha256.Size * 2]byte
	c.scratch = hashSourceHexInto(c.scratch, CleanSearchText(subject), body, &sourceHex)
	c.record("message", false, false, c.splits[key] != string(sourceHex[:]))
}

func (c *SearchStateCensus) record(table string, pending, modified, needsSplit bool) {
	c.summary.Documents++
	if pending {
		c.summary.Pending++
	}
	if modified {
		c.summary.ModifiedToReindex++
	}
	if needsSplit {
		c.summary.ToSplit++
	}
	entry, seen := c.summary.ByType[table]
	if !seen {
		c.summary.ByTypeOrder = append(c.summary.ByTypeOrder, table)
	}
	entry.Documents++
	if pending {
		entry.Pending++
	}
	c.summary.ByType[table] = entry
}

func (c *SearchStateCensus) Finish() SearchStateSummary {
	c.summary.Indexed = c.summary.Documents - c.summary.Pending
	c.summary.Orphans = len(c.existing)
	for table, entry := range c.summary.ByType {
		entry.Indexed = entry.Documents - entry.Pending
		c.summary.ByType[table] = entry
	}
	return c.summary
}

type SearchIndexPlan struct {
	DocCount int
	ToDo     []IndexedDocument
	ToSplit  []IndexedDocument
	Counts   IndexingCounts
	Orphans  []SearchKey
	Lost     []SearchKey
	Splits   map[SearchKey]string
}

type indexedMessageOrder struct {
	slot          int
	id            int64
	receivedAt    string
	hasReceivedAt bool
}

type SearchIndexPlanner struct {
	existing   map[SearchKey]string
	splits     map[SearchKey]string
	todoSplits map[SearchKey]string
	docCount   int
	counts     IndexingCounts
	modified   []IndexedDocument
	fresh      []IndexedDocument
	toSplit    []IndexedDocument
	modOrder   []indexedMessageOrder
	freshOrder []indexedMessageOrder
	splitOrder []indexedMessageOrder
	scratch    []byte
}

func NewSearchIndexPlanner(existing, splits map[SearchKey]string) *SearchIndexPlanner {
	return &SearchIndexPlanner{
		existing:   existing,
		splits:     splits,
		todoSplits: map[SearchKey]string{},
		modified:   []IndexedDocument{},
		fresh:      []IndexedDocument{},
		toSplit:    []IndexedDocument{},
	}
}

func (p *SearchIndexPlanner) AddDocument(doc IndexedDocument) {
	p.docCount++
	key := SearchKey{Table: doc.Table, ID: doc.ID}
	existingHash, has := p.existing[key]
	if has {
		delete(p.existing, key)
	}
	splitSource, hasSplit := p.splits[key]
	if hasSplit {
		delete(p.splits, key)
	}
	switch IndexingDecision(existingHash, has, doc.Hash) {
	case IndexingNew:
		p.counts.New++
		if hasSplit {
			p.todoSplits[key] = splitSource
		}
		p.fresh = append(p.fresh, doc)
	case IndexingModified:
		p.counts.Modified++
		if hasSplit {
			p.todoSplits[key] = splitSource
		}
		p.modified = append(p.modified, doc)
	case IndexingUnchanged:
		p.counts.Unchanged++
		if splitSource != doc.Source {
			p.toSplit = append(p.toSplit, doc)
		}
	}
}

func (p *SearchIndexPlanner) AddMessage(id int64, subject, bodyText string) {
	p.addMessage(id, "", false, false, subject, bodyText)
}

func (p *SearchIndexPlanner) AddMessageAt(id int64, receivedAt string, hasReceivedAt bool, subject, bodyText string) {
	p.addMessage(id, receivedAt, hasReceivedAt, true, subject, bodyText)
}

func (p *SearchIndexPlanner) addMessage(id int64, receivedAt string, hasReceivedAt, trackOrder bool, subject, bodyText string) {
	body := StripBanner(bodyText)
	text, ok := indexedHead(messageHeadPieces(subject, body), MaxSearchChars)
	if !ok {
		return
	}
	p.docCount++
	key := SearchKey{Table: "message", ID: id}
	existingHash, has := p.existing[key]
	if has {
		delete(p.existing, key)
	}
	splitSource, hasSplit := p.splits[key]
	if hasSplit {
		delete(p.splits, key)
	}
	var headHex [sha256.Size * 2]byte
	p.scratch = hashTextHexInto(p.scratch, text, &headHex)
	cleanTitle := CleanSearchText(subject)
	var sourceHex [sha256.Size * 2]byte
	p.scratch = hashSourceHexInto(p.scratch, cleanTitle, body, &sourceHex)
	if has && existingHash == string(headHex[:]) {
		p.counts.Unchanged++
		if splitSource != string(sourceHex[:]) {
			if trackOrder {
				p.splitOrder = append(p.splitOrder, indexedMessageOrder{
					slot: len(p.toSplit), id: id, receivedAt: receivedAt, hasReceivedAt: hasReceivedAt,
				})
			}
			p.toSplit = append(p.toSplit, IndexedDocument{
				Table: "message", ID: id, Text: text, Hash: string(headHex[:]),
				Title: cleanTitle, Body: body, Source: string(sourceHex[:]),
			})
		}
		return
	}
	doc := IndexedDocument{
		Table: "message", ID: id, Text: text, Hash: string(headHex[:]),
		Title: cleanTitle, Body: body, Source: string(sourceHex[:]),
	}
	if hasSplit {
		p.todoSplits[key] = splitSource
	}
	if has {
		p.counts.Modified++
		if trackOrder {
			p.modOrder = append(p.modOrder, indexedMessageOrder{
				slot: len(p.modified), id: id, receivedAt: receivedAt, hasReceivedAt: hasReceivedAt,
			})
		}
		p.modified = append(p.modified, doc)
		return
	}
	p.counts.New++
	if trackOrder {
		p.freshOrder = append(p.freshOrder, indexedMessageOrder{
			slot: len(p.fresh), id: id, receivedAt: receivedAt, hasReceivedAt: hasReceivedAt,
		})
	}
	p.fresh = append(p.fresh, doc)
}

func sortPlannerMessages(docs []IndexedDocument, entries []indexedMessageOrder) {
	if len(entries) < 2 {
		return
	}
	slots := make([]int, len(entries))
	orig := make([]IndexedDocument, len(entries))
	for i := range entries {
		slots[i] = entries[i].slot
		orig[i] = docs[entries[i].slot]
		entries[i].slot = i
	}
	sort.Slice(entries, func(i, j int) bool {
		a, b := &entries[i], &entries[j]
		if a.hasReceivedAt != b.hasReceivedAt {
			return a.hasReceivedAt
		}
		if a.hasReceivedAt && a.receivedAt != b.receivedAt {
			return a.receivedAt > b.receivedAt
		}
		return a.id > b.id
	})
	for i, slot := range slots {
		docs[slot] = orig[entries[i].slot]
	}
}

func (p *SearchIndexPlanner) Finish() SearchIndexPlan {
	sortPlannerMessages(p.modified, p.modOrder)
	sortPlannerMessages(p.fresh, p.freshOrder)
	sortPlannerMessages(p.toSplit, p.splitOrder)
	orphans := sortedSearchKeys(p.existing)
	lost := make([]SearchKey, 0, len(orphans)+len(p.splits))
	lost = append(lost, orphans...)
	for key := range p.splits {
		if _, inExisting := p.existing[key]; !inExisting {
			lost = append(lost, key)
		}
	}
	sortSearchKeys(lost)
	toDo := make([]IndexedDocument, 0, len(p.modified)+len(p.fresh))
	toDo = append(toDo, p.modified...)
	toDo = append(toDo, p.fresh...)
	return SearchIndexPlan{
		DocCount: p.docCount,
		ToDo:     toDo,
		ToSplit:  p.toSplit,
		Counts:   p.counts,
		Orphans:  orphans,
		Lost:     lost,
		Splits:   p.todoSplits,
	}
}

func hashTextHexInto(scratch []byte, text string, dst *[sha256.Size * 2]byte) []byte {
	scratch = append(scratch[:0], text...)
	sum := sha256.Sum256(scratch)
	hex.Encode(dst[:], sum[:])
	if cap(scratch) > searchHashScratchCap {
		return nil
	}
	return scratch
}

func hashSourceHexInto(scratch []byte, cleanTitle, body string, dst *[sha256.Size * 2]byte) []byte {
	scratch = strconv.AppendInt(scratch[:0], int64(PassageVersion), 10)
	scratch = append(scratch, '\n')
	scratch = append(scratch, cleanTitle...)
	scratch = append(scratch, '\n')
	scratch = append(scratch, body...)
	sum := sha256.Sum256(scratch)
	hex.Encode(dst[:], sum[:])
	if cap(scratch) > searchHashScratchCap {
		return nil
	}
	return scratch
}

func sortedSearchKeys(keys map[SearchKey]string) []SearchKey {
	out := make([]SearchKey, 0, len(keys))
	for key := range keys {
		out = append(out, key)
	}
	sortSearchKeys(out)
	return out
}

func sortSearchKeys(keys []SearchKey) {
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].Table != keys[j].Table {
			return keys[i].Table < keys[j].Table
		}
		return keys[i].ID < keys[j].ID
	})
}
