// The native `message sender-backfill` (ported from `emetteur_reprendre` of
// `assistant/services_emetteur.py`, issue #479): the plan over every stored message, applied in
// one transaction; a dry run computes the same plan, the same projected counts and the same
// `assistant_presume` list, then rolls everything back. A value already set (collection or manual
// correction) is never replaced, except for the assistant when the Graph id of the message names a
// send. The write journal (`ecritures.log`) is read by the command layer and handed in.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// errSenderBackfillDryRun rolls the backfill transaction back on a dry run, after the projected
// answer has been computed (the marker error of `_ASec` in the reference).
var errSenderBackfillDryRun = errors.New("sender backfill dry-run rollback")

// SenderBackfillInput is what the command hands to the backfill: the dry-run flag, the actor, the
// write journal and the rendering timezone of the presumed list. The agent mark stays at its
// default, as the reference decides (`decider_emetteur` without a mark).
type SenderBackfillInput struct {
	DryRun bool
	By     string
	Writes []core.WriteLogEntry
	Loc    *time.Location
	Tr     *core.Translator
}

// SenderBackfillPresumed is one `assistant_presume` message listed for confirmation.
type SenderBackfillPresumed struct {
	ID            int64
	Channel       string
	ReceivedLocal string
	Excerpt       string
}

// SenderBackfillResult is the answer of `message sender-backfill`: the dry-run flag, the journal
// size, the messages read, the planned counts per value, the counts after the plan, the presumed
// list and the message that asks the agent to confirm it.
type SenderBackfillResult struct {
	DryRun         bool
	WritesScanned  int
	Messages       int
	SetOrCorrected core.OrderedObject
	Counts         core.OrderedObject
	Presumed       []SenderBackfillPresumed
	ToConfirm      string
}

// MessageSenderBackfill backfills `message.emetteur` (`message emetteur-reprendre`): the plan over
// every message, applied in one transaction with the journaling of each changed column, then the
// counts and the presumed list computed on the applied state.
func (d *DB) MessageSenderBackfill(ctx context.Context, in SenderBackfillInput) (SenderBackfillResult, error) {
	var out SenderBackfillResult
	err := d.tx(ctx, func(c *sql.Conn) error {
		sentRefs, err := sentRefsOnConn(ctx, c)
		if err != nil {
			return err
		}
		lines, err := rowMap(ctx, c,
			"SELECT m.id, m.ref_message, m.corps_texte, m.recu_le, m.emetteur, c.titre, "+
				"CASE WHEN c.type='notes' THEN 1 ELSE m.de_titulaire END AS de_titulaire "+
				"FROM message m JOIN canal c ON c.id=m.canal_id ORDER BY m.id")
		if err != nil {
			return err
		}
		// the notes chat: the collection rewrote `de_titulaire` there (0 for the assistant); on the
		// provider side every post of it is the owner's
		coreLines := make([]core.SenderBackfillLine, 0, len(lines))
		for _, row := range lines {
			sender := textPtr(row, "emetteur")
			coreLines = append(coreLines, core.SenderBackfillLine{
				ID: mustInt(row, "id"), Ref: rowString(row, "ref_message"),
				Sender: derefString(sender), SenderSet: sender != nil,
				Body: rowString(row, "corps_texte"), ReceivedAt: rowString(row, "recu_le"),
				ChannelTitle: rowString(row, "titre"), FromOwner: mustInt(row, "de_titulaire") != 0,
			})
		}
		plan, changes := core.SenderBackfillPlan(coreLines, sentRefs, in.Writes, "")
		for _, change := range plan {
			if _, err := d.updateOnConn(ctx, c, "message", change.ID, in.By, 0,
				Field{Name: "emetteur", Value: change.Sender}); err != nil {
				return err
			}
		}
		counts, err := senderCountsOnConn(ctx, c)
		if err != nil {
			return err
		}
		presumed, err := senderPresumedOnConn(ctx, c, in.Loc)
		if err != nil {
			return err
		}
		setOrCorrected := core.NewOrderedObject()
		for _, v := range core.SenderValues {
			setOrCorrected.Set(v, core.IntValue(changes[v])) //nolint:misspell // internal key, translated at the boundary
		}
		out = SenderBackfillResult{
			DryRun: in.DryRun, WritesScanned: len(in.Writes), Messages: len(lines),
			SetOrCorrected: setOrCorrected, Counts: counts, Presumed: presumed,
		}
		if len(presumed) > 0 && in.Tr != nil {
			out.ToConfirm = in.Tr.M("msg.services_emetteur.to_confirm", //nolint:misspell // internal message key
				core.IntParam("n", int64(len(presumed))))
		}
		if in.DryRun {
			return errSenderBackfillDryRun
		}
		return nil
	})
	if errors.Is(err, errSenderBackfillDryRun) {
		return out, nil
	}
	return out, err
}

// sentRefsOnConn reads the Graph ids that name a send (`envoi.ref_message`).
func sentRefsOnConn(ctx context.Context, c *sql.Conn) (map[string]bool, error) {
	rows, err := rowMap(ctx, c, "SELECT ref_message FROM envoi WHERE ref_message IS NOT NULL")
	if err != nil {
		return nil, err
	}
	refs := make(map[string]bool, len(rows))
	for _, row := range rows {
		refs[rowString(row, "ref_message")] = true
	}
	return refs, nil
}

// senderCountsOnConn counts the messages per sender value, the unset ones apart (`_comptes`).
func senderCountsOnConn(ctx context.Context, c *sql.Conn) (core.OrderedObject, error) {
	rows, err := rowMap(ctx, c, "SELECT emetteur, COUNT(*) AS n FROM message GROUP BY emetteur")
	if err != nil {
		return core.OrderedObject{}, err
	}
	counts := core.NewOrderedObject()
	perValue := make(map[string]int64, len(rows)+1)
	for _, v := range core.SenderValues {
		perValue[v] = 0
	}
	perValue["non_etabli"] = 0 //nolint:misspell // internal key, translated at the boundary
	for _, row := range rows {
		key := derefString(textPtr(row, "emetteur"))
		if key == "" {
			key = "non_etabli" //nolint:misspell // internal key, translated at the boundary
		}
		perValue[key] = mapIntOr(row, "n")
	}
	for _, v := range core.SenderValues {
		counts.Set(v, core.IntValue(perValue[v])) //nolint:misspell // internal key, translated at the boundary
	}
	counts.Set("non_etabli", core.IntValue(perValue["non_etabli"])) //nolint:misspell // internal key, translated at the boundary
	return counts, nil
}

// senderPresumedOnConn lists the `assistant_presume` messages for confirmation (`_presumes`).
func senderPresumedOnConn(ctx context.Context, c *sql.Conn, loc *time.Location) ([]SenderBackfillPresumed, error) {
	rows, err := rowMap(ctx, c,
		"SELECT m.id, m.recu_le, m.corps_texte, c.titre FROM message m "+
			"JOIN canal c ON c.id=m.canal_id WHERE m.emetteur='assistant_presume' AND "+unsealedMessageCondition("m")+
			" ORDER BY m.recu_le, m.id")
	if err != nil {
		return nil, err
	}
	presumed := make([]SenderBackfillPresumed, 0, len(rows))
	for _, row := range rows {
		received := ""
		if at, err := core.ParseUTC(rowString(row, "recu_le")); err == nil {
			received = core.LocalISO(at, loc)
		}
		presumed = append(presumed, SenderBackfillPresumed{
			ID: mustInt(row, "id"), Channel: rowString(row, "titre"), ReceivedLocal: received,
			Excerpt: core.PreviewText(rowString(row, "corps_texte"), 60),
		})
	}
	return presumed, nil
}

// derefString is the text of a nullable column, "" when NULL.
func derefString(raw *string) string {
	if raw == nil {
		return ""
	}
	return *raw
}

// mapIntOr is the integer of a COUNT column, 0 when absent.
func mapIntOr(row map[string]any, key string) int64 {
	if v, ok := mapInt(row, key); ok {
		return v
	}
	return 0
}
