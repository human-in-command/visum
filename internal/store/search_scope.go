// The search-state census never touches the model.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type SearchTypeCount struct {
	Documents int
	Indexed   int
	Pending   int
}

type SearchProgressReport struct {
	Documents int
	Indexed   int
	Pending   int
	LastBatch *SearchLastBatch
}

type SearchLastBatch struct {
	At             string   `json:"le"` //nolint:misspell // stored JSON key shared with Python
	AtLocal        *string  `json:"-"`
	Documents      int      `json:"documents"`
	DurationS      float64  `json:"duree_s"`          //nolint:misspell // stored JSON key shared with Python
	ThroughputPerS *float64 `json:"debit_par_s"`      //nolint:misspell // stored JSON key shared with Python
	PendingAfter   int      `json:"en_attente_apres"` //nolint:misspell // stored JSON key shared with Python
}

type SearchLastFailure struct {
	Reason  string  `json:"raison"` //nolint:misspell // stored JSON key shared with Python
	At      string  `json:"-"`
	AtLocal *string `json:"-"`
}

type SearchStateReport struct {
	Model             string
	Documents         int
	Indexed           int
	Pending           int
	ToSplit           int
	ModifiedToReindex int
	Orphans           int
	ByType            map[string]SearchTypeCount
	ByTypeOrder       []string
	VectorBytes       int64
	LastBatch         *SearchLastBatch
	LastFailure       *SearchLastFailure
}

type searchScopeKind int

const (
	searchScopeFilterChannels searchScopeKind = iota + 1
	searchScopeBriefSpace
	searchScopeHiddenChannels
)

type SearchScope struct {
	kind     searchScopeKind
	spaceID  int64
	channels map[int64]bool
	visible  map[int64]bool
}

func (d *DB) ResolveSearchScope(ctx context.Context, filters CoverageFilters) (*SearchScope, error) {
	if filters.Space == nil && filters.Category == nil && filters.Account == nil && filters.Tool == nil {
		return nil, nil
	}
	channelIDs, err := d.exchangeFilterChannels(ctx, ExchangeOptions{
		Space: filters.Space, Category: filters.Category, Account: filters.Account, Tool: filters.Tool,
	})
	if err != nil {
		return nil, fmt.Errorf("resolve search scope channels: %w", err)
	}
	admitted := make(map[int64]bool, len(channelIDs))
	for _, id := range channelIDs {
		admitted[id] = true
	}
	return &SearchScope{kind: searchScopeFilterChannels, channels: admitted}, nil
}

var searchScopeFicheQueries = []struct{ table, sql string }{
	{"evenement", "SELECT id, canal_id FROM evenement"},
	{"proposition", "SELECT id, canal_id FROM proposition"},
	{"journal", "SELECT j.id, m.canal_id FROM journal j LEFT JOIN message m ON m.id=j.message_id"},
	{"note", "SELECT n.id, m.canal_id FROM note n LEFT JOIN piece p ON n.objet_table='piece' AND p.id=n.objet_id " +
		"JOIN message m ON m.id=CASE n.objet_table WHEN 'message' THEN n.objet_id ELSE p.message_id END " +
		"WHERE n.objet_table IN ('message', 'piece')"},
}

func loadScopeFicheExclusionsOnConn(ctx context.Context, c *sql.Conn, scope *SearchScope,
	types []string) (map[core.SearchKey]bool, error) {
	exclude := map[core.SearchKey]bool{}
	switch scope.kind {
	case searchScopeBriefSpace:
		if containsString(types, "evenement") {
			return exclude, excludeRows(ctx, c, exclude, "evenement",
				"SELECT id FROM evenement WHERE espace_id IS NOT ?", scope.spaceID)
		}
	case searchScopeFilterChannels:
		for _, spec := range searchScopeFicheQueries {
			if containsString(types, spec.table) {
				if err := streamScopeChannelExclusions(ctx, c, exclude, spec.table, spec.sql, scope.channels); err != nil {
					return nil, err
				}
			}
		}
	case searchScopeHiddenChannels:
	}
	return exclude, nil
}

func (d *DB) SearchScopeExclude(ctx context.Context, filters CoverageFilters) (map[core.SearchKey]bool, error) {
	if filters.Space == nil && filters.Category == nil && filters.Account == nil && filters.Tool == nil {
		return nil, nil
	}
	channelIDs, err := d.exchangeFilterChannels(ctx, ExchangeOptions{
		Space: filters.Space, Category: filters.Category, Account: filters.Account, Tool: filters.Tool,
	})
	if err != nil {
		return nil, fmt.Errorf("resolve search scope channels: %w", err)
	}
	admitted := make(map[int64]bool, len(channelIDs))
	for _, id := range channelIDs {
		admitted[id] = true
	}
	exclude := map[core.SearchKey]bool{}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		if qerr := streamScopeMessageExclusions(ctx, c, exclude, channelIDs, admitted); qerr != nil {
			return qerr
		}
		for _, spec := range searchScopeFicheQueries {
			if qerr := streamScopeChannelExclusions(ctx, c, exclude, spec.table, spec.sql, admitted); qerr != nil {
				return qerr
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("compute search scope exclusions: %w", err)
	}
	return exclude, nil
}

const searchScopeSQLFilterLimit = 500

func streamScopeMessageExclusions(ctx context.Context, c *sql.Conn, exclude map[core.SearchKey]bool,
	channelIDs []int64, admitted map[int64]bool) error {
	if len(channelIDs) == 0 {
		return excludeRows(ctx, c, exclude, "message", "SELECT id FROM message")
	}
	if len(channelIDs) <= searchScopeSQLFilterLimit {
		query := "SELECT id FROM message WHERE canal_id IS NULL OR canal_id NOT IN (" + placeHolders(len(channelIDs)) + ")"
		return excludeRows(ctx, c, exclude, "message", query, intArgs(channelIDs)...)
	}
	return streamScopeChannelExclusions(ctx, c, exclude, "message", "SELECT id, canal_id FROM message", admitted)
}

func streamScopeChannelExclusions(ctx context.Context, c *sql.Conn, exclude map[core.SearchKey]bool,
	table, query string, admitted map[int64]bool) error {
	return scanChannelFilteredIDsOnConn(ctx, c, query, nil,
		func(cid sql.NullInt64) bool { return !cid.Valid || !admitted[cid.Int64] },
		func(id int64) { exclude[core.SearchKey{Table: table, ID: id}] = true })
}

func scanChannelFilteredIDsOnConn(ctx context.Context, c *sql.Conn, query string, args []any,
	isExcluded func(sql.NullInt64) bool, onExcluded func(int64)) (err error) {
	rows, err := c.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var id, cid sql.NullInt64
	for rows.Next() {
		if err := rows.Scan(&id, &cid); err != nil {
			return err
		}
		if isExcluded(cid) {
			onExcluded(id.Int64)
		}
	}
	return rows.Err()
}

func (d *DB) SearchMessageEchoes(ctx context.Context, messageIDs []int64) (map[int64]int64, error) {
	if len(messageIDs) == 0 {
		return map[int64]int64{}, nil
	}
	out := map[int64]int64{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		for _, id := range messageIDs {
			row, qerr := oneRow(ctx, c, "SELECT id, auteur_mail, auteur_nom, objet, corps_texte, recu_le FROM message WHERE id=? AND "+unsealedMessageCondition("message"), id)
			if qerr != nil {
				return qerr
			}
			if row == nil {
				continue
			}
			orig, qerr := d.messageEchoOf(ctx, c, row)
			if qerr != nil {
				return qerr
			}
			if orig != nil {
				out[id] = *orig
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read message echoes: %w", err)
	}
	return out, nil
}

func (d *DB) SearchPartialReading(ctx context.Context, personID int64, nature string, sinceISO *string,
	exclude map[core.SearchKey]bool, loc *time.Location) (*PartialReadingLine, error) {
	if len(exclude) == 0 {
		return nil, nil
	}
	return d.searchPartialReading(ctx, personID, nature, sinceISO, func(m core.ExchangeCandidate) bool {
		return !exclude[core.SearchKey{Table: "message", ID: m.ID}]
	}, loc)
}

func (d *DB) SearchPartialReadingInScope(ctx context.Context, personID int64, nature string, sinceISO *string,
	scope *SearchScope, loc *time.Location) (*PartialReadingLine, error) {
	if scope == nil || scope.kind != searchScopeFilterChannels {
		return nil, nil
	}
	return d.searchPartialReading(ctx, personID, nature, sinceISO, func(m core.ExchangeCandidate) bool {
		return scope.channels[m.ChannelID]
	}, loc)
}

func (d *DB) searchPartialReading(ctx context.Context, personID int64, nature string, sinceISO *string,
	keep func(core.ExchangeCandidate) bool, loc *time.Location) (*PartialReadingLine, error) {
	var line *PartialReadingLine
	err := d.readConn(ctx, func(c *sql.Conn) error {
		all, qerr := exchangeSelection(ctx, c, personID, nature, nil, sinceISO, nil, nil)
		if qerr != nil {
			return qerr
		}
		kept := make([]core.ExchangeCandidate, 0, len(all))
		for _, m := range all {
			if keep(m) {
				kept = append(kept, m)
			}
		}
		toPartial := func(list []core.ExchangeCandidate) []core.PartialMessage {
			out := make([]core.PartialMessage, 0, len(list))
			for _, m := range list {
				out = append(out, core.PartialMessage{ID: m.ID, ReceivedAt: m.ReceivedAt, ChannelType: m.ChannelType})
			}
			return out
		}
		if hint, found := core.PartialReadingHint(toPartial(all), toPartial(kept)); found {
			line = &PartialReadingLine{
				MessageID: hint.ID, ChannelType: hint.ChannelType,
				WhenLocal: localPtr(hint.ReceivedAt, loc),
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("compute search partial reading: %w", err)
	}
	return line, nil
}

func (d *DB) SearchState(ctx context.Context, model string, loc *time.Location) (SearchStateReport, error) {
	if strings.TrimSpace(model) == "" {
		model = core.DefaultSearchModel
	}
	var report SearchStateReport
	report.Model = model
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
		census := core.NewSearchStateCensus(existing, splits)
		for _, doc := range fiches {
			census.AddDocument(doc)
		}
		if qerr := streamSearchMessages(ctx, c, "", census.AddMessage); qerr != nil {
			return qerr
		}
		summary := census.Finish()
		var vecBytes int64
		if qerr := c.QueryRowContext(ctx,
			"SELECT COALESCE(SUM(LENGTH(vecteur)),0) FROM embedding WHERE modele=?", model).Scan(&vecBytes); qerr != nil {
			return fmt.Errorf("read vector bytes: %w", qerr)
		}
		byType := make(map[string]SearchTypeCount, len(summary.ByType))
		for table, entry := range summary.ByType {
			byType[table] = SearchTypeCount{
				Documents: entry.Documents,
				Indexed:   entry.Indexed,
				Pending:   entry.Pending,
			}
		}
		report.Documents = summary.Documents
		report.Indexed = summary.Indexed
		report.Pending = summary.Pending
		report.ToSplit = summary.ToSplit
		report.ModifiedToReindex = summary.ModifiedToReindex
		report.Orphans = summary.Orphans
		report.ByType = byType
		report.ByTypeOrder = summary.ByTypeOrder
		report.VectorBytes = vecBytes
		report.LastBatch = readLastBatchState(ctx, c, loc)
		report.LastFailure = readLastFailureState(ctx, c, loc)
		return nil
	})
	if err != nil {
		return SearchStateReport{}, fmt.Errorf("read search state: %w", err)
	}
	return report, nil
}

func readEmbeddingStateRow(ctx context.Context, c *sql.Conn, key string) (string, string, bool) {
	row, err := oneRow(ctx, c, "SELECT valeur, maj_le FROM embedding_etat WHERE cle=?", key)
	if err != nil || row == nil {
		return "", "", false
	}
	return rowTextValue(row, "valeur"), rowTextValue(row, "maj_le"), true
}

func readLastBatchState(ctx context.Context, c *sql.Conn, loc *time.Location) *SearchLastBatch {
	raw, _, ok := readEmbeddingStateRow(ctx, c, "dernier_lot")
	if !ok || raw == "" {
		return nil
	}
	var batch SearchLastBatch
	if err := json.Unmarshal([]byte(raw), &batch); err != nil {
		return nil
	}
	batch.AtLocal = localPtr(batch.At, loc)
	return &batch
}

func readLastFailureState(ctx context.Context, c *sql.Conn, loc *time.Location) *SearchLastFailure {
	raw, when, ok := readEmbeddingStateRow(ctx, c, "dernier_echec")
	if !ok || raw == "" {
		return nil
	}
	var failure SearchLastFailure
	if err := json.Unmarshal([]byte(raw), &failure); err != nil {
		return nil
	}
	failure.At = when
	failure.AtLocal = localPtr(when, loc)
	return &failure
}

func streamSearchMessages(ctx context.Context, c *sql.Conn, orderBy string,
	visit func(id int64, subject, body string)) (err error) {
	query := "SELECT id, objet, corps_texte FROM message WHERE " + unsealedMessageCondition("message")
	if orderBy != "" {
		query += " " + orderBy
	}
	rows, err := c.QueryContext(ctx, query)
	if err != nil {
		return fmt.Errorf("read the messages to index: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var id int64
	var subject, body sql.NullString
	for rows.Next() {
		if err := rows.Scan(&id, &subject, &body); err != nil {
			return fmt.Errorf("read a message to index: %w", err)
		}
		visit(id, subject.String, body.String)
	}
	return rows.Err()
}

func (d *DB) loadAllSearchFiches(ctx context.Context, c *sql.Conn) ([]core.IndexedDocument, error) {
	admitAll := func(core.SearchKey) bool { return true }
	docs := []core.IndexedDocument{}
	for _, table := range []string{"personne", "sujet", "dossier", "rule", "note", "journal", "proposition", "evenement"} {
		byKey, err := d.loadSearchFicheDocuments(ctx, c, []string{table}, admitAll)
		if err != nil {
			return nil, err
		}
		ordered := make([]core.IndexedDocument, 0, len(byKey))
		for _, doc := range byKey {
			ordered = append(ordered, doc)
		}
		sort.Slice(ordered, func(i, j int) bool { return ordered[i].ID < ordered[j].ID })
		docs = append(docs, ordered...)
	}
	return docs, nil
}

// Messages are counted as they are read, never held, and only one with a vector has its head hashed.
func (d *DB) SearchProgress(ctx context.Context, model string, loc *time.Location) (SearchProgressReport, error) {
	if strings.TrimSpace(model) == "" {
		model = core.DefaultSearchModel
	}
	var report SearchProgressReport
	err := d.storedReadConn(ctx, func(c *sql.Conn) error {
		fiches, qerr := d.loadAllSearchFiches(ctx, c)
		if qerr != nil {
			return qerr
		}
		existing, qerr := readSearchExistingHashes(ctx, c, model)
		if qerr != nil {
			return qerr
		}
		toDo, _, _ := core.IndexingPlan(fiches, existing)
		report.Documents, report.Pending = len(fiches), len(toDo)
		if qerr := countSearchMessages(ctx, c, existing, &report); qerr != nil {
			return qerr
		}
		report.Indexed = report.Documents - report.Pending
		report.LastBatch = readLastBatchState(ctx, c, loc)
		return nil
	})
	if err != nil {
		return SearchProgressReport{}, fmt.Errorf("read the search progress: %w", err)
	}
	return report, nil
}

func countSearchMessages(ctx context.Context, c *sql.Conn, existing map[core.SearchKey]string,
	report *SearchProgressReport) (err error) {
	rows, err := c.QueryContext(ctx,
		"SELECT id, objet, corps_texte FROM message WHERE "+unsealedMessageCondition("message"))
	if err != nil {
		return fmt.Errorf("read the messages to count: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var id int64
		var subject, body sql.NullString
		if err := rows.Scan(&id, &subject, &body); err != nil {
			return fmt.Errorf("read a message to count: %w", err)
		}
		head, ok := core.MessageHead(subject.String, body.String)
		if !ok {
			continue
		}
		report.Documents++
		if hash, has := existing[core.SearchKey{Table: "message", ID: id}]; !has || hash != core.HashSearchText(head) {
			report.Pending++
		}
	}
	return rows.Err()
}

func readSearchExistingHashes(ctx context.Context, c *sql.Conn, model string) (map[core.SearchKey]string, error) {
	return readSearchKeyStrings(ctx, c, "SELECT objet_table, objet_id, hash_texte FROM embedding WHERE modele=?", model)
}

func readSearchSplitSources(ctx context.Context, c *sql.Conn, model string) (map[core.SearchKey]string, error) {
	return readSearchKeyStrings(ctx, c, "SELECT objet_table, objet_id, source FROM embedding_objet WHERE modele=?", model)
}

func readSearchKeyStrings(ctx context.Context, c *sql.Conn, query, model string) (_ map[core.SearchKey]string, err error) {
	rows, err := c.QueryContext(ctx, query, model)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	out := map[core.SearchKey]string{}
	var table, value sql.NullString
	var id sql.NullInt64
	for rows.Next() {
		if err := rows.Scan(&table, &id, &value); err != nil {
			return nil, err
		}
		out[core.SearchKey{Table: internSearchTable(table.String), ID: id.Int64}] = value.String
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func internSearchTable(table string) string {
	switch table {
	case "message":
		return "message"
	case "personne":
		return "personne"
	case "sujet":
		return "sujet"
	case "dossier":
		return "dossier"
	case "rule":
		return "rule"
	case "note":
		return "note"
	case "journal":
		return "journal"
	case "proposition":
		return "proposition"
	case "evenement":
		return "evenement"
	default:
		return table
	}
}

func (d *DB) deleteOrphanEmbeddings(ctx context.Context, model string, lost []core.SearchKey) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		for _, table := range []string{"embedding", "embedding_passage", "embedding_objet"} {
			for _, key := range lost {
				if _, err := c.ExecContext(ctx,
					"DELETE FROM "+table+" WHERE modele=? AND objet_table=? AND objet_id=?",
					model, key.Table, key.ID); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func (d *DB) writeHeadEmbeddings(ctx context.Context, model string, docs []core.IndexedDocument, vectors [][]float32, nowISO string) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		for i, doc := range docs {
			vec := vectors[i]
			if _, err := c.ExecContext(ctx,
				"INSERT INTO embedding (objet_table, objet_id, modele, dim, hash_texte, vecteur, maj_le) "+
					"VALUES (?,?,?,?,?,?,?) ON CONFLICT(objet_table, objet_id, modele) DO UPDATE SET "+
					"dim=excluded.dim, hash_texte=excluded.hash_texte, vecteur=excluded.vecteur, maj_le=excluded.maj_le",
				doc.Table, doc.ID, model, len(vec), doc.Hash, core.EncodeVector(vec), nowISO); err != nil {
				return err
			}
		}
		return nil
	})
}

func (d *DB) setEmbeddingState(ctx context.Context, key string, payload any, nowISO string) error {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return d.tx(ctx, func(c *sql.Conn) error {
		_, err := c.ExecContext(ctx,
			"INSERT INTO embedding_etat (cle, valeur, maj_le) VALUES (?,?,?) "+
				"ON CONFLICT(cle) DO UPDATE SET valeur=excluded.valeur, maj_le=excluded.maj_le",
			key, string(encoded), nowISO)
		return err
	})
}

func (d *DB) clearEmbeddingFailureState(ctx context.Context) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		_, err := c.ExecContext(ctx, "DELETE FROM embedding_etat WHERE cle IN ('dernier_echec','non_installe')")
		return err
	})
}

func (d *DB) recentSearchFailure(ctx context.Context, nowISO string) (bool, string) {
	var raw, when string
	var ok bool
	_ = d.readConn(ctx, func(c *sql.Conn) error {
		raw, when, ok = readEmbeddingStateRow(ctx, c, "dernier_echec")
		return nil
	})
	if !ok || raw == "" || when == "" {
		return false, ""
	}
	nowTime, err1 := core.ParseUTC(nowISO)
	whenTime, err2 := core.ParseUTC(when)
	if err1 != nil || err2 != nil || nowTime.Sub(whenTime) >= searchFailureCooldown {
		return false, ""
	}
	var failure SearchLastFailure
	_ = json.Unmarshal([]byte(raw), &failure)
	runes := []rune(failure.Reason)
	if len(runes) > 120 {
		failure.Reason = string(runes[:120])
	}
	return true, failure.Reason
}
