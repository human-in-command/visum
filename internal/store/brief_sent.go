//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type BriefSentLine struct {
	Proposal   *int64  `json:"proposal"`
	Recipients *string `json:"recipients"`
	AtLocal    *string `json:"at_local"`
	Simulated  bool    `json:"simulated"`
}

func noteBriefDrafts(ctx context.Context, c *sql.Conn, drafts []BriefDraftLine, rows []map[string]any,
	by core.KeyCaller, loc *time.Location, tr *core.Translator) error {
	byID := map[int64]map[string]any{}
	for _, row := range rows {
		byID[mustInt(row, "id")] = row
	}
	for i := range drafts {
		row := byID[drafts[i].Proposal]
		if intPtr(row, "canal_id") == nil {
			continue
		}
		note, err := brouillonNoteLine(ctx, c, row, by, loc, ruleTranslator(tr))
		if err != nil {
			return err
		}
		drafts[i].Note = note
	}
	return nil
}

func briefSentSQL() string {
	return "SELECT e.canal_id, e.proposition_id, e.le, p.destinataires, c.titre FROM envoi e " +
		"LEFT JOIN proposition p ON p.id=e.proposition_id LEFT JOIN canal c ON c.id=e.canal_id " +
		"WHERE e.le>=? AND e.le<? AND e.simule=0 AND e.type IN ('message','mail') AND COALESCE(c.type,'')<>'notes' " +
		"AND ((e.http IS NULL AND e.ref_message IS NOT NULL) OR e.http<300) AND " + unsealedSendCondition("e") +
		" ORDER BY e.le DESC, e.id DESC"
}

func briefSentOfDay(ctx context.Context, c *sql.Conn, nowISO string, loc *time.Location,
	scope *core.SpaceScope) ([]BriefSentLine, error) {
	now, err := core.ParseUTC(nowISO)
	if err != nil {
		return nil, err
	}
	start, end, err := localDayBounds(now, loc)
	if err != nil {
		return nil, err
	}
	rows, err := rowMap(ctx, c, briefSentSQL(), start, end)
	if err != nil {
		return nil, err
	}
	sent := []BriefSentLine{}
	for _, row := range scopedRows(rows, "canal_id", scope) {
		who := textPtr(row, "destinataires")
		if who == nil {
			who = textPtr(row, "titre")
		}
		sent = append(sent, BriefSentLine{Proposal: intPtr(row, "proposition_id"), Recipients: who,
			AtLocal: localPtr(rowString(row, "le"), loc)})
	}
	return sent, nil
}
