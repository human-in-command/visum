// The hybrid search itself (ported from `chercher` of `assistant/services_recherche.py`, read-only
// side): the question embedded when an embedder stands, the stored vectors scored against it, the words
// of the question weighed, one score per object — its best passage by meaning and by words — then the
// messages first, the other records apart, the automated messages apart. An absent or failing embedder,
// or an empty index, degrades to the lexical FTS5 answer alone, marked unavailable with its reason: a
// search never fails for the model. Indicative only: it decides nothing and writes nothing.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/core"
)

// The candidate and display caps of the reference of the reference.
const (
	searchCandidatesCap    = 200
	searchRecordsCap       = 5
	searchAutomatedCap     = 3
	searchLexicalTripleCap = 3
)

// searchDocTexts is {rank: text} of the passages of a document, the head under SearchHeadRank
// (`_textes` of the reference): the passages that hold a vector, or all of them when the object has none
// yet.
func searchDocTexts(doc core.IndexedDocument, cosines map[int]float64) map[int]string {
	out := map[int]string{core.SearchHeadRank: doc.Text}
	vectored := map[int]bool{}
	for rank := range cosines {
		if rank != core.SearchHeadRank {
			vectored[rank] = true
		}
	}
	for i, passage := range core.PassageTexts(doc) {
		if len(vectored) == 0 || vectored[i] {
			out[i] = core.PassageText(doc.Title, passage)
		}
	}
	return out
}

// roundSearchScore rounds a score to four decimals, as the reference answers it.
func roundSearchScore(score float64) float64 {
	return math.Round(score*10000) / 10000
}

// searchSemanticReason truncates an embedder failure the way the reference caps its reasons.
func searchSemanticReason(err error) string {
	text := err.Error()
	runes := []rune(text)
	if len(runes) > 300 {
		text = string(runes[:300])
	}
	return text
}

// Search runs one hybrid search, read only. See SearchOptions for the knobs and SearchAnswer for the
// answer: results (messages first), records apart, automated messages apart, the people tally, and the
// semantic mark. A query that cleans to nothing, or no valid type, is refused.
func (d *DB) Search(ctx context.Context, opts SearchOptions) (SearchAnswer, error) {
	model := opts.Model
	if model == "" {
		model = core.DefaultSearchModel
	}
	types := opts.Types
	if len(types) == 0 {
		types = core.SearchQueryTypes
	}
	filtered := make([]string, 0, len(types))
	for _, table := range types {
		if containsString(core.SearchQueryTypes, table) {
			filtered = append(filtered, table)
		}
	}
	if len(filtered) == 0 {
		return SearchAnswer{}, fmt.Errorf("%w: %s", ErrNoValidSearchType, strings.Join(core.SearchQueryTypes, ","))
	}
	types = filtered
	if core.CleanSearchText(opts.Query) == "" {
		return SearchAnswer{}, ErrEmptySearchQuery
	}
	limit := opts.Limit
	if limit < 1 {
		limit = 10
	}

	// The admitted sets of the date and person filters, and the word weights, read first.
	var admittedSets map[string]map[int64]bool
	var totalMessages int64
	var wordCounts map[string]int64
	words := core.UsefulWords(opts.Query)
	err := d.readConn(ctx, func(c *sql.Conn) error {
		sets, qerr := d.searchFilterSets(ctx, c, types, opts.Since, opts.PersonID)
		if qerr != nil {
			return qerr
		}
		admittedSets = sets
		if qerr := c.QueryRowContext(ctx, "SELECT COUNT(*) AS n FROM message").Scan(&totalMessages); qerr != nil {
			return fmt.Errorf("count the messages: %w", qerr)
		}
		wordCounts = map[string]int64{}
		for _, word := range words {
			var count int64
			if qerr := c.QueryRowContext(ctx,
				"SELECT COUNT(*) FROM "+d.messageFTS()+" WHERE message_fts MATCH ?",
				core.LexicalQuery([]string{word})).Scan(&count); qerr != nil {
				count = 0
			}
			wordCounts[word] = count
		}
		return nil
	})
	if err != nil {
		return SearchAnswer{}, fmt.Errorf("prepare the search: %w", err)
	}
	admitted := func(key core.SearchKey) bool {
		if opts.Exclude[key] {
			return false
		}
		if len(admittedSets) == 0 {
			return true
		}
		return admittedSets[key.Table][key.ID]
	}
	weighted := core.NewWeightedWordsOrdered(words, core.WordWeights(wordCounts, totalMessages), false)

	// The semantic side: an absent embedder, an empty index, or a failed embedding each degrade to the
	// lexical answer with their reason, never to an error.
	var queryVector []float32
	var failure string
	hasFailure := false
	if opts.Embedder == nil {
		failure = fmt.Sprintf("no embedder configured: %v", core.ErrEmbedderUnavailable)
		hasFailure = true
	} else {
		count, qerr := d.SearchEmbeddingCount(ctx, model)
		if qerr != nil {
			return SearchAnswer{}, qerr
		}
		if count == 0 {
			failure = "the search index is empty for this model"
			hasFailure = true
		} else {
			vectors, qerr := opts.Embedder.Embed(ctx,
				[]string{searchTextPrefix(opts.Query, core.MaxSearchChars)}, core.EmbedQuery)
			switch {
			case qerr != nil:
				failure = searchSemanticReason(qerr)
				hasFailure = true
			case len(vectors) == 0 || len(vectors[0]) == 0:
				failure = searchSemanticReason(fmt.Errorf("%w: no vector returned", core.ErrEmbedderFailed))
				hasFailure = true
			default:
				queryVector = vectors[0]
			}
		}
	}

	// The stored vectors of the asked types, admitted ones only, against the question.
	var cosines map[core.SearchKey]map[int]float64
	best := map[core.SearchKey]float64{}
	if queryVector != nil {
		rows, qerr := d.SearchEmbeddingRows(ctx, model, types)
		if qerr != nil {
			return SearchAnswer{}, qerr
		}
		kept := make([]core.VectorRow, 0, len(rows))
		for _, row := range rows {
			if admitted(row.Key) {
				kept = append(kept, row)
			}
		}
		scores, qerr := core.CosineScores(queryVector, kept)
		if qerr != nil {
			return SearchAnswer{}, qerr
		}
		cosines = scores
		for key, perRank := range scores {
			top := math.Inf(-1)
			for _, score := range perRank {
				if score > top {
					top = score
				}
			}
			best[key] = top
		}
	}
	if cosines == nil {
		cosines = map[core.SearchKey]map[int]float64{}
	}

	// The automated senders demoted, unless asked to keep them in place.
	autoMessages := map[int64]bool{}
	autoPeople := map[int64]bool{}
	if !opts.WithAutomated {
		var qerr error
		autoMessages, autoPeople, qerr = d.SearchAutomatedIDs(ctx)
		if qerr != nil {
			return SearchAnswer{}, qerr
		}
	}
	inAuto := func(key core.SearchKey) bool {
		if key.Table == "message" {
			return autoMessages[key.ID]
		}
		if key.Table == "personne" {
			return autoPeople[key.ID]
		}
		return false
	}
	factor := func(key core.SearchKey) float64 {
		if inAuto(key) {
			return core.AutomatedFactor
		}
		return 1
	}

	// The documents to score: every admitted record of the non-message types, and the candidate
	// messages — the best semantic ones (automated apart), then the lexical ones.
	docs := map[core.SearchKey]core.IndexedDocument{}
	candidateIDs := map[int64]bool{}
	messageAsked := containsString(types, "message")
	if messageAsked && queryVector != nil {
		orderedMessages := map[core.SearchKey]float64{}
		for key, score := range best {
			if key.Table == "message" {
				orderedMessages[key] = score
			}
		}
		ranked := core.OrderScores(orderedMessages, -1, nil)
		keptCount := map[bool]int{}
		for _, scored := range ranked {
			auto := inAuto(scored.Key)
			if keptCount[auto] >= searchCandidatesCap {
				continue
			}
			keptCount[auto]++
			candidateIDs[scored.Key.ID] = true
		}
	}
	if messageAsked {
		keys, qerr := d.SearchLexical(ctx, opts.Query, searchCandidatesCap*searchLexicalTripleCap)
		if qerr != nil {
			return SearchAnswer{}, qerr
		}
		for _, key := range keys {
			if admitted(key) {
				candidateIDs[key.ID] = true
			}
		}
	}
	ficheTypes := make([]string, 0, len(types))
	for _, table := range types {
		if table != "message" {
			ficheTypes = append(ficheTypes, table)
		}
	}
	err = d.readConn(ctx, func(c *sql.Conn) error {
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
		return SearchAnswer{}, fmt.Errorf("read the search documents: %w", err)
	}

	// One score per object: its best passage by meaning and by the words it holds.
	scale := core.ScaleOfCosines(bestValues(best))
	notes := map[core.SearchKey]float64{}
	ranks := map[core.SearchKey]int{}
	byWords := map[core.SearchKey]bool{}
	for key, doc := range docs {
		var texts map[int]string
		if weighted.Part(core.FullDocumentText(doc)) > 0 {
			byWords[key] = true
			texts = searchDocTexts(doc, cosines[key])
		}
		note, rank, _ := core.ScoreObject(cosines[key], texts, weighted, scale)
		if note > 0 {
			notes[key] = note
			ranks[key] = rank
		}
	}

	// The ranked answer: messages first; the records and the automated messages apart when messages
	// were asked for.
	separate := messageAsked && !opts.Mixed
	results := []SearchResultItem{}
	records := []SearchResultItem{}
	automated := []SearchResultItem{}
	peopleOrder := []int64{}
	tally := map[int64]*SearchPersonSummary{}
	credit := func(id int64, name *string, score float64, card bool) {
		entry, seen := tally[id]
		if !seen {
			entry = &SearchPersonSummary{PersonID: id, Name: name}
			tally[id] = entry
			peopleOrder = append(peopleOrder, id)
		}
		if card {
			entry.Card = true
		}
		if score > entry.BestScore {
			entry.BestScore = score
		}
	}
	for _, scored := range core.OrderScores(notes, len(notes), factor) {
		key := scored.Key
		var list *[]SearchResultItem
		place := limit
		switch {
		case separate && key.Table != "message":
			list = &records
			place = searchRecordsCap
		case separate && inAuto(key):
			list = &automated
			place = searchAutomatedCap
		default:
			list = &results
		}
		if len(*list) >= place {
			continue
		}
		meta, qerr := d.SearchMeta(ctx, key, opts.Location)
		if qerr != nil {
			return SearchAnswer{}, qerr
		}
		if meta == nil {
			continue
		}
		item := SearchResultItem{
			Type:       key.Table,
			ID:         key.ID,
			Lexical:    byWords[key],
			Automated:  inAuto(key),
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
			Link:       meta.Link,
		}
		var itemScore float64
		if score, present := best[key]; present {
			rounded := roundSearchScore(score)
			item.Score = &rounded
			itemScore = rounded
		}
		// The passage that answers best speaks in the excerpt, secrets hidden.
		if excerpt := searchPassageExcerpt(docs[key], ranks[key]); excerpt != "" {
			item.Excerpt = &excerpt
		} else {
			item.Excerpt = meta.Excerpt
		}
		*list = append(*list, item)
		if list == &automated {
			continue
		}
		switch key.Table {
		case "message":
			for _, who := range meta.interlocutors {
				entry, seen := tally[who.ID]
				if !seen {
					entry = &SearchPersonSummary{PersonID: who.ID, Name: who.Name}
					tally[who.ID] = entry
					peopleOrder = append(peopleOrder, who.ID)
				}
				entry.Messages++
				if itemScore > entry.BestScore {
					entry.BestScore = itemScore
				}
			}
		case "personne":
			credit(key.ID, meta.Person, itemScore, true)
		}
	}
	// Nothing but these: they are the answer.
	if len(results) == 0 {
		if len(automated) > 0 {
			results = automated
			automated = []SearchResultItem{}
		} else {
			results = records
			records = []SearchResultItem{}
			automated = []SearchResultItem{}
		}
	}
	people := make([]SearchPersonSummary, 0, len(peopleOrder))
	for _, id := range peopleOrder {
		people = append(people, *tally[id])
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
	demoted := 0
	if !opts.WithAutomated {
		if messageAsked {
			demoted += len(autoMessages)
		}
		if containsString(types, "personne") {
			demoted += len(autoPeople)
		}
	}
	answer := SearchAnswer{
		QueryChars: utf8.RuneCountInString(opts.Query),
		Types:      types,
		Results:    results,
		Records:    records,
		Automated:  automated,
		People:     people,
		Measures: SearchMeasures{
			RankedCandidates:        len(docs),
			DemotedAutomatedSenders: demoted,
		},
		Indicative: true,
		Semantic:   "available",
	}
	if hasFailure {
		answer.Semantic = "unavailable"
		reason := failure
		answer.SemanticReason = &reason
	}
	return answer, nil
}

// bestValues is the best cosine of each key, for the scale of the question.
func bestValues(best map[core.SearchKey]float64) []float64 {
	values := make([]float64, 0, len(best))
	for _, score := range best {
		values = append(values, score)
	}
	return values
}
