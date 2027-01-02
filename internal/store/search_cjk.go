//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"

	"github.com/human-in-command/visum/internal/core"
)

func fieldText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case *string:
		if x != nil {
			return *x
		}
	case []byte:
		return string(x)
	}
	return ""
}

func syncMessageCJKOnConn(ctx context.Context, c *sql.Conn, id int64, subject, body string) error {
	if _, err := c.ExecContext(ctx, "DELETE FROM message_cjk_fts WHERE rowid=?", id); err != nil {
		return fmt.Errorf("clear CJK index for message #%d: %w", id, err)
	}
	if core.ContainsCJK(subject) || core.ContainsCJK(body) {
		if _, err := c.ExecContext(ctx,
			"INSERT INTO message_cjk_fts (rowid, objet, corps_texte) VALUES (?,?,?)",
			id, nullString(core.SegmentCJKForFTS(subject)), nullString(core.SegmentCJKForFTS(body))); err != nil {
			return fmt.Errorf("index CJK text for message #%d: %w", id, err)
		}
	}
	if _, err := c.ExecContext(ctx, "DELETE FROM message_cjk_dirty WHERE message_id=?", id); err != nil {
		return fmt.Errorf("clear CJK dirty mark for message #%d: %w", id, err)
	}
	return nil
}

func syncMessageCJKByIDOnConn(ctx context.Context, c *sql.Conn, id int64) error {
	row, err := oneRow(ctx, c, "SELECT objet, corps_texte FROM message WHERE id=?", id)
	if err != nil || row == nil {
		return err
	}
	return syncMessageCJKOnConn(ctx, c, id, rowString(row, "objet"), rowString(row, "corps_texte"))
}

func syncInsertedMessageCJKOnConn(ctx context.Context, c *sql.Conn, id int64, values []Field) error {
	var subject, body string
	for _, f := range values {
		switch f.Name {
		case "objet":
			subject = fieldText(f.Value)
		case "corps_texte":
			body = fieldText(f.Value)
		}
	}
	if !core.ContainsCJK(subject) && !core.ContainsCJK(body) {
		return nil
	}
	return syncMessageCJKOnConn(ctx, c, id, subject, body)
}

func syncUpdatedMessageCJKOnConn(ctx context.Context, c *sql.Conn, id int64, before map[string]any, changedFields []Field) error {
	subject := rowString(before, "objet")
	body := rowString(before, "corps_texte")
	textChanged := false
	for _, f := range changedFields {
		switch f.Name {
		case "objet":
			subject = fieldText(f.Value)
			textChanged = true
		case "corps_texte":
			body = fieldText(f.Value)
			textChanged = true
		}
	}
	if !textChanged {
		return nil
	}
	return syncMessageCJKOnConn(ctx, c, id, subject, body)
}

func hasDirtyCJK(ctx context.Context, c *sql.Conn) (bool, error) {
	var one int
	err := c.QueryRowContext(ctx, "SELECT 1 FROM message_cjk_dirty LIMIT 1").Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

type dirtyCJKRow struct {
	id      int64
	subject string
	body    string
}

func loadDirtyCJKRows(ctx context.Context, c *sql.Conn) ([]dirtyCJKRow, error) {
	rows, err := rowMap(ctx, c,
		"SELECT m.id, m.objet, m.corps_texte FROM message_cjk_dirty d "+
			"JOIN message m ON m.id=d.message_id WHERE "+unsealedMessageCondition("m"))
	if err != nil {
		return nil, err
	}
	out := make([]dirtyCJKRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, dirtyCJKRow{
			id:      mustInt(row, "id"),
			subject: rowString(row, "objet"),
			body:    rowString(row, "corps_texte"),
		})
	}
	return out, nil
}

func unitWordWeights(words []string) *core.WeightedWords {
	weights := make(map[string]float64, len(words))
	for _, word := range words {
		weights[word] = 1
	}
	return core.NewWeightedWordsOrdered(words, weights, false)
}

func hasCJKIndexOnConn(ctx context.Context, c *sql.Conn) (bool, error) {
	var one int
	err := c.QueryRowContext(ctx, "SELECT 1 FROM message_cjk_fts LIMIT 1").Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func searchWordCountSQL(ftsExpr, cjkExpr string, includeCJK bool) string {
	if !includeCJK {
		return "SELECT COUNT(*) FROM " + ftsExpr + " WHERE message_fts MATCH ?"
	}
	return "SELECT COUNT(*) FROM (" +
		"SELECT message_fts.rowid AS id FROM " + ftsExpr + " WHERE message_fts MATCH ? " +
		"UNION " +
		"SELECT message_cjk_fts.rowid AS id FROM " + cjkExpr + " WHERE message_cjk_fts MATCH ?" +
		")"
}

func searchWordIDsSQL(ftsExpr, cjkExpr string, includeCJK bool) string {
	if !includeCJK {
		return "SELECT message_fts.rowid AS id FROM " + ftsExpr + " WHERE message_fts MATCH ?"
	}
	return "SELECT message_fts.rowid AS id FROM " + ftsExpr + " WHERE message_fts MATCH ? " +
		"UNION " +
		"SELECT message_cjk_fts.rowid AS id FROM " + cjkExpr + " WHERE message_cjk_fts MATCH ?"
}

func searchLexicalSQL(ftsExpr, cjkExpr string, includeCJK bool) string {
	if !includeCJK {
		return "SELECT message_fts.rowid AS id FROM " + ftsExpr +
			" WHERE message_fts MATCH ? ORDER BY bm25(message_fts), message_fts.rowid LIMIT ?"
	}
	return "SELECT id FROM (" +
		"SELECT message_fts.rowid AS id, bm25(message_fts) AS score FROM " + ftsExpr + " WHERE message_fts MATCH ? " +
		"UNION ALL " +
		"SELECT message_cjk_fts.rowid AS id, bm25(message_cjk_fts) AS score FROM " + cjkExpr + " WHERE message_cjk_fts MATCH ?" +
		") GROUP BY id ORDER BY MIN(score), id LIMIT ?"
}

func (d *DB) countSearchWordOnConn(ctx context.Context, c *sql.Conn, word string) int64 {
	return d.countSearchWordsOnConn(ctx, c, []string{word})[word]
}

func (d *DB) countSearchWordsOnConn(ctx context.Context, c *sql.Conn, words []string) map[string]int64 {
	counts := make(map[string]int64, len(words))
	if len(words) == 0 {
		return counts
	}
	dirty, derr := hasDirtyCJK(ctx, c)
	if derr != nil {
		dirty = false
	}
	hasCJK, cerr := hasCJKIndexOnConn(ctx, c)
	if cerr != nil {
		hasCJK = true
	}
	var dirtyRows []dirtyCJKRow
	var dirtyLoadErr error
	if dirty {
		dirtyRows, dirtyLoadErr = loadDirtyCJKRows(ctx, c)
	}
	for _, word := range words {
		if _, done := counts[word]; done {
			continue
		}
		counts[word] = d.countOneSearchWordOnConn(ctx, c, word, hasCJK, dirty, dirtyRows, dirtyLoadErr)
	}
	return counts
}

func (d *DB) countOneSearchWordOnConn(ctx context.Context, c *sql.Conn, word string,
	hasCJK, dirty bool, dirtyRows []dirtyCJKRow, dirtyLoadErr error) int64 {
	ftsQuery := core.LexicalQuery([]string{word})
	if !dirty {
		args := []any{ftsQuery}
		if hasCJK {
			args = append(args, ftsQuery)
		}
		var count int64
		if err := c.QueryRowContext(ctx,
			searchWordCountSQL(d.messageFTS(), d.messageCJKFTS(), hasCJK), args...).Scan(&count); err != nil {
			return 0
		}
		return count
	}
	ids, qerr := d.searchWordIDsOnConn(ctx, c, ftsQuery, hasCJK)
	if qerr != nil {
		return 0
	}
	if dirtyLoadErr != nil {
		return int64(len(ids))
	}
	weighted := unitWordWeights([]string{word})
	for _, row := range dirtyRows {
		if weighted.Part(row.subject+"\n"+row.body) > 0 {
			ids[row.id] = true
		}
	}
	return int64(len(ids))
}

func (d *DB) searchWordIDsOnConn(ctx context.Context, c *sql.Conn, ftsQuery string, includeCJK bool) (map[int64]bool, error) {
	args := []any{ftsQuery}
	if includeCJK {
		args = append(args, ftsQuery)
	}
	rows, err := c.QueryContext(ctx, searchWordIDsSQL(d.messageFTS(), d.messageCJKFTS(), includeCJK), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	ids := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids[id] = true
	}
	return ids, rows.Err()
}

func (d *DB) searchLexicalOnConn(ctx context.Context, c *sql.Conn, words []string, limit int) ([]core.SearchKey, error) {
	ftsQuery := core.LexicalQuery(words)
	out, seen, err := d.queryLexicalKeysOnConn(ctx, c, ftsQuery, limit)
	if err != nil {
		return nil, err
	}
	dirty, derr := hasDirtyCJK(ctx, c)
	if derr != nil {
		return nil, derr
	}
	if !dirty || len(out) >= limit {
		return out, nil
	}
	dirtyRows, derr := loadDirtyCJKRows(ctx, c)
	if derr != nil {
		return nil, derr
	}
	return appendDirtyLexicalCandidates(out, seen, dirtyRows, words, limit), nil
}

func (d *DB) queryLexicalKeysOnConn(ctx context.Context, c *sql.Conn, ftsQuery string, limit int) ([]core.SearchKey, map[int64]bool, error) {
	out := []core.SearchKey{}
	seen := map[int64]bool{}
	hasCJK, cerr := hasCJKIndexOnConn(ctx, c)
	if cerr != nil {
		hasCJK = true
	}
	args := []any{ftsQuery, limit}
	if hasCJK {
		args = []any{ftsQuery, ftsQuery, limit}
	}
	rows, qerr := c.QueryContext(ctx, searchLexicalSQL(d.messageFTS(), d.messageCJKFTS(), hasCJK), args...)
	if qerr != nil {
		return out, seen, nil
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		if serr := rows.Scan(&id); serr != nil {
			return nil, nil, fmt.Errorf("read a lexical candidate: %w", serr)
		}
		seen[id] = true
		out = append(out, core.SearchKey{Table: "message", ID: id})
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return out, seen, nil
}

func appendDirtyLexicalCandidates(out []core.SearchKey, seen map[int64]bool,
	dirtyRows []dirtyCJKRow, words []string, limit int) []core.SearchKey {
	type scoredDirty struct {
		id    int64
		score float64
	}
	weighted := unitWordWeights(words)
	matched := []scoredDirty{}
	for _, row := range dirtyRows {
		if seen[row.id] {
			continue
		}
		if score := weighted.Part(row.subject + "\n" + row.body); score > 0 {
			matched = append(matched, scoredDirty{id: row.id, score: score})
		}
	}
	sort.SliceStable(matched, func(i, j int) bool {
		if matched[i].score != matched[j].score {
			return matched[i].score > matched[j].score
		}
		return matched[i].id < matched[j].id
	})
	for _, item := range matched {
		if len(out) >= limit {
			break
		}
		out = append(out, core.SearchKey{Table: "message", ID: item.id})
	}
	return out
}

type messageSearchCandidate struct {
	id         int64
	receivedAt string
	row        map[string]any
	excerpt    string
}

func sortMessageRowsDesc(rows []map[string]any, limit int) []map[string]any {
	sort.SliceStable(rows, func(i, j int) bool {
		ri, rj := rowString(rows[i], "recu_le"), rowString(rows[j], "recu_le")
		if ri != rj {
			return ri > rj
		}
		return mustInt(rows[i], "id") > mustInt(rows[j], "id")
	})
	if len(rows) > limit {
		return rows[:limit]
	}
	return rows
}

func (d *DB) messageSearchOnConn(ctx context.Context, c *sql.Conn, text, ftsQuery string, limit int) ([]messageSearchCandidate, error) {
	ftsRows, err := rowMap(ctx, c,
		"SELECT m.*, c.titre AS canal_titre, c.type AS canal_type "+
			"FROM message_fts JOIN message m ON m.id=message_fts.rowid "+
			"LEFT JOIN canal c ON c.id=m.canal_id WHERE message_fts MATCH ? AND "+
			unsealedMessageCondition("m")+" ORDER BY m.recu_le DESC, m.id DESC LIMIT ?",
		ftsQuery, limit)
	if err != nil {
		return nil, err
	}
	hasCJK, err := hasCJKIndexOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	var cjkRows []map[string]any
	if hasCJK {
		cjkRows, err = rowMap(ctx, c,
			"SELECT m.*, c.titre AS canal_titre, c.type AS canal_type "+
				"FROM message_cjk_fts JOIN message m ON m.id=message_cjk_fts.rowid "+
				"LEFT JOIN canal c ON c.id=m.canal_id WHERE message_cjk_fts MATCH ? AND "+
				unsealedMessageCondition("m")+" ORDER BY m.recu_le DESC, m.id DESC LIMIT ?",
			ftsQuery, limit)
		if err != nil {
			return nil, err
		}
	}
	candidates := make([]messageSearchCandidate, 0, len(ftsRows)+len(cjkRows))
	seen := make(map[int64]bool, len(ftsRows)+len(cjkRows))
	for _, row := range ftsRows {
		id := mustInt(row, "id")
		seen[id] = true
		candidates = append(candidates, messageSearchCandidate{
			id: id, receivedAt: rowString(row, "recu_le"), row: row,
			excerpt: core.MessageSearchExcerpt(rowString(row, "corps_texte"), text),
		})
	}
	for _, row := range cjkRows {
		id := mustInt(row, "id")
		if seen[id] {
			continue
		}
		seen[id] = true
		candidates = append(candidates, messageSearchCandidate{
			id: id, receivedAt: rowString(row, "recu_le"), row: row,
			excerpt: core.MessageSearchExcerpt(rowString(row, "corps_texte"), text),
		})
	}
	dirty, err := hasDirtyCJK(ctx, c)
	if err != nil {
		return nil, err
	}
	if dirty {
		dirtyRows, err := rowMap(ctx, c,
			"SELECT m.*, c.titre AS canal_titre, c.type AS canal_type "+
				"FROM message_cjk_dirty d JOIN message m ON m.id=d.message_id "+
				"LEFT JOIN canal c ON c.id=m.canal_id WHERE "+
				unsealedMessageCondition("m")+" ORDER BY m.recu_le DESC, m.id DESC")
		if err != nil {
			return nil, err
		}
		for _, row := range dirtyRows {
			id := mustInt(row, "id")
			if seen[id] || !core.MatchesAllFTSWords(rowString(row, "objet"), rowString(row, "corps_texte"), text) {
				continue
			}
			seen[id] = true
			candidates = append(candidates, messageSearchCandidate{
				id: id, receivedAt: rowString(row, "recu_le"), row: row,
				excerpt: core.MessageSearchExcerpt(rowString(row, "corps_texte"), text),
			})
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].receivedAt != candidates[j].receivedAt {
			return candidates[i].receivedAt > candidates[j].receivedAt
		}
		return candidates[i].id > candidates[j].id
	})
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}
	return candidates, nil
}

func (d *DB) mailSearchLocalOnConn(ctx context.Context, c *sql.Conn, query, ftsQuery string, max int) ([]map[string]any, error) {
	ftsRows, err := rowMap(ctx, c,
		"SELECT m.* FROM message_fts JOIN message m ON m.id=message_fts.rowid "+
			"JOIN canal c ON c.id=m.canal_id WHERE c.type='conversation_mail' AND message_fts MATCH ? AND "+
			unsealedMessageCondition("m")+" ORDER BY m.recu_le DESC, m.id DESC LIMIT ?", ftsQuery, max)
	if err != nil {
		return nil, err
	}
	hasCJK, err := hasCJKIndexOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	var cjkRows []map[string]any
	if hasCJK {
		cjkRows, err = rowMap(ctx, c,
			"SELECT m.* FROM message_cjk_fts JOIN message m ON m.id=message_cjk_fts.rowid "+
				"JOIN canal c ON c.id=m.canal_id WHERE c.type='conversation_mail' AND message_cjk_fts MATCH ? AND "+
				unsealedMessageCondition("m")+" ORDER BY m.recu_le DESC, m.id DESC LIMIT ?", ftsQuery, max)
		if err != nil {
			return nil, err
		}
	}
	merged := make([]map[string]any, 0, len(ftsRows)+len(cjkRows))
	seen := make(map[int64]bool, len(ftsRows)+len(cjkRows))
	for _, row := range ftsRows {
		id := mustInt(row, "id")
		seen[id] = true
		merged = append(merged, row)
	}
	for _, row := range cjkRows {
		id := mustInt(row, "id")
		if seen[id] {
			continue
		}
		seen[id] = true
		merged = append(merged, row)
	}
	dirty, err := hasDirtyCJK(ctx, c)
	if err != nil {
		return nil, err
	}
	if dirty {
		dirtyRows, err := rowMap(ctx, c,
			"SELECT m.* FROM message_cjk_dirty d JOIN message m ON m.id=d.message_id "+
				"JOIN canal c ON c.id=m.canal_id WHERE c.type='conversation_mail' AND "+
				unsealedMessageCondition("m")+" ORDER BY m.recu_le DESC, m.id DESC")
		if err != nil {
			return nil, err
		}
		for _, row := range dirtyRows {
			id := mustInt(row, "id")
			if seen[id] || !core.MatchesAllFTSWords(rowString(row, "objet"), rowString(row, "corps_texte"), query) {
				continue
			}
			seen[id] = true
			merged = append(merged, row)
		}
	}
	return sortMessageRowsDesc(merged, max), nil
}
