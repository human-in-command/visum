//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"

	"github.com/human-in-command/visum/internal/core"
)

func learningCorrectionsOnConn(ctx context.Context, c *sql.Conn, refus, since string) ([]core.RuleCorrection, error) {
	correctionRows, err := rowMap(ctx, c, learningCorrectionRowsSQL(refus), since)
	if err != nil {
		return nil, err
	}
	corrections := []core.RuleCorrection{}
	for _, row := range correctionRows {
		targets, err := learningCorrectionContextOnConn(ctx, c, row)
		if err != nil {
			return nil, err
		}
		corrections = append(corrections, core.RuleCorrection{ID: mustInt(row, "id"), At: rowString(row, "le"), Context: targets})
	}
	return corrections, nil
}

func learningCorrectionContextOnConn(ctx context.Context, c *sql.Conn, row map[string]any) (core.RuleTargetSet, error) {
	canalID := mustInt(row, "canal_id")
	memberRows, err := rowMap(ctx, c,
		"SELECT personne_id FROM canal_membre WHERE canal_id=? AND parti_le IS NULL AND personne_id IS NOT NULL", canalID)
	if err != nil {
		return core.RuleTargetSet{}, err
	}
	targets := core.RuleTargetSet{Discussion: []int64{canalID}}
	for _, member := range memberRows {
		if pid, ok := mapInt(member, "personne_id"); ok {
			targets.Person = append(targets.Person, pid)
		}
	}
	if auteur, ok := mapInt(row, "auteur"); ok {
		targets.Person = append(targets.Person, auteur)
	}
	if topicID, ok := mapInt(row, "sujet_id"); ok {
		targets.Topic = []int64{topicID}
	}
	return targets, nil
}

func learningWrittenOnConn(ctx context.Context, c *sql.Conn, loaded []loadedRule, since string) ([]core.RuleWritten, error) {
	written := []core.RuleWritten{}
	for _, entry := range loaded {
		written = append(written, core.RuleWritten{At: entry.rule.CreatedAt, Targets: entry.rule.Targets})
	}
	for _, table := range []string{"fait_personne", "style_titulaire"} {
		rows, err := rowMap(ctx, c, learningWrittenSQL(table), since)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			item := core.RuleWritten{At: rowString(row, "cree_le")}
			if pid, ok := mapInt(row, "personne_id"); ok {
				item.Targets.Person = []int64{pid}
			}
			written = append(written, item)
		}
	}
	return written, nil
}

func learningShownSpansOnConn(ctx context.Context, c *sql.Conn) ([]core.RuleShownSpan, error) {
	spanRows, err := rowMap(ctx, c,
		"SELECT rule_id, moment, MIN(cree_le) AS debut, MAX(cree_le) AS fin FROM rule_shown GROUP BY rule_id, moment")
	if err != nil {
		return nil, err
	}
	spans := []core.RuleShownSpan{}
	for _, row := range spanRows {
		spans = append(spans, core.RuleShownSpan{
			RuleID: mustInt(row, "rule_id"), Moment: rowString(row, "moment"),
			Start: rowString(row, "debut"), End: rowString(row, "fin"),
		})
	}
	return spans, nil
}

func learningAttachedAtOnConn(ctx context.Context, c *sql.Conn) (map[int64]string, error) {
	attachRows, err := rowMap(ctx, c,
		"SELECT ligne_id, MAX(le) AS le FROM historique WHERE table_nom='rule' AND champ='rattachement' GROUP BY ligne_id")
	if err != nil {
		return nil, err
	}
	attachedAt := map[int64]string{}
	for _, row := range attachRows {
		attachedAt[mustInt(row, "ligne_id")] = rowString(row, "le")
	}
	return attachedAt, nil
}

func learningIDsOnConn(ctx context.Context, c *sql.Conn, query string, args ...any) ([]int64, error) {
	rows, err := rowMap(ctx, c, query, args...)
	if err != nil {
		return nil, err
	}
	ids := []int64{}
	for _, row := range rows {
		ids = append(ids, mustInt(row, "id"))
	}
	return ids, nil
}

func learningMisfollowedOnConn(ctx context.Context, c *sql.Conn, refus, since string) (map[int64]int, error) {
	misfollowedRows, err := rowMap(ctx, c, learningMisfollowedSQL(refus), since)
	if err != nil {
		return nil, err
	}
	misfollowed := map[int64]int{}
	for _, row := range misfollowedRows {
		misfollowed[mustInt(row, "rule_id")] = int(mustInt(row, "n"))
	}
	return misfollowed, nil
}
