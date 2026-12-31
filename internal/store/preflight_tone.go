//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"cmp"
	"context"
	"database/sql"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

const (
	toneHistoryLimit   = 200 // owner's messages
	toneCacheScanLimit = 50  // stored checks
)

// The agent's drafts are left out; a space, when there is one, isolates the history.
func (d *DB) ToneHistory(ctx context.Context, channelType string, spaceID *int64) ([]string, error) {
	query := "SELECT m.corps_texte FROM message m JOIN canal c ON c.id=m.canal_id WHERE c.type=? AND " +
		"(m.emetteur='titulaire' OR (m.emetteur IS NULL AND m.de_titulaire=1)) AND m.corps_texte IS NOT NULL " +
		"AND TRIM(m.corps_texte)<>'' AND " + unsealedMessageCondition("m")
	args := []any{channelType}
	if spaceID != nil {
		query += " AND c.espace_id=?"
		args = append(args, *spaceID)
	}
	query += " ORDER BY m.recu_le DESC LIMIT ?"
	args = append(args, toneHistoryLimit)
	var texts []string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, query, args...)
		for _, row := range rows {
			texts = append(texts, rowString(row, "corps_texte"))
		}
		return err
	})
	return texts, err
}

type ToneRequest struct {
	Text      string // the text as it is bound
	Raw       string // the text as the call gave it, when the check reads that and not the bound one
	Channel   PreflightChannel
	Styles    []core.ToneStyle
	MessageID *int64
	Facts     PreflightFacts
}

type ToneResult struct {
	Value core.Value
	Check core.ToneCheck
}

type cachedTone struct{ stored, at string }

// A failed cache lookup falls back to computing, so the cache never changes the answer.
// found is false for a channel with no tone to check.
func (d *DB) ToneOrReuse(ctx context.Context, req ToneRequest) (result ToneResult, found bool, err error) {
	if req.Channel.Type == "notes" || req.Channel.Type == "agenda" {
		return ToneResult{}, false, nil
	}
	if cached, ok := d.reusableTone(ctx, req); ok {
		return cached, true, nil
	}
	history, err := d.ToneHistory(ctx, req.Channel.Type, req.Channel.SpaceID)
	if err != nil {
		return ToneResult{}, false, err
	}
	check := core.EvaluateTone(cmp.Or(req.Raw, req.Text), req.Channel.Type, history, req.Styles, core.ToneAlertThreshold)
	return ToneResult{Value: core.ToneCheckValue(check), Check: check}, true, nil
}

func (d *DB) reusableTone(ctx context.Context, req ToneRequest) (ToneResult, bool) {
	seal := core.SealText(req.Text)
	candidates := d.toneCandidates(ctx, req, seal)
	if len(candidates) == 0 {
		return ToneResult{}, false
	}
	styleChange, ownerMessage, err := d.toneGuards(ctx, req.Channel)
	if err != nil {
		return ToneResult{}, false
	}
	for _, c := range candidates {
		check, ok := core.ReusableToneCheck(c.stored, c.at, styleChange, ownerMessage)
		if !ok {
			continue
		}
		value, err := core.DecodeJSON(c.stored)
		if err != nil {
			continue
		}
		return ToneResult{Value: value, Check: check}, true
	}
	return ToneResult{}, false
}

func (d *DB) toneCandidates(ctx context.Context, req ToneRequest, seal string) []cachedTone {
	var found []cachedTone
	if req.Facts.TextSeal == seal {
		if stored, ok := toneOfContext(req.Facts.Context); ok {
			found = append(found, cachedTone{stored, cmp.Or(req.Facts.ConfirmedAt, req.Facts.ConsumedAt, req.Facts.CreatedAt)})
		}
	}
	if req.Channel.Ref == "mail-nouveau" { // the pseudo channel of new mails shares no check across pre-flights
		return found
	}
	_ = d.readConn(ctx, func(c *sql.Conn) error {
		query, args := "SELECT texte, tone_check, cree_le FROM proposition WHERE canal_id=? AND tone_check IS NOT NULL "+
			"AND "+unsealedProposalCondition("proposition"), []any{req.Channel.ID}
		if req.MessageID != nil {
			query += " AND message_id=?"
			args = append(args, *req.MessageID)
		}
		proposals, err := rowMap(ctx, c, query+" ORDER BY id DESC LIMIT ?", append(args, toneCacheScanLimit)...)
		if err != nil {
			return err
		}
		for _, row := range proposals {
			if core.NormalizePreflightText(rowString(row, "texte")) == req.Text {
				if stored := rowString(row, "tone_check"); strings.TrimSpace(stored) != "" {
					found = append(found, cachedTone{stored, rowString(row, "cree_le")})
				}
				break
			}
		}
		earlier, err := rowMap(ctx, c, "SELECT contexte, confirme_le, consomme_le, cree_le FROM preflight WHERE canal_id=? AND "+
			"texte_sha256=? AND etat IN ('confirme','consomme') AND "+unsealedPreflightCondition("preflight")+
			" ORDER BY id DESC LIMIT ?", req.Channel.ID, seal, toneCacheScanLimit)
		for _, row := range earlier {
			if stored, ok := toneOfContext(rowString(row, "contexte")); ok {
				found = append(found, cachedTone{stored, cmp.Or(rowString(row, "confirme_le"), rowString(row, "consomme_le"),
					rowString(row, "cree_le"))})
				break
			}
		}
		return err
	})
	return found
}

func toneOfContext(stored string) (string, bool) {
	context, _, ok := core.ParseConfirmContext(stored)
	if !ok {
		return "", false
	}
	value, present := context.Get("tone_check")
	if !present || value.Kind != core.ValueObject {
		return "", false
	}
	text, err := core.PythonJSON(value)
	return text, err == nil
}

func (d *DB) toneGuards(ctx context.Context, channel PreflightChannel) (styleChange, ownerMessage string, err error) {
	err = d.readConn(ctx, func(c *sql.Conn) error {
		style, err := oneRow(ctx, c, "SELECT MAX(v) AS v FROM (SELECT MAX(COALESCE(valide_au, cree_le)) AS v FROM style_titulaire "+
			"UNION ALL SELECT MAX(le) FROM historique WHERE table_nom='style_titulaire')")
		if err != nil {
			return err
		}
		message, err := oneRow(ctx, c, "SELECT MAX(v) AS v FROM (SELECT MAX(m.cree_le) AS v FROM message m "+
			"JOIN canal c ON c.id=m.canal_id WHERE m.de_titulaire=1 AND c.type=? AND c.espace_id IS ? "+
			"UNION ALL SELECT MAX(le) FROM historique WHERE table_nom='message' AND champ='emetteur')",
			channel.Type, int64PtrOrNil(channel.SpaceID))
		if err != nil {
			return err
		}
		styleChange, ownerMessage = rowString(style, "v"), rowString(message, "v")
		return nil
	})
	return styleChange, ownerMessage, err
}
