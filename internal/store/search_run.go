//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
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
	scopeExcludes map[core.SearchKey]bool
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
		if opts.Scope != nil {
			excluded, qerr := loadScopeFicheExclusionsOnConn(ctx, c, opts.Scope, req.types)
			if qerr != nil {
				return qerr
			}
			ground.scopeExcludes = excluded
		}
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
	queryVector    []float32
	reason         *string
	best           map[core.SearchKey]float64
	rankHead       map[core.SearchKey]int
	rankEntries    []rankedCosine
	excludedMsgs   map[int64]bool
	hasExcludedMap bool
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
	visit := func(key core.SearchKey, rank int, raw []byte) error {
		if !admitted(key) {
			return nil
		}
		score, derr := core.DotProductBytes(queryVector, raw)
		if derr != nil {
			return fmt.Errorf("decode the vector of %s %d: %w", key.Table, key.ID, derr)
		}
		out.record(key, rank, score)
		return nil
	}
	if opts.Scope != nil && containsString(req.types, "message") {
		out.hasExcludedMap, out.excludedMsgs, err = d.streamScopedEmbeddingRows(ctx, req.model, req.types, opts.Scope, visit)
	} else {
		err = d.StreamSearchEmbeddingRows(ctx, req.model, req.types, visit)
	}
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
		if opts.Exclude[key] || ground.scopeExcludes[key] {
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
	var docs map[core.SearchKey]core.IndexedDocument
	if opts.Scope != nil && containsString(req.types, "message") {
		docs, err = d.searchScopedCandidateDocuments(ctx, opts.Query, req.types, semantics, auto, opts.Scope, admitted)
	} else {
		docs, err = d.searchCandidateDocuments(ctx, opts.Query, req.types, semantics, auto, admitted)
	}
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

const scopeChannelTable = "temp.visum_scope_channel"

func (d *DB) streamScopedEmbeddingRows(ctx context.Context, model string, tables []string, scope *SearchScope,
	visit func(key core.SearchKey, rank int, vector []byte) error) (bool, map[int64]bool, error) {
	if len(tables) == 0 {
		return false, nil, nil
	}
	baseArgs := make([]any, 0, len(tables)+1)
	baseArgs = append(baseArgs, model)
	for _, table := range tables {
		baseArgs = append(baseArgs, table)
	}
	reachClause := d.reachEmbeddingExclusionSQL(tables)
	var useMap bool
	var excludedMsgs map[int64]bool
	err := d.readConn(ctx, func(c *sql.Conn) error {
		hasSealed, qerr := hasSealedPersonsOnConn(ctx, c)
		if qerr != nil {
			return qerr
		}
		if useMap, excludedMsgs, qerr = scopeSmallMessageExcludeOnConn(ctx, c, scope); qerr != nil {
			return qerr
		}
		var scopeClause string
		var scopeArgs []any
		effectiveVisit := visit
		if useMap {
			if len(excludedMsgs) > 0 {
				effectiveVisit = func(key core.SearchKey, rank int, vector []byte) error {
					if key.Table == "message" && excludedMsgs[key.ID] {
						return nil
					}
					return visit(key, rank, vector)
				}
			}
		} else if scopeClause, scopeArgs, qerr = prepareScopeEmbeddingFilterOnConn(ctx, c, scope); qerr != nil {
			return qerr
		}
		args := append(append([]any(nil), baseArgs...), scopeArgs...)
		query := "SELECT objet_table, objet_id, %s AS rang, vecteur FROM %s WHERE modele=? AND objet_table IN (%s)" +
			searchEmbeddingSealedExclusionFor(tables, hasSealed) + reachClause + scopeClause
		for _, spec := range []struct{ rang, table string }{{"NULL", "embedding"}, {"rang", "embedding_passage"}} {
			if qerr := streamVectorRows(ctx, c,
				fmt.Sprintf(query, spec.rang, spec.table, placeHolders(len(tables))), args, effectiveVisit); qerr != nil {
				return qerr
			}
		}
		return nil
	})
	if err != nil {
		return false, nil, fmt.Errorf("read the embedding vectors: %w", err)
	}
	return useMap, excludedMsgs, nil
}

func scopeSmallMessageExcludeOnConn(ctx context.Context, c *sql.Conn, scope *SearchScope) (bool, map[int64]bool, error) {
	switch scope.kind {
	case searchScopeBriefSpace:
		return briefSpaceSmallExcludeOnConn(ctx, c, scope.spaceID)
	case searchScopeHiddenChannels:
		return hiddenChannelsSmallExcludeOnConn(ctx, c, scope)
	case searchScopeFilterChannels:
		var total int
		if err := c.QueryRowContext(ctx, "SELECT COUNT(*) FROM canal").Scan(&total); err != nil {
			return false, nil, err
		}
		if len(scope.channels) == 0 || len(scope.channels)*2 < total {
			return false, nil, nil
		}
		excluded := map[int64]bool{}
		err := scanChannelFilteredIDsOnConn(ctx, c, "SELECT id, canal_id FROM message", nil,
			func(cid sql.NullInt64) bool { return !cid.Valid || !scope.channels[cid.Int64] },
			func(id int64) { excluded[id] = true })
		return true, excluded, err
	default:
		return true, nil, nil
	}
}

func (d *DB) searchScopedCandidateDocuments(ctx context.Context, query string, types []string, semantics searchSemantics,
	auto searchAutomatedSet, scope *SearchScope, admitted func(core.SearchKey) bool) (map[core.SearchKey]core.IndexedDocument, error) {
	candidateIDs := semanticMessageCandidateIDs(semantics, auto)
	ficheTypes := make([]string, 0, len(types))
	for _, table := range types {
		if table != "message" {
			ficheTypes = append(ficheTypes, table)
		}
	}
	docs := map[core.SearchKey]core.IndexedDocument{}
	words := core.UsefulWords(query)
	err := d.readConn(ctx, func(c *sql.Conn) error {
		hasPendingLexical, qerr := d.collectScopedLexicalCandidatesOnConn(ctx, c, words, semantics, admitted, candidateIDs)
		if qerr != nil {
			return qerr
		}
		fiches, qerr := d.loadSearchFicheDocuments(ctx, c, ficheTypes, admitted)
		if qerr != nil {
			return qerr
		}
		for key, doc := range fiches {
			docs[key] = doc
		}
		return d.loadScopedCandidateMessagesOnConn(ctx, c, candidateIDs, hasPendingLexical, scope, docs)
	})
	if err != nil {
		return nil, fmt.Errorf("read the search documents: %w", err)
	}
	return docs, nil
}

func (d *DB) collectScopedLexicalCandidatesOnConn(ctx context.Context, c *sql.Conn, words []string,
	semantics searchSemantics, admitted func(core.SearchKey) bool, candidateIDs map[int64]bool) (bool, error) {
	if len(words) == 0 {
		return false, nil
	}
	keys, err := d.searchLexicalOnConn(ctx, c, words, searchCandidatesCap*searchLexicalTripleCap)
	if err != nil {
		return false, err
	}
	hasPending := false
	for _, key := range keys {
		if candidateIDs[key.ID] || !admitted(key) {
			continue
		}
		if semantics.hasExcludedMap {
			if !semantics.excludedMsgs[key.ID] {
				candidateIDs[key.ID] = true
			}
			continue
		}
		candidateIDs[key.ID] = true
		hasPending = true
	}
	return hasPending, nil
}

func (d *DB) loadScopedCandidateMessagesOnConn(ctx context.Context, c *sql.Conn, candidateIDs map[int64]bool,
	hasPendingLexical bool, scope *SearchScope, docs map[core.SearchKey]core.IndexedDocument) error {
	if len(candidateIDs) == 0 {
		return nil
	}
	var messages map[core.SearchKey]core.IndexedDocument
	var err error
	if hasPendingLexical {
		messages, err = loadScopedMessageDocumentsOnConn(ctx, c, candidateIDs, scope)
	} else {
		messages, err = d.loadSearchMessageDocuments(ctx, c, candidateIDs)
	}
	if err != nil {
		return err
	}
	for key, doc := range messages {
		docs[key] = doc
	}
	return nil
}

func semanticMessageCandidateIDs(semantics searchSemantics, auto searchAutomatedSet) map[int64]bool {
	candidateIDs := map[int64]bool{}
	if semantics.queryVector == nil {
		return candidateIDs
	}
	ordered := map[core.SearchKey]float64{}
	for key, score := range semantics.best {
		if key.Table == "message" {
			ordered[key] = score
		}
	}
	kept := map[bool]int{}
	for _, scored := range core.OrderScores(ordered, -1, nil) {
		isAuto := auto.has(scored.Key)
		if kept[isAuto] >= searchCandidatesCap {
			continue
		}
		kept[isAuto]++
		candidateIDs[scored.Key.ID] = true
	}
	return candidateIDs
}

func loadScopedMessageDocumentsOnConn(ctx context.Context, c *sql.Conn, ids map[int64]bool,
	scope *SearchScope) (map[core.SearchKey]core.IndexedDocument, error) {
	if scope.kind == searchScopeFilterChannels && len(scope.channels) == 0 {
		return map[core.SearchKey]core.IndexedDocument{}, nil
	}
	var sqlChans []int64
	if (scope.kind == searchScopeFilterChannels || scope.kind == searchScopeHiddenChannels) &&
		len(scope.channels) <= searchScopeSQLFilterLimit {
		sqlChans = sortedMapIDs(scope.channels)
	}
	sorted := sortedInt64Keys(ids)
	out := map[core.SearchKey]core.IndexedDocument{}
	for _, chunk := range core.ChunkSlice(sorted, searchScopeSQLFilterLimit) {
		var query string
		var args []any
		var keep func(sql.NullInt64) bool
		switch scope.kind {
		case searchScopeBriefSpace:
			query = "SELECT m.id, c.espace_id, m.objet, m.corps_texte FROM message m " +
				"LEFT JOIN canal c ON c.id=m.canal_id WHERE m.id IN (" + placeHolders(len(chunk)) +
				") AND " + unsealedMessageCondition("m") + " AND (c.id IS NULL OR c.espace_id=?)"
			args = append(intArgs(chunk), scope.spaceID)
		case searchScopeFilterChannels:
			query = "SELECT id, canal_id, objet, corps_texte FROM message WHERE id IN (" +
				placeHolders(len(chunk)) + ") AND " + unsealedMessageCondition("message")
			args = intArgs(chunk)
			if len(sqlChans) > 0 {
				query += " AND canal_id IN (" + placeHolders(len(sqlChans)) + ")"
				args = append(args, intArgs(sqlChans)...)
			} else {
				keep = func(cid sql.NullInt64) bool { return cid.Valid && scope.channels[cid.Int64] }
			}
		case searchScopeHiddenChannels:
			query = "SELECT id, canal_id, objet, corps_texte FROM message WHERE id IN (" +
				placeHolders(len(chunk)) + ") AND " + unsealedMessageCondition("message")
			args = intArgs(chunk)
			if len(sqlChans) > 0 {
				query += " AND (canal_id IS NULL OR canal_id NOT IN (" + placeHolders(len(sqlChans)) + "))"
				args = append(args, intArgs(sqlChans)...)
			} else {
				keep = func(cid sql.NullInt64) bool { return !cid.Valid || !scope.channels[cid.Int64] }
			}
		}
		if err := scanScopedMessageDocsOnConn(ctx, c, query, args, keep, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func scanScopedMessageDocsOnConn(ctx context.Context, c *sql.Conn, query string, args []any,
	keep func(sql.NullInt64) bool, out map[core.SearchKey]core.IndexedDocument) (err error) {
	rows, err := c.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var id int64
	var cid sql.NullInt64
	var subject, body sql.NullString
	for rows.Next() {
		if err := rows.Scan(&id, &cid, &subject, &body); err != nil {
			return err
		}
		if keep != nil && !keep(cid) {
			continue
		}
		if doc, ok := core.MessageDocument(id, subject.String, body.String); ok {
			out[core.SearchKey{Table: doc.Table, ID: doc.ID}] = doc
		}
	}
	return rows.Err()
}
