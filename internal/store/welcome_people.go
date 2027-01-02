package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"

	"github.com/human-in-command/visum/internal/core"
)

func (d *DB) welcomeRulesAndPeople(ctx context.Context, opts WelcomeOptions, tr *core.Translator, result *WelcomeResult) error {
	now, err := core.ParseUTC(opts.NowISO)
	if err != nil {
		return err
	}
	since := core.ToUTCISO(now.AddDate(0, 0, -14))
	var loaded []loadedRule
	var rows []keyPersonRow
	var hidden map[int64]bool
	err = d.readConn(ctx, func(c *sql.Conn) error {
		var qerr error
		loaded, qerr = loadRulesOnConn(ctx, c)
		if qerr != nil {
			return fmt.Errorf("read the welcome rules: %w", qerr)
		}
		rows, qerr = loadKeyPeopleOnConn(ctx, c, since, 15)
		if qerr != nil {
			return fmt.Errorf("read the key people: %w", qerr)
		}
		hidden, qerr = d.hiddenTrustOnConn(ctx, c)
		return qerr
	})
	if err != nil {
		return err
	}
	shown := core.WelcomeRules(storedRulesOf(loaded), opts.NowISO)
	byID := loadedRulesByID(loaded)
	entries := make([]loadedRule, 0, len(shown))
	for _, rule := range shown {
		if entry, ok := byID[rule.ID]; ok {
			entries = append(entries, entry)
		}
	}
	lines := ruleLinesOf(entries, loaded, opts.Location, tr)
	result.Rules = lines
	for _, line := range lines {
		if line.ToSort {
			result.RulesToSort++
		}
	}
	people, err := d.buildWelcomeKeyPeople(ctx, rows, hidden, opts)
	if err != nil {
		return err
	}
	result.KeyPeople = people
	result.KeyPeopleCount = len(rows)
	return nil
}

type keyPersonRow struct {
	id           int64
	slug         sql.NullString
	name         sql.NullString
	function     sql.NullString
	organization sql.NullString
	trust        sql.NullString
	openCases    int64
	toReply      int64
	lastInt      sql.NullString
}

func priorityKeyPeopleSQL() string { //nolint:misspell // SQL schema names shared with Python
	return `WITH open_cases AS (
  SELECT dp.personne_id, COUNT(*) AS n
  FROM dossier_personne dp JOIN dossier d ON d.id=dp.dossier_id
  WHERE d.etat NOT IN ('clos','abandonne')
  GROUP BY dp.personne_id
), to_reply AS (
  SELECT +auteur_personne_id AS personne_id, COUNT(*) AS n
  FROM message
  WHERE statut='a_repondre' AND +auteur_personne_id IS NOT NULL
  GROUP BY +auteur_personne_id
), candidates AS (
  SELECT personne_id FROM open_cases
  UNION SELECT personne_id FROM to_reply
)
SELECT p.id AS personne_id, p.slug, p.nom,
  COALESCE(oc.n, 0) AS dossiers_ouverts,
  COALESCE(tr.n, 0) AS a_repondre
FROM candidates cand
JOIN personne p ON p.id=cand.personne_id
LEFT JOIN open_cases oc ON oc.personne_id=p.id
LEFT JOIN to_reply tr ON tr.personne_id=p.id
WHERE p.archive_le IS NULL AND p.nom IS NOT NULL AND p.est_titulaire<>1 AND p.scelle_le IS NULL
ORDER BY dossiers_ouverts DESC, a_repondre DESC, p.id ASC`
}

func keyPeopleLastInteractionsSQL(n int) string { //nolint:misspell // SQL schema names shared with Python
	ph := placeHolders(n)
	return `SELECT personne_id, MAX(le) AS le FROM (
  SELECT auteur_personne_id AS personne_id, MAX(recu_le) AS le
  FROM message
  WHERE auteur_personne_id IN (` + ph + `) AND ` + lastInteractionMessageFilter + `
  GROUP BY auteur_personne_id
  UNION ALL SELECT personne_id, MAX(le) AS le
  FROM journal
  WHERE personne_id IN (` + ph + `) AND type='interaction'
  GROUP BY personne_id
  UNION ALL SELECT jp.personne_id, MAX(j.le) AS le
  FROM journal_personne jp JOIN journal j ON j.id=jp.journal_id
  WHERE jp.personne_id IN (` + ph + `)
  GROUP BY jp.personne_id
) GROUP BY personne_id`
}

func keyPeopleFactsSQL(n int) string { //nolint:misspell // SQL schema names shared with Python
	return `SELECT p.id,
  (SELECT valeur FROM fait_personne f WHERE f.personne_id=p.id AND f.attribut='fonction' AND f.valide_au IS NULL) AS fonction,
  (SELECT valeur FROM fait_personne f WHERE f.personne_id=p.id AND f.attribut='organisation' AND f.valide_au IS NULL) AS organisation,
  (SELECT niveau FROM confiance c WHERE c.personne_id=p.id AND c.valide_au IS NULL) AS confiance
FROM personne p WHERE p.id IN (` + placeHolders(n) + `)`
}

func prunePriorityKeyPeople(rows []keyPersonRow, limit int) []keyPersonRow {
	if len(rows) <= limit || limit <= 0 {
		return rows
	}
	cutCases := rows[limit-1].openCases
	cutReply := rows[limit-1].toReply
	end := limit
	for end < len(rows) && rows[end].openCases == cutCases && rows[end].toReply == cutReply {
		end++
	}
	return rows[:end]
}

func sortKeyPeopleRows(rows []keyPersonRow) {
	sort.Slice(rows, func(i, j int) bool {
		a, b := &rows[i], &rows[j]
		if a.openCases != b.openCases {
			return a.openCases > b.openCases
		}
		if a.toReply != b.toReply {
			return a.toReply > b.toReply
		}
		if a.lastInt.Valid != b.lastInt.Valid {
			return a.lastInt.Valid
		}
		if a.lastInt.Valid && a.lastInt.String != b.lastInt.String {
			return a.lastInt.String > b.lastInt.String
		}
		return a.id < b.id
	})
}

func loadPriorityKeyPeopleOnConn(ctx context.Context, c *sql.Conn) (out []keyPersonRow, err error) {
	rows, err := c.QueryContext(ctx, priorityKeyPeopleSQL())
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var r keyPersonRow
		if err := rows.Scan(&r.id, &r.slug, &r.name, &r.openCases, &r.toReply); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func loadKeyPeopleLastInteractionsOnConn(ctx context.Context, c *sql.Conn, ids []int64) (map[int64]sql.NullString, error) {
	lastByID := make(map[int64]sql.NullString, len(ids))
	for _, chunk := range core.ChunkSlice(ids, 250) {
		args := make([]any, 0, len(chunk)*3)
		chunkArgs := int64Args(chunk)
		args = append(args, chunkArgs...)
		args = append(args, chunkArgs...)
		args = append(args, chunkArgs...)
		if err := scanKeyPeopleLastChunk(ctx, c, keyPeopleLastInteractionsSQL(len(chunk)), args, lastByID); err != nil {
			return nil, err
		}
	}
	return lastByID, nil
}

func scanKeyPeopleLastChunk(ctx context.Context, c *sql.Conn, query string, args []any, dst map[int64]sql.NullString) (err error) {
	rows, err := c.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var id int64
	var le sql.NullString
	for rows.Next() {
		if err := rows.Scan(&id, &le); err != nil {
			return err
		}
		dst[id] = le
	}
	return rows.Err()
}

func fillKeyPeopleFactsOnConn(ctx context.Context, c *sql.Conn, winners []keyPersonRow) (err error) {
	if len(winners) == 0 {
		return nil
	}
	ids := make([]int64, len(winners))
	for i, w := range winners {
		ids[i] = w.id
	}
	rows, err := c.QueryContext(ctx, keyPeopleFactsSQL(len(ids)), int64Args(ids)...)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	type personFacts struct{ fn, org, trust sql.NullString }
	byID := make(map[int64]personFacts, len(winners))
	for rows.Next() {
		var id int64
		var f personFacts
		if err := rows.Scan(&id, &f.fn, &f.org, &f.trust); err != nil {
			return err
		}
		byID[id] = f
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range winners {
		f := byID[winners[i].id]
		winners[i].function = f.fn
		winners[i].organization = f.org
		winners[i].trust = f.trust
	}
	return nil
}

func scanKeyPeopleQueryOnConn(ctx context.Context, c *sql.Conn, since string, limit int) (out []keyPersonRow, err error) {
	rows, err := c.QueryContext(ctx, keyPeopleSQL(), since, since, limit)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var r keyPersonRow
		if err := rows.Scan(&r.id, &r.slug, &r.name, &r.function, &r.organization, &r.trust,
			&r.openCases, &r.toReply, &r.lastInt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func loadKeyPeopleOnConn(ctx context.Context, c *sql.Conn, since string, limit int) ([]keyPersonRow, error) {
	priority, err := loadPriorityKeyPeopleOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	if len(priority) < limit {
		return scanKeyPeopleQueryOnConn(ctx, c, since, limit)
	}
	kept := prunePriorityKeyPeople(priority, limit)
	ids := make([]int64, len(kept))
	for i, r := range kept {
		ids[i] = r.id
	}
	lastByID, err := loadKeyPeopleLastInteractionsOnConn(ctx, c, ids)
	if err != nil {
		return nil, err
	}
	for i := range kept {
		kept[i].lastInt = lastByID[kept[i].id]
	}
	sortKeyPeopleRows(kept)
	winners := kept[:limit]
	if err := fillKeyPeopleFactsOnConn(ctx, c, winners); err != nil {
		return nil, err
	}
	return winners, nil
}

func scannedTextPtr(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	s := v.String
	return &s
}

func keyPeopleSQL() string { //nolint:misspell // SQL schema names shared with Python
	return `WITH open_cases AS (
  SELECT dp.personne_id, COUNT(*) AS n
  FROM dossier_personne dp JOIN dossier d ON d.id=dp.dossier_id
  WHERE d.etat NOT IN ('clos','abandonne')
  GROUP BY dp.personne_id
), to_reply AS (
  SELECT +auteur_personne_id AS personne_id, COUNT(*) AS n
  FROM message
  WHERE statut='a_repondre' AND +auteur_personne_id IS NOT NULL
  GROUP BY +auteur_personne_id
), journal_last AS (
  SELECT personne_id, MAX(le) AS le FROM (
    SELECT personne_id, le FROM journal WHERE personne_id IS NOT NULL AND type='interaction'
    UNION ALL SELECT jp.personne_id, j.le FROM journal_personne jp JOIN journal j ON j.id=jp.journal_id
  ) GROUP BY personne_id
), recent_int AS (
  SELECT personne_id, MAX(le) AS le FROM (
    SELECT personne_id, le FROM journal_last WHERE le>=?
    UNION ALL SELECT m.auteur_personne_id, m.recu_le FROM canal c CROSS JOIN message m ON m.canal_id=c.id
      WHERE m.recu_le>=? AND m.auteur_personne_id IS NOT NULL
        AND COALESCE(m.emetteur,'') NOT IN ('assistant','assistant_presume')
  ) GROUP BY personne_id
), candidates AS (
  SELECT personne_id FROM open_cases
  UNION SELECT personne_id FROM to_reply
  UNION SELECT personne_id FROM recent_int
), ranked AS (
  SELECT p.id AS personne_id, p.slug, p.nom,
    COALESCE(oc.n, 0) AS dossiers_ouverts,
    COALESCE(tr.n, 0) AS a_repondre,
    COALESCE(ri.le, (SELECT MAX(le) FROM (
      SELECT jl.le AS le
      UNION ALL SELECT MAX(recu_le) FROM message
        WHERE auteur_personne_id=p.id AND ` + lastInteractionMessageFilter + `
    ))) AS derniere_interaction
  FROM candidates cand
  JOIN personne p ON p.id=cand.personne_id
  LEFT JOIN open_cases oc ON oc.personne_id=p.id
  LEFT JOIN to_reply tr ON tr.personne_id=p.id
  LEFT JOIN recent_int ri ON ri.personne_id=p.id
  LEFT JOIN journal_last jl ON jl.personne_id=p.id
  WHERE p.archive_le IS NULL AND p.nom IS NOT NULL AND p.est_titulaire<>1 AND p.scelle_le IS NULL
  ORDER BY dossiers_ouverts DESC, a_repondre DESC, derniere_interaction DESC, p.id ASC
  LIMIT ?
)
SELECT r.personne_id, r.slug, r.nom,
  (SELECT valeur FROM fait_personne f WHERE f.personne_id=r.personne_id AND f.attribut='fonction' AND f.valide_au IS NULL) AS fonction,
  (SELECT valeur FROM fait_personne f WHERE f.personne_id=r.personne_id AND f.attribut='organisation' AND f.valide_au IS NULL) AS organisation,
  (SELECT niveau FROM confiance c WHERE c.personne_id=r.personne_id AND c.valide_au IS NULL) AS confiance,
  r.dossiers_ouverts, r.a_repondre, r.derniere_interaction
FROM ranked r
ORDER BY r.dossiers_ouverts DESC, r.a_repondre DESC, r.derniere_interaction DESC, r.personne_id ASC`
}

func (d *DB) buildWelcomeKeyPeople(ctx context.Context, rows []keyPersonRow, hidden map[int64]bool, opts WelcomeOptions) ([]WelcomeKeyPerson, error) {
	out := make([]WelcomeKeyPerson, 0, len(rows))
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.id)
	}
	history := map[int64]map[string]string{}
	if !opts.Short {
		var err error
		history, err = d.PersonHistoryMarkers(ctx, ids, []string{"fonction", "organisation"}) //nolint:misspell // stored fact attributes, shared with Python
		if err != nil {
			return nil, err
		}
	}
	for _, row := range rows {
		trust := row.trust.String
		if trust == "" && !hidden[row.id] {
			trust = "a_qualifier" //nolint:misspell // stored trust level, shared with Python
		}
		person := WelcomeKeyPerson{
			Name: scannedTextPtr(row.name), Slug: scannedTextPtr(row.slug),
			Function: scannedTextPtr(row.function), Organization: scannedTextPtr(row.organization),
			Trust: trust, OpenCases: row.openCases, ToReply: row.toReply,
			LastInteraction: localPtr(row.lastInt.String, opts.Location),
		}
		if !opts.Short {
			if markers, ok := history[row.id]; ok {
				person.History = markers
			}
		}
		out = append(out, person)
	}
	return out, nil
}

func (d *DB) welcomeLearning(ctx context.Context, opts WelcomeOptions, tr *core.Translator, result *WelcomeResult) (core.LearningProactiveBlock, error) {
	signals, err := d.LearningSignals(ctx, LearningSignalOptions{
		NowISO: opts.NowISO, WindowDays: opts.LearningWindow, Limit: opts.LearningLimit,
		DefaultWindowDays: opts.LearningWindowDays, DefaultCap: opts.LearningCap,
		IntervalDays: opts.LearningIntervalDays, EmbeddingModel: opts.EmbeddingModel,
		Location: opts.Location, Translator: tr,
	})
	if err != nil {
		return core.LearningProactiveBlock{}, err
	}
	lastISO, err := d.learningLastMaintenance(ctx)
	if err != nil {
		return core.LearningProactiveBlock{}, err
	}
	result.LearningLastISO = lastISO
	interval := signals.IntervalDays
	selection := core.LearningSelection{
		Active:    make([]core.LearningSignal, signals.ActiveTotal),
		Masked:    make([]core.LearningSignal, signals.MaskedTotal),
		Selection: signals.Signals,
		ByFamily:  signals.ByFamily,
	}
	block := core.LearningProactiveBlockFor(selection, lastISO, signals.LastMaintenanceLocal, opts.NowISO, interval, tr)
	if opts.Short {
		block.Signals = nil
	}
	return block, nil
}

// "" when never done.
func (d *DB) learningLastMaintenance(ctx context.Context) (string, error) {
	var value string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c,
			"SELECT valeur FROM curseur WHERE systeme='apprentissage' AND compte_id=0 AND cle='"+"dernier_entre"+"tien'")
		if err != nil {
			return err
		}
		if row != nil {
			value = rowString(row, "valeur")
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("read the last learning maintenance: %w", err)
	}
	return value, nil
}
