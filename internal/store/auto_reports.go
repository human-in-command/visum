// The unreported automatic sends of the checkpoint (`comptes_rendus_envois_auto`): what each one is, to whom, when and
// what was sent.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// AutoReportEntry is one automatic send not yet reported to the owner.
type AutoReportEntry struct {
	SendID    int64
	AtLocal   string
	Channel   *string
	Mark      *string
	Mandate   *string
	MessageID *int64
	Simulated bool
	Http      *int64
	Reports   core.PhaseReports
	Text      *string // what was sent, as confirmed at its pre-flight; nil when none is kept
}

// autoReportsSQL reads the unreported automatic sends of the checkpoint, sealed send records hidden (#695). Pure SQL text.
func autoReportsSQL() string {
	return "SELECT e.id, e.le, e.mandat_id, e.message_id, e.marque, e.simule, e.http, e.canal_id, c.titre AS canal, " +
		"m.titre AS mandat, m.supervision AS supervision, e.client_key_id, m.client_key_id AS mandat_client_key_id, " +
		"(SELECT p.texte_confirme FROM preflight p WHERE p.envoi_id=e.id ORDER BY p.id DESC LIMIT 1) AS texte " +
		"FROM envoi e LEFT JOIN canal c ON c.id=e.canal_id " +
		"LEFT JOIN mandat m ON m.id=e.mandat_id LEFT JOIN proposition pr ON pr.id=e.proposition_id " +
		"WHERE e.mode='auto' AND e.simule=0 AND e.type='message' AND COALESCE(c.type,'')<>'notes' AND " +
		unsealedSendCondition("e") + " AND NOT EXISTS (SELECT 1 FROM lien l WHERE l.objet_table='envoi' AND l.objet_id=e.id AND l.type='compte_rendu') ORDER BY e.id"
}

// autoReports is `comptes_rendus_envois_auto`. cut keeps the lines the reader is shown: (*DB).pathDeliveries for a
// checkpoint a key reads, nil for the count of the owner's wake-up, which weighs every send.
func autoReports(ctx context.Context, c *sql.Conn, loc *time.Location, scope *core.SpaceScope,
	cut func([]map[string]any) []map[string]any) ([]AutoReportEntry, error) {
	rows, err := rowMap(ctx, c, autoReportsSQL())
	if err != nil {
		return nil, err
	}
	if cut != nil {
		rows = cut(rows)
	}
	phaseRow, err := oneRow(ctx, c, "SELECT valeur FROM reglage WHERE cle='phase'")
	if err != nil {
		return nil, err
	}
	phase := "adoption"
	if phaseRow != nil && rowString(phaseRow, "valeur") != "" {
		phase = rowString(phaseRow, "valeur")
	}
	out := make([]AutoReportEntry, 0, len(rows))
	for _, row := range scopedRows(rows, "canal_id", scope) {
		out = append(out, AutoReportEntry{
			SendID: mustInt(row, "id"), AtLocal: textValue(localPtr(rowString(row, "le"), loc)),
			Channel: textPtr(row, "canal"), Mark: textPtr(row, "marque"), Mandate: textPtr(row, "mandat"),
			MessageID: intPtr(row, "message_id"), Simulated: mustInt(row, "simule") != 0,
			Http:    intPtr(row, "http"),
			Reports: core.PhaseReportsFor(phase, rowString(row, "supervision")),
			Text:    textPtr(row, "texte"),
		})
	}
	return out, nil
}
