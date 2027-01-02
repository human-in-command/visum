//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/core"
)

const (
	searchCandidatesCap    = 200
	searchRecordsCap       = 5
	searchAutomatedCap     = 3
	searchLexicalTripleCap = 3
)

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

func roundSearchScore(score float64) float64 {
	return math.Round(score*10000) / 10000
}

func searchSemanticReason(err error) string {
	text := err.Error()
	runes := []rune(text)
	if len(runes) > 300 {
		text = string(runes[:300])
	}
	return text
}

type searchRequest struct {
	model string
	types []string
	limit int
	words []string
}

func newSearchRequest(opts SearchOptions) (searchRequest, error) {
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
		return searchRequest{}, fmt.Errorf("%w: %s", ErrNoValidSearchType, strings.Join(core.SearchQueryTypes, ","))
	}
	if core.CleanSearchText(opts.Query) == "" {
		return searchRequest{}, ErrEmptySearchQuery
	}
	limit := opts.Limit
	if limit < 1 {
		limit = 10
	}
	return searchRequest{model: model, types: filtered, limit: limit, words: core.UsefulWords(opts.Query)}, nil
}

type searchGround struct {
	admittedSets  map[string]map[int64]bool
	totalMessages int64
	wordCounts    map[string]int64
}

func (d *DB) prepareSearch(ctx context.Context, opts SearchOptions, req searchRequest) (searchGround, error) {
	var ground searchGround
	err := d.readConn(ctx, func(c *sql.Conn) error {
		sets, qerr := d.searchFilterSets(ctx, c, req.types, opts.Since, opts.PersonID)
		if qerr != nil {
			return qerr
		}
		ground.admittedSets = sets
		if qerr := c.QueryRowContext(ctx, "SELECT COUNT(*) AS n FROM message").Scan(&ground.totalMessages); qerr != nil {
			return fmt.Errorf("count the messages: %w", qerr)
		}
		ground.wordCounts = map[string]int64{}
		for _, word := range req.words {
			ground.wordCounts[word] = d.countSearchWordOnConn(ctx, c, word)
		}
		return nil
	})
	if err != nil {
		return searchGround{}, fmt.Errorf("prepare the search: %w", err)
	}
	return ground, nil
}

// An absent or failing embedder, or an empty index, degrades to the lexical answer with its reason:
// a search never fails for the model.
func (d *DB) searchQueryVector(ctx context.Context, opts SearchOptions, model string) ([]float32, *string, error) {
	unavailable := func(reason string) ([]float32, *string, error) {
		return nil, &reason, nil
	}
	if opts.Embedder == nil {
		return unavailable(fmt.Sprintf("no embedder configured: %v", core.ErrEmbedderUnavailable))
	}
	count, err := d.SearchEmbeddingCount(ctx, model)
	if err != nil {
		return nil, nil, err
	}
	if count == 0 {
		return unavailable("the search index is empty for this model")
	}
	vectors, err := opts.Embedder.Embed(ctx,
		[]string{searchTextPrefix(opts.Query, core.MaxSearchChars)}, core.EmbedQuery)
	switch {
	case err != nil:
		return unavailable(searchSemanticReason(err))
	case len(vectors) == 0 || len(vectors[0]) == 0:
		return unavailable(searchSemanticReason(fmt.Errorf("%w: no vector returned", core.ErrEmbedderFailed)))
	default:
		return vectors[0], nil, nil
	}
}

type rankedCosine struct {
	rank  int
	prev  int
	score float64
}

type searchSemantics struct {
	queryVector []float32
	reason      *string
	best        map[core.SearchKey]float64
	rankHead    map[core.SearchKey]int
	rankEntries []rankedCosine
}

func (s *searchSemantics) record(key core.SearchKey, rank int, score float64) {
	prevBest, seen := s.best[key]
	if !seen {
		top := math.Inf(-1)
		if score > top {
			top = score
		}
		s.best[key] = top
		if rank != core.SearchHeadRank || math.IsNaN(score) {
			s.appendRank(key, rank, score)
		}
		return
	}
	if _, hasEntries := s.rankHead[key]; !hasEntries {
		s.appendRank(key, core.SearchHeadRank, prevBest)
	}
	s.appendRank(key, rank, score)
	if score > prevBest {
		s.best[key] = score
	}
}

func (s *searchSemantics) appendRank(key core.SearchKey, rank int, score float64) {
	if s.rankHead == nil {
		s.rankHead = map[core.SearchKey]int{}
	}
	prev, ok := s.rankHead[key]
	if !ok {
		prev = -1
	}
	s.rankHead[key] = len(s.rankEntries)
	s.rankEntries = append(s.rankEntries, rankedCosine{rank: rank, prev: prev, score: score})
}

func (s searchSemantics) cosinesInto(key core.SearchKey, scratch map[int]float64) map[int]float64 {
	clear(scratch)
	if head, ok := s.rankHead[key]; ok {
		for idx := head; idx >= 0; idx = s.rankEntries[idx].prev {
			entry := s.rankEntries[idx]
			if _, seen := scratch[entry.rank]; !seen {
				scratch[entry.rank] = entry.score
			}
		}
		return scratch
	}
	if score, ok := s.best[key]; ok {
		scratch[core.SearchHeadRank] = score
		return scratch
	}
	return nil
}

func (d *DB) searchSemantics(ctx context.Context, opts SearchOptions, req searchRequest,
	admitted func(core.SearchKey) bool) (searchSemantics, error) {
	queryVector, reason, err := d.searchQueryVector(ctx, opts, req.model)
	if err != nil {
		return searchSemantics{}, err
	}
	out := searchSemantics{
		queryVector: queryVector,
		reason:      reason,
		best:        map[core.SearchKey]float64{},
	}
	if queryVector == nil {
		return out, nil
	}
	err = d.StreamSearchEmbeddingRows(ctx, req.model, req.types,
		func(key core.SearchKey, rank int, raw []byte) error {
			if !admitted(key) {
				return nil
			}
			score, derr := core.DotProductBytes(queryVector, raw)
			if derr != nil {
				return fmt.Errorf("decode the vector of %s %d: %w", key.Table, key.ID, derr)
			}
			out.record(key, rank, score)
			return nil
		})
	if err != nil {
		return searchSemantics{}, err
	}
	return out, nil
}

func (d *DB) Search(ctx context.Context, opts SearchOptions) (SearchAnswer, error) {
	req, err := newSearchRequest(opts)
	if err != nil {
		return SearchAnswer{}, err
	}
	ground, err := d.prepareSearch(ctx, opts, req)
	if err != nil {
		return SearchAnswer{}, err
	}
	admitted := func(key core.SearchKey) bool {
		if opts.Exclude[key] {
			return false
		}
		if len(ground.admittedSets) == 0 {
			return true
		}
		return ground.admittedSets[key.Table][key.ID]
	}
	weights := core.WordWeights(ground.wordCounts, ground.totalMessages)
	weighted := core.NewWeightedWordsOrdered(req.words, weights, false)

	semantics, err := d.searchSemantics(ctx, opts, req, admitted)
	if err != nil {
		return SearchAnswer{}, err
	}
	auto, err := d.searchAutomatedSet(ctx, opts.WithAutomated)
	if err != nil {
		return SearchAnswer{}, err
	}
	docs, err := d.searchCandidateDocuments(ctx, opts.Query, req.types, semantics, auto, admitted)
	if err != nil {
		return SearchAnswer{}, err
	}

	ranking := rankSearchDocuments(docs, semantics, weighted)
	messageAsked := containsString(req.types, "message")
	board := newSearchBoard(messageAsked && !opts.Mixed, req.limit)
	if err := d.fillSearchBoard(ctx, board, ranking, auto, opts.Location); err != nil {
		return SearchAnswer{}, err
	}
	board.fallBack()

	demoted := 0
	if !opts.WithAutomated {
		if messageAsked {
			demoted += len(auto.messages)
		}
		if containsString(req.types, "personne") {
			demoted += len(auto.people)
		}
	}
	answer := SearchAnswer{
		QueryChars: utf8.RuneCountInString(opts.Query),
		Types:      req.types,
		Results:    board.results,
		Records:    board.records,
		Automated:  board.automated,
		People:     board.topPeople(),
		Measures: SearchMeasures{
			RankedCandidates:        len(docs),
			DemotedAutomatedSenders: demoted,
		},
		Indicative: true,
		Semantic:   "available",
	}
	if semantics.reason != nil {
		answer.Semantic = "unavailable"
		answer.SemanticReason = semantics.reason
	}
	return answer, nil
}

func bestValues(best map[core.SearchKey]float64) []float64 {
	values := make([]float64, 0, len(best))
	for _, score := range best {
		values = append(values, score)
	}
	return values
}
