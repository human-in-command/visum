// Chat reaction selection and SQL ingest (ported from `chats_pour_reactions` and
// `enregistrer_reactions` of `assistant/collecte.py`). Pure diff, sender and burst-settlement
// rules live in `internal/core/reaction_write.go`.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// ReactionChatsConfig controls which active chats have their reactions re-read on a pass.
type ReactionChatsConfig struct {
	MaxPerPass      int
	IntervalMinutes int
	Days            int
}

// ReactionIngestCounts summarizes the reaction updates written during one collection batch.
type ReactionIngestCounts struct {
	Added     int
	Removed   int
	FromOwner int
	Closed    []int64
}

type reactionMessageInput struct {
	MessageRef string
	Reactions  []core.SourceReaction
}

// ChatsForReactions returns the chat references whose reactions should be re-read on this pass
// (`chats_pour_reactions`): chats with a recent active or proposed non-owner message, excluding
// chats flagged with `m365_reactions_403:<ref>` in the account's cursor state, ranked by
// `core.ChatsToReread`. Strictly read-only.
func (d *DB) ChatsForReactions(ctx context.Context, system string, accountID int64,
	nowISO string, cfg ReactionChatsConfig) ([]string, error) {
	if cfg.MaxPerPass <= 0 || cfg.Days <= 0 {
		return []string{}, nil
	}
	now, err := core.ParseUTC(nowISO)
	if err != nil {
		return nil, fmt.Errorf("chats for reactions: %w", err)
	}
	since := core.ToUTCISO(now.Add(-time.Duration(cfg.Days) * 24 * time.Hour))
	var candidates []core.ReactionCandidate
	reread := map[string]string{}
	if err := d.readConn(ctx, func(c *sql.Conn) error {
		var rerr error
		candidates, reread, rerr = loadReactionChatCandidatesOnConn(ctx, c, system, accountID, since)
		return rerr
	}); err != nil {
		return nil, err
	}
	return core.ChatsToReread(candidates, reread, nowISO, cfg.MaxPerPass, cfg.IntervalMinutes)
}

func loadReactionChatCandidatesOnConn(ctx context.Context, c *sql.Conn, system string,
	accountID int64, since string) ([]core.ReactionCandidate, map[string]string, error) {
	rows, err := rowMap(ctx, c,
		"SELECT c.ref_externe AS ref, MAX(m.recu_le) AS dernier FROM message m "+
			"JOIN canal c ON c.id=m.canal_id "+
			"WHERE c.systeme=? AND c.type IN ('chat_1a1','chat_groupe') AND m.de_titulaire=0 "+
			"AND COALESCE(m.emetteur,'autrui')='autrui' "+
			"AND m.statut IN ('nouveau','a_lire','a_repondre','propose') AND m.recu_le>=? "+
			"GROUP BY c.id", system, since)
	if err != nil {
		return nil, nil, err
	}
	limits, err := loadReportedReactionLimitsOnConn(ctx, c, system, accountID)
	if err != nil {
		return nil, nil, err
	}
	candidates := make([]core.ReactionCandidate, 0, len(rows))
	for _, r := range rows {
		ref := rowString(r, "ref")
		if limits["m365_reactions_403:"+ref] {
			continue
		}
		candidates = append(candidates, core.ReactionCandidate{Ref: ref, Last: rowString(r, "dernier")})
	}
	rereadRows, err := rowMap(ctx, c, "SELECT cle, valeur FROM curseur WHERE systeme='reactions'")
	if err != nil {
		return nil, nil, err
	}
	reread := make(map[string]string, len(rereadRows))
	for _, r := range rereadRows {
		reread[rowString(r, "cle")] = rowString(r, "valeur")
	}
	return candidates, reread, nil
}

func loadReportedReactionLimitsOnConn(ctx context.Context, c *sql.Conn,
	system string, accountID int64) (map[string]bool, error) {
	rows, err := rowMap(ctx, c,
		"SELECT compte_id, valeur, maj_le FROM curseur WHERE systeme=? AND cle='etat'", system)
	if err != nil {
		return nil, err
	}
	cursorRows := make([]core.CursorRow, 0, len(rows))
	for _, r := range rows {
		cursorRows = append(cursorRows, core.CursorRow{
			AccountID: rowIntValue(r, "compte_id"),
			Value:     rowString(r, "valeur"),
			UpdatedAt: rowString(r, "maj_le"),
		})
	}
	chosen := core.ChooseCursorRow(cursorRows, accountID)
	if chosen == nil {
		return map[string]bool{}, nil
	}
	return parseReportedLimitsJSON(chosen.Value), nil
}

func parseReportedLimitsJSON(raw string) map[string]bool {
	out := map[string]bool{}
	if raw == "" {
		return out
	}
	var payload struct {
		Limits []string `json:"limites_signalees"`
	}
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return out
	}
	for _, l := range payload.Limits {
		if l != "" {
			out[l] = true
		}
	}
	return out
}

// collectReactionInputs gathers message reaction lists (dedicated reread + inline message reads)
// and chat refs whose reread cursor advances. Messages with nil Reactions were not read for
// reactions and are skipped; non-nil empty slices represent cleared reactions.
func collectReactionInputs(collection core.Collection) ([]reactionMessageInput, []string) {
	items := []reactionMessageInput{}
	refsRead := []string{}
	for _, r := range collection.Reactions {
		if r.ChannelRef != "" {
			refsRead = append(refsRead, r.ChannelRef)
		}
		if r.MessageRef != "" {
			items = append(items, reactionMessageInput{MessageRef: r.MessageRef, Reactions: r.Reactions})
		}
	}
	for _, m := range collection.Messages {
		if m.Reactions != nil && m.Ref != "" {
			items = append(items, reactionMessageInput{MessageRef: m.Ref, Reactions: m.Reactions})
		}
	}
	for _, ref := range collection.IgnoredReactionChats {
		if ref != "" {
			refsRead = append(refsRead, ref)
		}
	}
	return items, refsRead
}

// filterSettledWakeups drops messages settled by an owner reaction from wake-up candidates.
func filterSettledWakeups(messages []core.WakeupMessage, closedIDs []int64) []core.WakeupMessage {
	if len(closedIDs) == 0 || len(messages) == 0 {
		return messages
	}
	closed := make(map[int64]bool, len(closedIDs))
	for _, id := range closedIDs {
		closed[id] = true
	}
	out := make([]core.WakeupMessage, 0, len(messages))
	for _, m := range messages {
		if !closed[m.ID] {
			out = append(out, m)
		}
	}
	return out
}

// ingestReactions records added/removed reactions, updates shared reaction reread cursors
// (compte_id = 0, visum#35), and closes active non-owner messages acknowledged by an owner's own
// reaction (never an application-sent reaction).
func (b *ingestBatch) ingestReactions(ctx context.Context, c *sql.Conn,
	collection core.Collection) (ReactionIngestCounts, error) {
	counts := ReactionIngestCounts{Closed: []int64{}}
	items, refsRead := collectReactionInputs(collection)
	for _, ref := range refsRead {
		if err := setCursorOnConn(ctx, c, "reactions", ref, b.now, 0, b.now); err != nil {
			return counts, err
		}
	}
	if len(items) == 0 {
		return counts, nil
	}
	appReacted, err := loadAppReactedMessageIDsOnConn(ctx, c)
	if err != nil {
		return counts, err
	}
	for _, item := range items {
		if err := b.ingestMessageReactions(ctx, c, item, appReacted, &counts); err != nil {
			return counts, err
		}
	}
	return counts, nil
}

func loadAppReactedMessageIDsOnConn(ctx context.Context, c *sql.Conn) (map[int64]bool, error) {
	rows, err := rowMap(ctx, c,
		"SELECT DISTINCT message_id FROM envoi WHERE type='reaction' AND simule=0 AND message_id IS NOT NULL")
	if err != nil {
		return nil, err
	}
	out := make(map[int64]bool, len(rows))
	for _, r := range rows {
		if id, ok := mapInt(r, "message_id"); ok {
			out[id] = true
		}
	}
	return out, nil
}

func (b *ingestBatch) ingestMessageReactions(ctx context.Context, c *sql.Conn,
	item reactionMessageInput, appReacted map[int64]bool, counts *ReactionIngestCounts) error {
	msg, err := oneRow(ctx, c, "SELECT id, canal_id FROM message WHERE ref_message=?", item.MessageRef)
	if err != nil || msg == nil {
		return err
	}
	mid, cid := mustInt(msg, "id"), mustInt(msg, "canal_id")
	stored, err := loadActiveMessageReactionsOnConn(ctx, c, mid)
	if err != nil {
		return err
	}
	seen, meta := buildSeenReactions(item.Reactions)
	added, removed := core.ReactionChanges(stored, seen, true)
	for _, r := range added {
		extra := meta[reactionKey{accountID: r.AccountID, reaction: r.Reaction}]
		if err := b.recordAddedReaction(ctx, c, mid, cid, r, extra, appReacted[mid], counts); err != nil {
			return err
		}
	}
	for _, remID := range removed {
		if _, err := c.ExecContext(ctx,
			"UPDATE message_reaction SET retiree_le=? WHERE id=?", b.now, remID); err != nil {
			return err
		}
		counts.Removed++
	}
	return nil
}

type reactionKey struct {
	accountID string
	reaction  string
}

func loadActiveMessageReactionsOnConn(ctx context.Context, c *sql.Conn, mid int64) ([]core.MessageReaction, error) {
	rows, err := rowMap(ctx, c,
		"SELECT id, compte_id, reaction FROM message_reaction WHERE message_id=? AND retiree_le IS NULL", mid)
	if err != nil {
		return nil, err
	}
	out := make([]core.MessageReaction, 0, len(rows))
	for _, r := range rows {
		out = append(out, core.MessageReaction{
			ID:        mustInt(r, "id"),
			AccountID: rowString(r, "compte_id"),
			Reaction:  rowString(r, "reaction"),
		})
	}
	return out, nil
}

func buildSeenReactions(list []core.SourceReaction) ([]core.MessageReaction, map[reactionKey]core.SourceReaction) {
	seen := make([]core.MessageReaction, 0, len(list))
	meta := make(map[reactionKey]core.SourceReaction, len(list))
	for _, r := range list {
		seen = append(seen, core.MessageReaction{
			AccountID: r.AccountID, Reaction: r.Reaction, FromOwner: r.FromOwner,
		})
		k := reactionKey{accountID: r.AccountID, reaction: r.Reaction}
		if _, exists := meta[k]; !exists {
			meta[k] = r
		}
	}
	return seen, meta
}

func (b *ingestBatch) recordAddedReaction(ctx context.Context, c *sql.Conn, mid, cid int64,
	r core.MessageReaction, extra core.SourceReaction, byApp bool, counts *ReactionIngestCounts) error {
	sender := core.ReactionSender(r, byApp)
	var pid *int64
	var err error
	if r.FromOwner {
		pid, err = b.ownerID(ctx, c)
	} else {
		pid, err = personByIdentityOnConn(ctx, c, "compte_id", r.AccountID)
	}
	if err != nil {
		return err
	}
	if pid != nil && b.sealed[*pid] {
		return nil
	}
	if _, err := c.ExecContext(ctx,
		"INSERT INTO message_reaction (message_id, reaction, compte_id, nom, personne_id, emetteur, le, vu_le) "+
			"VALUES (?,?,?,?,?,?,?,?) ON CONFLICT (message_id, compte_id, reaction) "+
			"DO UPDATE SET retiree_le=NULL, vu_le=excluded.vu_le, emetteur=excluded.emetteur",
		mid, r.Reaction, r.AccountID, nullString(extra.Name), int64PtrOrNil(pid),
		sender, nullString(extra.At), b.now); err != nil {
		return err
	}
	counts.Added++
	if sender != core.SenderOwner {
		return nil
	}
	counts.FromOwner++
	return b.settleByOwnerReaction(ctx, c, cid, mid, r.Reaction, counts)
}

func (b *ingestBatch) settleByOwnerReaction(ctx context.Context, c *sql.Conn,
	cid, mid int64, reaction string, counts *ReactionIngestCounts) error {
	rows, err := rowMap(ctx, c,
		"SELECT id, recu_le, emetteur, de_titulaire, statut, auteur_personne_id FROM message "+
			"WHERE canal_id=? ORDER BY recu_le DESC, id DESC LIMIT 200", cid)
	if err != nil {
		return err
	}
	discussion := make([]core.TriageMessage, 0, len(rows))
	for _, r := range rows {
		discussion = append(discussion, core.TriageMessage{
			ID:             mustInt(r, "id"),
			ReceivedAt:     rowString(r, "recu_le"),
			Sender:         rowString(r, "emetteur"),
			HasSender:      r["emetteur"] != nil,
			FromOwner:      rowBool(r, "de_titulaire"),
			Status:         rowString(r, "statut"),
			AuthorPersonID: intPtr(r, "auteur_personne_id"),
		})
	}
	settled, err := core.SettledMessageIDs(discussion, mid)
	if err != nil {
		return err
	}
	reason := b.tr.T("msg.collecte.acknowledged_by_reaction",
		core.StringParam("reaction", reaction), core.IntParam("message", mid))
	for _, sid := range settled {
		if err := b.db.AddStateOnConn(ctx, c, "message_statut", sid, "clos", "code", reason, 0, b.now); err != nil {
			return err
		}
		counts.Closed = append(counts.Closed, sid)
	}
	return nil
}
