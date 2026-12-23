// Scoped search filtering, echo annotation, partial-reading hint, and pure search-state census
// (ported from `assistant/services_recherche.py` `cmd_recherche`, `compter`, `cmd_etat`): resolves
// `--space`, `--category`, `--account`, `--tool` channel filters into an exclusion map, detects
// notification-mail echoes on returned messages, checks for newer exchanges hidden by the scope,
// and computes per-type document/indexed/pending/orphan/passage counts without touching the model.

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

// SearchTypeCount holds the document census for one object table (`par_type`).
type SearchTypeCount struct {
	Documents int
	Indexed   int
	Pending   int
}

// SearchProgressReport is what the status line of `welcome` says of the index.
type SearchProgressReport struct {
	Documents int
	Indexed   int
	Pending   int
	LastBatch *SearchLastBatch
}

// SearchLastBatch is the stored metadata of the most recent indexing batch (`dernier_lot`).
type SearchLastBatch struct {
	At             string   `json:"le"` //nolint:misspell // stored JSON key shared with Python
	AtLocal        *string  `json:"-"`
	Documents      int      `json:"documents"`
	DurationS      float64  `json:"duree_s"`          //nolint:misspell // stored JSON key shared with Python
	ThroughputPerS *float64 `json:"debit_par_s"`      //nolint:misspell // stored JSON key shared with Python
	PendingAfter   int      `json:"en_attente_apres"` //nolint:misspell // stored JSON key shared with Python
}

// SearchLastFailure is the stored metadata of the most recent engine failure (`dernier_echec`).
type SearchLastFailure struct {
	Reason  string  `json:"raison"` //nolint:misspell // stored JSON key shared with Python
	At      string  `json:"-"`
	AtLocal *string `json:"-"`
}

// SearchStateReport is the store-side answer of `search state` (`compter` + `embedding_etat`).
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

// SearchScopeExclude resolves `--space`, `--category`, `--account`, `--tool` filters to the set of
// object keys excluded from search results, matching `cmd_recherche` of `services_recherche.py`.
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
	admitted := map[int64]bool{}
	for _, id := range channelIDs {
		admitted[id] = true
	}
	exclude := map[core.SearchKey]bool{}
	queries := []struct {
		table string
		sql   string
	}{
		{"message", "SELECT id, canal_id FROM message"},
		{"evenement", "SELECT id, canal_id FROM evenement"},
		{"proposition", "SELECT id, canal_id FROM proposition"},
		{"journal", "SELECT j.id, m.canal_id FROM journal j LEFT JOIN message m ON m.id=j.message_id"},
		{"note", "SELECT n.id, m.canal_id FROM note n LEFT JOIN piece p ON n.objet_table='piece' AND p.id=n.objet_id " +
			"JOIN message m ON m.id=CASE n.objet_table WHEN 'message' THEN n.objet_id ELSE p.message_id END " +
			"WHERE n.objet_table IN ('message', 'piece')"},
	}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		for _, spec := range queries {
			rows, qerr := rowMap(ctx, c, spec.sql)
			if qerr != nil {
				return qerr
			}
			for _, row := range rows {
				cid, hasCID := mapInt(row, "canal_id")
				if !hasCID || !admitted[cid] {
					exclude[core.SearchKey{Table: spec.table, ID: mustInt(row, "id")}] = true
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("compute search scope exclusions: %w", err)
	}
	return exclude, nil
}

// SearchMessageEchoes maps each message id in ids that repeats an already collected chat message to
// the original chat message id (`services_echos.originaux_par_ids`).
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

// SearchPartialReading reports whether a scoped search for a person missed a newer exchange outside
// the scope (`services_echos.indice`).
func (d *DB) SearchPartialReading(ctx context.Context, personID int64, nature string, sinceISO *string,
	exclude map[core.SearchKey]bool, loc *time.Location) (*PartialReadingLine, error) {
	if len(exclude) == 0 {
		return nil, nil
	}
	var line *PartialReadingLine
	err := d.readConn(ctx, func(c *sql.Conn) error {
		all, qerr := exchangeSelection(ctx, c, personID, nature, nil, sinceISO, nil, nil)
		if qerr != nil {
			return qerr
		}
		kept := make([]core.ExchangeCandidate, 0, len(all))
		for _, m := range all {
			if !exclude[core.SearchKey{Table: "message", ID: m.ID}] {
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

// SearchState computes the pure read-only census of indexable documents, indexed heads, pending
// passages, vector storage bytes, and stored batch/failure timestamps (`cmd_etat`).
func (d *DB) SearchState(ctx context.Context, model string, loc *time.Location) (SearchStateReport, error) {
	if strings.TrimSpace(model) == "" {
		model = core.DefaultSearchModel
	}
	var report SearchStateReport
	report.Model = model
	err := d.readConn(ctx, func(c *sql.Conn) error {
		docs, qerr := d.loadAllSearchDocuments(ctx, c)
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
		toDo, counts, orphans := core.IndexingPlan(docs, existing)
		toSplit, byType, order := summarizeSearchState(docs, toDo, splits)
		var vecBytes int64
		if qerr := c.QueryRowContext(ctx,
			"SELECT COALESCE(SUM(LENGTH(vecteur)),0) FROM embedding WHERE modele=?", model).Scan(&vecBytes); qerr != nil {
			return fmt.Errorf("read vector bytes: %w", qerr)
		}
		report.Documents = len(docs)
		report.Indexed = len(docs) - len(toDo)
		report.Pending = len(toDo)
		report.ToSplit = toSplit
		report.ModifiedToReindex = counts.Modified
		report.Orphans = len(orphans)
		report.ByType = byType
		report.ByTypeOrder = order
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

func summarizeSearchState(
	docs []core.IndexedDocument,
	toDo []core.IndexedDocument,
	splits map[core.SearchKey]string,
) (int, map[string]SearchTypeCount, []string) {
	pendingSet := make(map[core.SearchKey]bool, len(toDo))
	for _, doc := range toDo {
		pendingSet[core.SearchKey{Table: doc.Table, ID: doc.ID}] = true
	}
	toSplit := 0
	byType := map[string]SearchTypeCount{}
	order := []string{}
	for _, doc := range docs {
		key := core.SearchKey{Table: doc.Table, ID: doc.ID}
		if !pendingSet[key] && splits[key] != doc.Source {
			toSplit++
		}
		if _, seen := byType[doc.Table]; !seen {
			order = append(order, doc.Table)
		}
		entry := byType[doc.Table]
		entry.Documents++
		if pendingSet[key] {
			entry.Pending++
		}
		byType[doc.Table] = entry
	}
	for table, entry := range byType {
		entry.Indexed = entry.Documents - entry.Pending
		byType[table] = entry
	}
	return toSplit, byType, order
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

func (d *DB) loadAllSearchDocuments(ctx context.Context, c *sql.Conn) ([]core.IndexedDocument, error) {
	docs, err := d.loadAllSearchFiches(ctx, c)
	if err != nil {
		return nil, err
	}
	msgRows, err := rowMap(ctx, c, "SELECT id, objet, corps_texte FROM message WHERE "+unsealedMessageCondition("message")+" ORDER BY recu_le DESC, id DESC")
	if err != nil {
		return nil, err
	}
	for _, row := range msgRows {
		if doc, ok := core.MessageDocument(mustInt(row, "id"), rowTextValue(row, "objet"), rowTextValue(row, "corps_texte")); ok {
			docs = append(docs, doc)
		}
	}
	return docs, nil
}

// loadAllSearchFiches is every document that is not a message, by table then id.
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

// SearchProgress counts the documents, the indexed ones and the pending ones, with the last batch: the figures
// SearchState gives, without what only `search state` shows. The messages are counted as they are read, never
// held, and only one with a vector has its head hashed.
func (d *DB) SearchProgress(ctx context.Context, model string, loc *time.Location) (SearchProgressReport, error) {
	if strings.TrimSpace(model) == "" {
		model = core.DefaultSearchModel
	}
	var report SearchProgressReport
	err := d.readConn(ctx, func(c *sql.Conn) error {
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

// countSearchMessages adds the message documents and the pending ones to the report.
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
	rows, err := rowMap(ctx, c, "SELECT objet_table, objet_id, hash_texte FROM embedding WHERE modele=?", model)
	if err != nil {
		return nil, err
	}
	out := make(map[core.SearchKey]string, len(rows))
	for _, row := range rows {
		out[core.SearchKey{Table: rowTextValue(row, "objet_table"), ID: mustInt(row, "objet_id")}] = rowTextValue(row, "hash_texte")
	}
	return out, nil
}

func readSearchSplitSources(ctx context.Context, c *sql.Conn, model string) (map[core.SearchKey]string, error) {
	rows, err := rowMap(ctx, c, "SELECT objet_table, objet_id, source FROM embedding_objet WHERE modele=?", model)
	if err != nil {
		return nil, err
	}
	out := make(map[core.SearchKey]string, len(rows))
	for _, row := range rows {
		out[core.SearchKey{Table: rowTextValue(row, "objet_table"), ID: mustInt(row, "objet_id")}] = rowTextValue(row, "source")
	}
	return out, nil
}

func collectLostSearchKeys(orphans []core.SearchKey, splits map[core.SearchKey]string, docSet map[core.SearchKey]bool) []core.SearchKey {
	seen := map[core.SearchKey]bool{}
	out := []core.SearchKey{}
	for _, k := range orphans {
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	for k := range splits {
		if !docSet[k] && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Table != out[j].Table {
			return out[i].Table < out[j].Table
		}
		return out[i].ID < out[j].ID
	})
	return out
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
