// An absent or failing embedder never fails the caller: the pass is postponed with its reason.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

const (
	searchFailureCooldown = 15 * time.Minute
	searchPassageGroupCap = 200
)

type SearchEmbedderFactory func() (core.Embedder, func() error, error)

type SearchIndexOptions struct {
	Model           string
	BatchSize       int
	PauseMS         int
	BudgetSeconds   *float64
	All             bool
	DryRun          bool
	Active          bool
	Force           bool
	Now             string
	Clock           func() time.Time
	Sleep           func(time.Duration)
	EmbedderFactory SearchEmbedderFactory
}

type SearchIndexReport struct {
	Model           string
	IndexedThisPass int
	Postponed       bool
	Reason          *string
	ReasonKind      string // "disabled", "zero_budget", "recent_failure", or ""
	ReasonDetail    string
	HasCounts       bool
	Documents       int
	New             int
	Modified        int
	Unchanged       int
	Orphans         int
	PendingBefore   int
	ToSplitBefore   int
	DryRun          bool
	HasTiming       bool
	DurationS       float64
	ThroughputPerS  *float64
	PendingAfter    int
	SplitThisPass   int
}

func (d *DB) SearchIndex(ctx context.Context, opts SearchIndexOptions) (SearchIndexReport, error) {
	cfg := normalizeIndexOptions(d, opts)
	started := cfg.clock()
	report := SearchIndexReport{Model: cfg.model}
	if early, stop := d.checkIndexGuards(ctx, cfg, report); stop {
		return early, nil
	}
	plan, err := d.buildIndexPlan(ctx, cfg.model)
	if err != nil {
		return SearchIndexReport{}, err
	}
	applyIndexPlanCounts(&report, plan)
	if opts.DryRun {
		report.DryRun = true
		return report, nil
	}
	if len(plan.lost) > 0 {
		if err := d.deleteOrphanEmbeddings(ctx, cfg.model, plan.lost); err != nil {
			return SearchIndexReport{}, err
		}
	}
	if len(plan.toDo) == 0 && len(plan.toSplit) == 0 {
		return report, nil
	}
	done, splitDone, engineErr := d.runIndexBatches(ctx, indexRunState{
		model: cfg.model, batchSize: cfg.batchSize, pauseMS: opts.PauseMS,
		budget: opts.BudgetSeconds, nowISO: cfg.nowISO, started: started,
		clock: cfg.clock, sleep: cfg.sleep, factory: opts.EmbedderFactory,
		toDo: plan.toDo, toSplit: plan.toSplit, splits: plan.splits,
	})
	d.finishIndexReport(ctx, &report, cfg, started, len(plan.toDo), done, splitDone, engineErr)
	return report, nil
}

type normalizedIndexOpts struct {
	model     string
	batchSize int
	nowISO    string
	clock     func() time.Time
	sleep     func(time.Duration)
	opts      SearchIndexOptions
}

func normalizeIndexOptions(d *DB, opts SearchIndexOptions) normalizedIndexOpts {
	model := strings.TrimSpace(opts.Model)
	if model == "" {
		model = core.DefaultSearchModel
	}
	batchSize := opts.BatchSize
	if batchSize < 1 {
		batchSize = 8
	}
	nowISO := opts.Now
	if nowISO == "" {
		nowISO = d.nowISO()
	}
	clock := opts.Clock
	if clock == nil {
		clock = time.Now
	}
	sleepFn := opts.Sleep
	if sleepFn == nil {
		sleepFn = time.Sleep
	}
	return normalizedIndexOpts{model: model, batchSize: batchSize, nowISO: nowISO, clock: clock, sleep: sleepFn, opts: opts}
}

func (d *DB) checkIndexGuards(ctx context.Context, cfg normalizedIndexOpts, report SearchIndexReport) (SearchIndexReport, bool) {
	if !cfg.opts.Active && !cfg.opts.Force {
		report.Postponed = true
		report.ReasonKind = "disabled"
		return report, true
	}
	if cfg.opts.BudgetSeconds != nil && *cfg.opts.BudgetSeconds <= 0 && !cfg.opts.DryRun {
		report.ReasonKind = "zero_budget"
		return report, true
	}
	if !cfg.opts.Force && !cfg.opts.DryRun {
		if postponed, detail := d.recentSearchFailure(ctx, cfg.nowISO); postponed {
			report.Postponed = true
			report.ReasonKind = "recent_failure"
			report.ReasonDetail = detail
			return report, true
		}
	}
	return report, false
}

type indexPlanData struct {
	docCount int
	toDo     []core.IndexedDocument
	toSplit  []core.IndexedDocument
	counts   core.IndexingCounts
	orphans  []core.SearchKey
	lost     []core.SearchKey
	splits   map[core.SearchKey]string
}

func searchIndexMessagesSQL() string {
	return "SELECT id, recu_le, objet, corps_texte FROM message WHERE " + unsealedMessageCondition("message")
}

func streamSearchIndexMessages(ctx context.Context, c *sql.Conn,
	visit func(id int64, receivedAt string, hasReceivedAt bool, subject, body string)) (err error) {
	rows, err := c.QueryContext(ctx, searchIndexMessagesSQL())
	if err != nil {
		return fmt.Errorf("read the messages to index: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var id int64
	var receivedAt, subject, body sql.NullString
	for rows.Next() {
		if err := rows.Scan(&id, &receivedAt, &subject, &body); err != nil {
			return fmt.Errorf("read a message to index: %w", err)
		}
		visit(id, receivedAt.String, receivedAt.Valid, subject.String, body.String)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate messages to index: %w", err)
	}
	return nil
}

func (d *DB) buildIndexPlan(ctx context.Context, model string) (indexPlanData, error) {
	var plan core.SearchIndexPlan
	err := d.storedReadConn(ctx, func(c *sql.Conn) error {
		fiches, qerr := d.loadAllSearchFiches(ctx, c)
		if qerr != nil {
			return qerr
		}
		existing, qerr := readSearchExistingHashes(ctx, c, model)
		if qerr != nil {
			return qerr
		}
		splits, qerr := readSearchSplitSources(ctx, c, model)
		if qerr != nil {
			return qerr
		}
		planner := core.NewSearchIndexPlanner(existing, splits)
		for _, doc := range fiches {
			planner.AddDocument(doc)
		}
		if qerr := streamSearchIndexMessages(ctx, c, planner.AddMessageAt); qerr != nil {
			return qerr
		}
		plan = planner.Finish()
		return nil
	})
	if err != nil {
		return indexPlanData{}, fmt.Errorf("plan search indexing: %w", err)
	}
	return indexPlanData{
		docCount: plan.DocCount, toDo: plan.ToDo, toSplit: plan.ToSplit, counts: plan.Counts,
		orphans: plan.Orphans, lost: plan.Lost, splits: plan.Splits,
	}, nil
}

func applyIndexPlanCounts(report *SearchIndexReport, plan indexPlanData) {
	report.HasCounts = true
	report.Documents = plan.docCount
	report.New = plan.counts.New
	report.Modified = plan.counts.Modified
	report.Unchanged = plan.counts.Unchanged
	report.Orphans = len(plan.orphans)
	report.PendingBefore = len(plan.toDo)
	report.ToSplitBefore = len(plan.toSplit)
}

func truncateFailureDetail(detail string) string {
	runes := []rune(detail)
	if len(runes) > 300 {
		return string(runes[:300])
	}
	return detail
}

func (d *DB) finishIndexReport(ctx context.Context, report *SearchIndexReport, cfg normalizedIndexOpts,
	started time.Time, totalToDo, done, splitDone int, engineErr error) {
	if engineErr != nil {
		reason := truncateFailureDetail(engineErr.Error())
		report.Postponed = true
		report.Reason = &reason
		stateKey := "dernier_echec"
		if errors.Is(engineErr, core.ErrEmbedderUnavailable) {
			stateKey = "non_installe"
		}
		_ = d.setEmbeddingState(ctx, stateKey, map[string]string{"raison": reason}, cfg.nowISO)
	} else {
		_ = d.clearEmbeddingFailureState(ctx)
	}
	elapsed := cfg.clock().Sub(started).Seconds()
	report.HasTiming = true
	report.IndexedThisPass = done
	report.DurationS = math.Round(elapsed*100) / 100
	if elapsed > 0 && done > 0 {
		tp := math.Round((float64(done)/elapsed)*100) / 100
		report.ThroughputPerS = &tp
	}
	report.PendingAfter = totalToDo - done
	report.SplitThisPass = splitDone
	if done > 0 {
		_ = d.setEmbeddingState(ctx, "dernier_lot", map[string]any{
			"le":               cfg.nowISO,
			"documents":        done,
			"duree_s":          report.DurationS,
			"debit_par_s":      report.ThroughputPerS,
			"en_attente_apres": report.PendingAfter,
		}, cfg.nowISO)
	}
}

type indexRunState struct {
	model     string
	batchSize int
	pauseMS   int
	budget    *float64
	nowISO    string
	started   time.Time
	clock     func() time.Time
	sleep     func(time.Duration)
	factory   SearchEmbedderFactory
	toDo      []core.IndexedDocument
	toSplit   []core.IndexedDocument
	splits    map[core.SearchKey]string
}

func (d *DB) runIndexBatches(ctx context.Context, st indexRunState) (int, int, error) {
	if st.factory == nil {
		return 0, 0, fmt.Errorf("%w: no embedder factory", core.ErrEmbedderUnavailable)
	}
	emb, closer, err := st.factory()
	if err != nil {
		return 0, 0, err
	}
	if closer != nil {
		defer func() { _ = closer() }()
	}
	remaining := func() float64 {
		return core.RemainingBudget(st.budget, st.clock().Sub(st.started).Seconds())
	}
	done := 0
	for _, chunk := range core.ChunkSlice(st.toDo, st.batchSize) {
		if remaining() <= 0 {
			break
		}
		texts := make([]string, len(chunk))
		for i, doc := range chunk {
			texts[i] = doc.Text
		}
		vectors, err := emb.Embed(ctx, texts, core.EmbedDocument)
		if err != nil {
			return done, 0, err
		}
		if err := d.writeHeadEmbeddings(ctx, st.model, chunk, vectors, st.nowISO); err != nil {
			return done, 0, err
		}
		done += len(chunk)
		if st.pauseMS > 0 {
			st.sleep(time.Duration(st.pauseMS) * time.Millisecond)
		}
	}
	candidates := make([]core.IndexedDocument, 0, done+len(st.toSplit))
	for _, doc := range st.toDo[:done] {
		if st.splits[core.SearchKey{Table: doc.Table, ID: doc.ID}] != doc.Source {
			candidates = append(candidates, doc)
		}
	}
	if done == len(st.toDo) {
		candidates = append(candidates, st.toSplit...)
	}
	splitDone, err := d.runPassageGroups(ctx, st, emb, candidates, remaining)
	return done, splitDone, err
}

type passageGroupItem struct {
	doc      core.IndexedDocument
	passages []string
}

func (d *DB) runPassageGroups(ctx context.Context, st indexRunState, emb core.Embedder,
	candidates []core.IndexedDocument, remaining func() float64) (int, error) {
	splitDone := 0
	group := []passageGroupItem{}
	count := 0
	flush := func() error {
		if len(group) == 0 {
			return nil
		}
		if err := d.embedAndWritePassageGroup(ctx, st, emb, group); err != nil {
			return err
		}
		splitDone += len(group)
		group = group[:0]
		count = 0
		return nil
	}
	for pos := 0; pos < len(candidates); {
		if remaining() <= 0 {
			break
		}
		readyToFlush := false
		if err := d.storedReadConn(ctx, func(c *sql.Conn) error {
			for pos < len(candidates) {
				if remaining() <= 0 {
					return nil
				}
				doc := candidates[pos]
				pos++
				readable := readableSearchDocOnConn(ctx, c, doc)
				ps := core.PassageTexts(readable)
				group = append(group, passageGroupItem{doc: doc, passages: ps})
				count += len(ps)
				if count >= st.batchSize || len(group) >= searchPassageGroupCap {
					readyToFlush = true
					return nil
				}
			}
			return nil
		}); err != nil {
			return splitDone, err
		}
		if readyToFlush || (pos == len(candidates) && remaining() > 0) {
			if err := flush(); err != nil {
				return splitDone, err
			}
		}
	}
	return splitDone, nil
}

func (d *DB) embedAndWritePassageGroup(ctx context.Context, st indexRunState, emb core.Embedder, group []passageGroupItem) error {
	textsByHash := collectPassageTexts(group)
	vectorsByHash, err := d.loadReusablePassageVectors(ctx, st.model, group, textsByHash)
	if err != nil {
		return err
	}
	missing := sortedMissingPassageHashes(textsByHash, vectorsByHash)
	for _, chunk := range core.ChunkSlice(missing, st.batchSize) {
		texts := make([]string, len(chunk))
		for i, h := range chunk {
			texts[i] = textsByHash[h]
		}
		vecs, err := emb.Embed(ctx, texts, core.EmbedDocument)
		if err != nil {
			return err
		}
		for i, h := range chunk {
			vectorsByHash[h] = core.EncodeVector(vecs[i])
		}
		if st.pauseMS > 0 {
			st.sleep(time.Duration(st.pauseMS) * time.Millisecond)
		}
	}
	return d.writePassageGroupTx(ctx, st.model, group, vectorsByHash)
}

func collectPassageTexts(group []passageGroupItem) map[string]string {
	textsByHash := map[string]string{}
	for _, item := range group {
		for _, p := range item.passages {
			text := core.PassageText(item.doc.Title, p)
			textsByHash[core.HashSearchText(text)] = text
		}
	}
	return textsByHash
}

func reusablePassageVectorsSQL(n int) string {
	return "SELECT hash_texte, vecteur FROM embedding_passage WHERE objet_table=? AND objet_id IN (" +
		placeHolders(n) + ") AND modele=?"
}

func passageGroupIDsByTable(group []passageGroupItem) ([]string, map[string][]int64) {
	seen := map[string]map[int64]bool{}
	byTable := map[string][]int64{}
	for _, item := range group {
		if seen[item.doc.Table] == nil {
			seen[item.doc.Table] = map[int64]bool{}
		}
		if !seen[item.doc.Table][item.doc.ID] {
			seen[item.doc.Table][item.doc.ID] = true
			byTable[item.doc.Table] = append(byTable[item.doc.Table], item.doc.ID)
		}
	}
	tables := make([]string, 0, len(byTable))
	for table := range byTable {
		tables = append(tables, table)
	}
	sort.Strings(tables)
	return tables, byTable
}

func (d *DB) loadReusablePassageVectors(ctx context.Context, model string, group []passageGroupItem, textsByHash map[string]string) (map[string][]byte, error) {
	vectorsByHash := map[string][]byte{}
	if len(textsByHash) == 0 || len(group) == 0 {
		return vectorsByHash, nil
	}
	tables, byTable := passageGroupIDsByTable(group)
	err := d.readConnAfter(ctx, func(context.Context, *sql.Conn) error { return nil }, func(c *sql.Conn) error {
		for _, table := range tables {
			for _, chunk := range core.ChunkSlice(byTable[table], 500) {
				args := make([]any, 0, len(chunk)+2)
				args = append(args, table)
				args = append(args, int64Args(chunk)...)
				args = append(args, model)
				if err := scanReusablePassageChunk(ctx, c, reusablePassageVectorsSQL(len(chunk)), args, textsByHash, vectorsByHash); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return vectorsByHash, err
}

func scanReusablePassageChunk(ctx context.Context, c *sql.Conn, query string, args []any,
	textsByHash map[string]string, vectorsByHash map[string][]byte) (err error) {
	rows, err := c.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var hashText sql.NullString
	var vec []byte
	for rows.Next() {
		if err := rows.Scan(&hashText, &vec); err != nil {
			return err
		}
		if _, needed := textsByHash[hashText.String]; !needed || vec == nil {
			continue
		}
		vectorsByHash[hashText.String] = bytes.Clone(vec)
	}
	return rows.Err()
}

func sortedMissingPassageHashes(textsByHash map[string]string, vectorsByHash map[string][]byte) []string {
	missing := []string{}
	for h := range textsByHash {
		if _, ok := vectorsByHash[h]; !ok {
			missing = append(missing, h)
		}
	}
	sort.Slice(missing, func(i, j int) bool {
		li, lj := len(textsByHash[missing[i]]), len(textsByHash[missing[j]])
		if li != lj {
			return li < lj
		}
		return missing[i] < missing[j]
	})
	return missing
}

func (d *DB) writePassageGroupTx(ctx context.Context, model string, group []passageGroupItem, vectorsByHash map[string][]byte) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		for _, item := range group {
			if _, err := c.ExecContext(ctx,
				"DELETE FROM embedding_passage WHERE modele=? AND objet_table=? AND objet_id=?",
				model, item.doc.Table, item.doc.ID); err != nil {
				return err
			}
			for rank, p := range item.passages {
				h := core.HashSearchText(core.PassageText(item.doc.Title, p))
				if _, err := c.ExecContext(ctx,
					"INSERT INTO embedding_passage (modele, objet_table, objet_id, rang, hash_texte, vecteur) VALUES (?,?,?,?,?,?)",
					model, item.doc.Table, item.doc.ID, rank, h, vectorsByHash[h]); err != nil {
					return err
				}
			}
			if _, err := c.ExecContext(ctx,
				"INSERT OR REPLACE INTO embedding_objet (modele, objet_table, objet_id, source, passages) VALUES (?,?,?,?,?)",
				model, item.doc.Table, item.doc.ID, item.doc.Source, len(item.passages)); err != nil {
				return err
			}
		}
		return nil
	})
}

func readableSearchDocOnConn(ctx context.Context, c *sql.Conn, doc core.IndexedDocument) core.IndexedDocument {
	if doc.Table != "message" {
		return doc
	}
	var channelID int64
	var subject, rawBody, receivedAt, chanType sql.NullString
	err := c.QueryRowContext(ctx,
		"SELECT m.canal_id, m.objet, m.corps_texte, m.recu_le, c.type FROM message m JOIN canal c ON c.id=m.canal_id WHERE m.id=? AND "+unsealedMessageCondition("m"),
		doc.ID).Scan(&channelID, &subject, &rawBody, &receivedAt, &chanType)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			doc.Body = ""
		}
		return doc
	}
	if chanType.String != "conversation_mail" {
		doc.Body = core.StripBanner(rawBody.String)
		return doc
	}
	precedents, err := readableSearchPrecedentsOnConn(ctx, c, channelID, doc.ID, receivedAt.String)
	if err != nil {
		return doc
	}
	clean, _ := readableBody(rawBody.String, subject.String, precedents)
	doc.Body = core.StripBanner(clean)
	return doc
}

func readableSearchPrecedentsOnConn(ctx context.Context, c *sql.Conn, channelID, docID int64, receivedAt string) (precedents []core.QuotedPrecedent, err error) {
	rows, err := c.QueryContext(ctx,
		"SELECT id, corps_texte FROM message WHERE canal_id=? AND id<>? AND recu_le<=? ORDER BY recu_le DESC, id DESC LIMIT 20",
		channelID, docID, receivedAt)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var id int64
		var prevBody sql.NullString
		if err := rows.Scan(&id, &prevBody); err != nil {
			return nil, err
		}
		precedents = append(precedents, core.QuotedPrecedent{ID: id, Body: prevBody.String})
	}
	return precedents, rows.Err()
}
