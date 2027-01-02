// `mail dedupe` (#457) deletes nothing and never moves nor merges the registries, proposals, sends and
// wake-ups. Without --apply it writes nothing.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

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
	system          string
	accountID       string
}

type MailDedupeDuplicate struct {
	ID          int64
	Status      string
	Ref         string
	Proposals   int64
	Sends       int64
	OpenWakeups int64
}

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

type MailDedupeResult struct {
	DryRun     bool
	Pairs      []MailDedupePair
	Movable    int
	Unmovable  int
	AppliedIDs []int64
	Message    string
}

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
			ConversationRef: line.conversationRef, System: line.system, AccountID: line.accountID}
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

func mailDedupeSQL() string {
	return "WITH dup_mid(internet_message_id) AS MATERIALIZED (" +
		"SELECT internet_message_id FROM message " +
		"WHERE internet_message_id IS NOT NULL AND internet_message_id<>'' " +
		"GROUP BY internet_message_id HAVING COUNT(*)>1" +
		"), dup_keys(systeme, compte, internet_message_id) AS MATERIALIZED (" +
		"SELECT c.systeme, CAST(COALESCE(c.compte_id, '') AS TEXT), m.internet_message_id " +
		"FROM dup_mid dm CROSS JOIN message m ON m.internet_message_id=dm.internet_message_id " +
		"CROSS JOIN canal c ON c.id=m.canal_id " +
		"WHERE m.statut<>'ignore' AND m.ref_message IS NOT NULL AND m.ref_message<>'' " +
		"GROUP BY 1, 2, 3 HAVING COUNT(*)>1" +
		") SELECT m.id, m.recu_le, m.statut, m.internet_message_id, m.ref_message, " +
		"m.canal_id, m.ref_conversation, m.a_pieces, " +
		"c.systeme, CAST(COALESCE(c.compte_id, '') AS TEXT) AS compte, " +
		"(SELECT COUNT(*) FROM proposition p WHERE p.message_id=m.id) AS propositions, " +
		"(SELECT COUNT(*) FROM envoi e WHERE e.message_id=m.id AND e.simule=0) AS envois, " +
		"(SELECT COUNT(*) FROM reveil_message rm JOIN reveil r ON r.id=rm.reveil_id " +
		"WHERE rm.message_id=m.id AND r.pris_en_compte_le IS NULL) AS reveils_ouverts " +
		"FROM dup_keys dk CROSS JOIN message m ON m.internet_message_id=dk.internet_message_id " +
		"CROSS JOIN canal c ON c.id=m.canal_id " +
		"WHERE m.statut<>'ignore' AND m.ref_message IS NOT NULL AND m.ref_message<>'' " +
		"AND c.systeme=dk.systeme AND CAST(COALESCE(c.compte_id, '') AS TEXT)=dk.compte " +
		"ORDER BY m.internet_message_id, m.recu_le, m.id"
}

func (d *DB) mailDedupeLines(ctx context.Context) ([]mailDedupeLine, error) {
	lines := []mailDedupeLine{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := c.QueryContext(ctx, mailDedupeSQL())
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var line mailDedupeLine
			var receivedAt, status, internetID, ref, convRef, system, accountID sql.NullString
			var hasAttach sql.NullInt64
			if err := rows.Scan(
				&line.id, &receivedAt, &status, &internetID, &ref,
				&line.channelID, &convRef, &hasAttach,
				&system, &accountID,
				&line.proposals, &line.sends, &line.openWakeups,
			); err != nil {
				return err
			}
			line.receivedAt = receivedAt.String
			line.status = status.String
			line.internetID = internetID.String
			line.ref = ref.String
			line.conversationRef = convRef.String
			line.hasAttachments = hasAttach.Int64 != 0
			line.system = system.String
			line.accountID = accountID.String
			lines = append(lines, line)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return lines, nil
}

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
