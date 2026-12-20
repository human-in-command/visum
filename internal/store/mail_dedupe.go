// The native `mail dedupe` (ported from `assistant/services_mail.py`, issue #457): the duplicate
// rows a moved mail leaves behind (same internet_message_id, two message rows). Dry run by
// default: the pairs are listed, nothing is written. --apply handles the movable pairs only, in
// one transaction: nothing is deleted — a duplicate row stays, closed ignore without a remote id,
// while the oldest row takes the newest remote id (attachments included) — and the registries,
// proposals, sends and wake-ups are never moved nor merged.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// mailDedupeLine is one stored `message` row the dedupe reads: the pairing fields and the
// workload counts the listing shows.
type mailDedupeLine struct {
	id              int64
	receivedAt      string
	status          string
	internetID      string
	ref             string
	channelID       int64
	conversationRef string
	hasAttachments  bool
	proposals       int64
	sends           int64
	openWakeups     int64
}

// MailDedupeDuplicate is one duplicate row as `mail dedupe` lists it.
type MailDedupeDuplicate struct {
	ID          int64
	Status      string
	Ref         string // the full remote id, truncated for display by the caller
	Proposals   int64
	Sends       int64
	OpenWakeups int64
}

// MailDedupePair is one listed pair: the kept row, its duplicates, and whether --apply handled it.
type MailDedupePair struct {
	InternetMessageID string
	KeepID            int64
	KeepReceivedAt    string
	KeepRef           string
	Duplicates        []MailDedupeDuplicate
	NewRef            string
	Movable           bool
	Applied           bool
}

// MailDedupeResult is the answer of `mail dedupe`: the pairs as listed, the counts, the applied
// keep ids, and the summary message.
type MailDedupeResult struct {
	DryRun     bool
	Pairs      []MailDedupePair
	Movable    int
	Unmovable  int
	AppliedIDs []int64
	Message    string
}

// MailDedupe lists the duplicate pairs of moved mails (`mail dedoublonner`), and absorbs the
// movable ones when apply is set: one transaction, the same journaling as the collection ingest
// (`message_statut` lines, history of each changed column, one link of the new remote id).
func (d *DB) MailDedupe(ctx context.Context, apply bool, by, at string,
	tr *core.Translator) (MailDedupeResult, error) {
	lines, err := d.mailDedupeLines(ctx)
	if err != nil {
		return MailDedupeResult{}, err
	}
	byID := make(map[int64]mailDedupeLine, len(lines))
	coreLines := make([]core.DuplicateLine, len(lines))
	for i, line := range lines {
		byID[line.id] = line
		coreLines[i] = core.DuplicateLine{ID: line.id, ReceivedAt: line.receivedAt, Status: line.status,
			InternetMessageID: line.internetID, MessageRef: line.ref, ChannelID: line.channelID,
			ConversationRef: line.conversationRef}
	}
	pairs := core.DuplicatePairs(coreLines)
	result := MailDedupeResult{DryRun: !apply, Pairs: make([]MailDedupePair, len(pairs))}
	for i, pair := range pairs {
		result.Pairs[i] = mailDedupePairOf(pair, byID)
		if pair.Movable {
			result.Movable++
		} else {
			result.Unmovable++
		}
	}
	if apply {
		if err := d.mailDedupeApply(ctx, pairs, byID, by, at, tr, &result); err != nil {
			return MailDedupeResult{}, err
		}
	}
	result.Message = tr.T("msg.services_mail.dedupe_dry_run", //nolint:misspell // internal message key
		core.IntParam("n", int64(result.Movable)))
	if !apply {
		return result, nil
	}
	result.Message = tr.T("msg.services_mail.dedupe_applied", //nolint:misspell // internal message key
		core.IntParam("n", int64(len(result.AppliedIDs))))
	return result, nil
}

// mailDedupeLines reads every stored mail row that carries an internet_message_id and is not
// ignored, with the workload counts the listing shows (the reference query, verbatim).
func (d *DB) mailDedupeLines(ctx context.Context) ([]mailDedupeLine, error) {
	var lines []mailDedupeLine
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c,
			"SELECT m.id, m.recu_le, m.statut, m.internet_message_id, m.ref_message, "+
				"m.canal_id, m.ref_conversation, m.a_pieces, "+
				"(SELECT COUNT(*) FROM proposition p WHERE p.message_id=m.id) AS propositions, "+
				"(SELECT COUNT(*) FROM envoi e WHERE e.message_id=m.id AND e.simule=0) AS envois, "+
				"(SELECT COUNT(*) FROM reveil_message rm JOIN reveil r ON r.id=rm.reveil_id "+
				"WHERE rm.message_id=m.id AND r.pris_en_compte_le IS NULL) AS reveils_ouverts "+
				"FROM message m WHERE m.internet_message_id IS NOT NULL AND m.statut<>'ignore' "+
				"ORDER BY m.internet_message_id, m.recu_le, m.id")
		if err != nil {
			return err
		}
		lines = make([]mailDedupeLine, 0, len(rows))
		for _, row := range rows {
			lines = append(lines, mailDedupeLine{
				id: mustInt(row, "id"), receivedAt: rowString(row, "recu_le"),
				status: rowString(row, "statut"), internetID: rowString(row, "internet_message_id"),
				ref: rowString(row, "ref_message"), channelID: mustInt(row, "canal_id"),
				conversationRef: rowString(row, "ref_conversation"),
				hasAttachments:  mustInt(row, "a_pieces") != 0,
				proposals:       mustInt(row, "propositions"), sends: mustInt(row, "envois"),
				openWakeups: mustInt(row, "reveils_ouverts"),
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return lines, nil
}

// mailDedupePairOf renders one pure pair against the stored rows it names.
func mailDedupePairOf(pair core.DuplicatePair, byID map[int64]mailDedupeLine) MailDedupePair {
	keep := byID[pair.KeepID]
	duplicates := make([]MailDedupeDuplicate, len(pair.DuplicateIDs))
	for i, id := range pair.DuplicateIDs {
		line := byID[id]
		duplicates[i] = MailDedupeDuplicate{ID: line.id, Status: line.status, Ref: line.ref,
			Proposals: line.proposals, Sends: line.sends, OpenWakeups: line.openWakeups}
	}
	return MailDedupePair{InternetMessageID: pair.InternetMessageID, KeepID: keep.id,
		KeepReceivedAt: keep.receivedAt, KeepRef: keep.ref, Duplicates: duplicates,
		NewRef: pair.NewRef, Movable: pair.Movable}
}

// mailDedupeApply absorbs every movable pair in one transaction, marking the rendered pairs and
// collecting the applied keep ids (`services_mail._absorber_doublon` for each pair).
func (d *DB) mailDedupeApply(ctx context.Context, pairs []core.DuplicatePair, byID map[int64]mailDedupeLine,
	by, at string, tr *core.Translator, result *MailDedupeResult) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		for i, pair := range pairs {
			if !pair.Movable {
				continue
			}
			if err := d.absorbMailDuplicateOnConn(ctx, c, pair, byID, by, at, tr); err != nil {
				return err
			}
			result.Pairs[i].Applied = true
			result.AppliedIDs = append(result.AppliedIDs, pair.KeepID)
		}
		return nil
	})
}

// absorbMailDuplicateOnConn handles one movable pair inside the transaction: each duplicate loses
// its remote id and is closed ignore (reason « duplicate of the kept row »), while the kept row
// takes the newest remote id, the attachments of the newest duplicate, the link of the new remote
// id, and one status line of its own status with the moved-id reason.
func (d *DB) absorbMailDuplicateOnConn(ctx context.Context, c *sql.Conn, pair core.DuplicatePair,
	byID map[int64]mailDedupeLine, by, at string, tr *core.Translator) error {
	keep := byID[pair.KeepID]
	last := byID[pair.DuplicateIDs[len(pair.DuplicateIDs)-1]]
	for _, id := range pair.DuplicateIDs {
		if _, err := d.updateOnConn(ctx, c, "message", id, by, 0,
			Field{Name: "ref_message", Value: nil}); err != nil { // frees the id for the kept row
			return err
		}
		reason := tr.T("msg.services_mail.duplicate_of", //nolint:misspell // internal message key
			core.IntParam("id", keep.id))
		if err := d.AddStateOnConn(ctx, c, "message_statut", id, "ignore", by, reason, 0, at); err != nil {
			return err
		}
	}
	if _, err := d.updateOnConn(ctx, c, "message", keep.id, by, 0,
		Field{Name: "ref_message", Value: pair.NewRef},
		Field{Name: "a_pieces", Value: boolToInt(last.hasAttachments)},
	); err != nil {
		return err
	}
	canal, err := oneRow(ctx, c, "SELECT systeme FROM canal WHERE id=?", keep.channelID)
	if err != nil {
		return err
	}
	if canal == nil {
		return fmt.Errorf("the channel of message #%d does not exist", keep.id)
	}
	if _, err := linkOnConn(ctx, c, "message", keep.id, rowString(canal, "systeme"),
		"message_id", pair.NewRef, ""); err != nil {
		return err
	}
	fresh, ferr := mailDedupeFiles(ctx, c, last.id)
	if ferr != nil {
		return ferr
	}
	if err := d.updateMovedAttachmentsOnConn(ctx, c, keep.id, fresh); err != nil {
		return err
	}
	return d.AddStateOnConn(ctx, c, "message_statut", keep.id, keep.status, by,
		tr.T("msg.collecte.graph_id_updated"), 0, at) //nolint:misspell // internal message key
}

// mailDedupeFiles is the fresh listing of the attachments of the newest duplicate row.
func mailDedupeFiles(ctx context.Context, c *sql.Conn,
	messageID int64) ([]core.IngestFile, error) {
	rows, err := rowMap(ctx, c,
		"SELECT ref_piece, nom, type, taille, genre FROM piece WHERE message_id=?", messageID)
	if err != nil {
		return nil, err
	}
	files := make([]core.IngestFile, 0, len(rows))
	for _, row := range rows {
		files = append(files, core.IngestFile{SourceFile: core.SourceFile{
			ID: rowString(row, "ref_piece"), Name: rowString(row, "nom"),
			Type: rowString(row, "type"), Size: mustInt(row, "taille")},
			Kind: rowString(row, "genre")})
	}
	return files, nil
}
