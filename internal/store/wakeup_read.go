// Listing and showing write nothing: no acknowledgement and no trace, where the Python reference marks the first
// read as acknowledged.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

type WakeupRow struct {
	ID             int64
	At             *string
	Reason         string
	Detail         *string
	AcknowledgedAt *string
	FollowUp       *string
	ClientKey      *string // the label of the client key it belongs to, nil on the main path
	ForCaller      bool    // it waits for the caller, who acknowledges it by reading it
}

type WakeupListItem struct {
	Wakeup   WakeupRow
	Messages int64
}

func wakeupFromRow(row map[string]any) WakeupRow {
	return WakeupRow{
		ID: rowIntValue(row, "id"), At: rowTextPtr(row, "le"),
		Reason: rowTextValue(row, "motif"), Detail: rowTextPtr(row, "detail"),
		AcknowledgedAt: rowTextPtr(row, "pris_en_compte_le"), FollowUp: rowTextPtr(row, "suite"),
		ClientKey: rowTextPtr(row, "client_key_label"), ForCaller: rowIntValue(row, "for_caller") != 0,
	}
}

// Wake-ups whose messages are all sealed are hidden; mixed and non-message wake-ups stay listed.
func wakeupListConditionSQL(all bool) string {
	if all {
		return "WHERE " + unsealedWakeupCondition("reveil")
	}
	return "WHERE suite IS NULL AND " + unsealedWakeupCondition("reveil")
}

// Sealed messages stay out of the count, and a wake-up without a visible message has no row.
// One query for the whole listing (#892): the sealed condition is prepared once.
var wakeupVisibleMessageCountSQL = "SELECT rm.reveil_id AS id, COUNT(*) AS n FROM reveil_message rm " +
	"JOIN message m ON m.id=rm.message_id WHERE rm.reveil_id IN (SELECT value FROM json_each(?)) AND " +
	unsealedMessageCondition("m") + " GROUP BY rm.reveil_id"

func wakeupMessageCounts(ctx context.Context, c *sql.Conn, rows []map[string]any) (map[int64]int64, error) {
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, rowIntValue(row, "id"))
	}
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, fmt.Errorf("list the wake-ups to count: %w", err)
	}
	counted, err := rowMap(ctx, c, wakeupVisibleMessageCountSQL, string(list))
	if err != nil {
		return nil, err
	}
	out := make(map[int64]int64, len(counted))
	for _, row := range counted {
		out[rowIntValue(row, "id")] = rowIntValue(row, "n")
	}
	return out, nil
}

// A limit of -1 lists everything.
func (d *DB) WakeupList(ctx context.Context, all bool, limit int64) ([]WakeupListItem, int64, error) {
	condition := wakeupListConditionSQL(all) + " AND " + d.wakeupView.readable("reveil")
	out := []WakeupListItem{}
	var total int64
	err := d.readConn(ctx, func(c *sql.Conn) error {
		if qerr := c.QueryRowContext(ctx,
			"SELECT COUNT(*) AS n FROM reveil "+condition).Scan(&total); qerr != nil {
			return fmt.Errorf("count the wake-ups: %w", qerr)
		}
		rows, qerr := rowMap(ctx, c,
			"SELECT *, "+d.wakeupView.columns()+" FROM reveil "+condition+" ORDER BY id DESC LIMIT ?", limit)
		if qerr != nil {
			return qerr
		}
		if qerr = d.showWakeupsOnConn(ctx, c, rows...); qerr != nil {
			return qerr
		}
		counts, qerr := wakeupMessageCounts(ctx, c, rows)
		if qerr != nil {
			return qerr
		}
		for _, row := range rows {
			item := WakeupListItem{Wakeup: wakeupFromRow(row)}
			item.Messages = counts[item.Wakeup.ID]
			out = append(out, item)
		}
		return nil
	})
	if err != nil {
		return nil, 0, fmt.Errorf("list the wake-ups: %w", err)
	}
	return out, total, nil
}

type WakeupMessageRow struct {
	ID              int64
	ChannelID       int64
	ChannelTitle    *string
	ChannelType     string
	AuthorName      *string
	AuthorMail      *string
	AuthorPersonID  *int64
	FromOwner       bool
	Sender          *string
	ReceivedAt      *string
	Subject         *string
	Body            *string
	Status          *string
	Urgency         *string
	HasAttachments  bool
	TopicID         *int64
	CaseID          *int64
	RefMessage      *string
	RefConversation *string
	FollowUpDue     *string
	SourceRead      *bool
	Images          []int64
	AttachNotListed bool
	Previous        []WakeupPreviousRow
	Precedents      []WakeupPrecedentRow
}

type WakeupPreviousRow struct {
	ID         int64
	AuthorName *string
	AuthorMail *string
	FromOwner  bool
	Sender     *string
	ReceivedAt *string
	Body       *string
	Subject    *string
	Precedents []WakeupPrecedentRow
}

type WakeupPrecedentRow struct {
	ID      int64
	Subject *string
	Body    *string
}

type WakeupShowData struct {
	Wakeup   WakeupRow
	Messages []WakeupMessageRow
}

func optIntPtr(row map[string]any, column string) *int64 {
	if row[column] == nil {
		return nil
	}
	n := rowIntValue(row, column)
	return &n
}

func (d *DB) WakeupShow(ctx context.Context, id int64) (data WakeupShowData, found bool, err error) {
	err = d.readConn(ctx, func(c *sql.Conn) error {
		rows, qerr := rowMap(ctx, c, "SELECT *, "+d.wakeupView.columns()+" FROM reveil WHERE id=? AND "+
			unsealedWakeupCondition("reveil")+" AND "+d.wakeupView.readable("reveil"), id)
		if qerr != nil {
			return qerr
		}
		if len(rows) == 0 {
			return nil
		}
		found = true
		if qerr = d.showWakeupsOnConn(ctx, c, rows...); qerr != nil {
			return qerr
		}
		data.Wakeup = wakeupFromRow(rows[0])
		rows, qerr = rowMap(ctx, c,
			"SELECT m.*, c.titre AS canal_titre, c.type AS canal_type FROM reveil_message rm "+
				"JOIN message m ON m.id=rm.message_id LEFT JOIN canal c ON c.id=m.canal_id "+
				"WHERE rm.reveil_id=? AND "+unsealedMessageCondition("m")+" ORDER BY m.recu_le", id)
		if qerr != nil {
			return qerr
		}
		for _, row := range rows {
			msg := WakeupMessageRow{
				ID: rowIntValue(row, "id"), ChannelID: rowIntValue(row, "canal_id"),
				ChannelTitle: rowTextPtr(row, "canal_titre"), ChannelType: rowTextValue(row, "canal_type"),
				AuthorName: rowTextPtr(row, "auteur_nom"), AuthorMail: rowTextPtr(row, "auteur_mail"),
				AuthorPersonID: optIntPtr(row, "auteur_personne_id"),
				FromOwner:      rowIntValue(row, "de_titulaire") != 0, Sender: rowTextPtr(row, "emetteur"),
				ReceivedAt: rowTextPtr(row, "recu_le"), Subject: rowTextPtr(row, "objet"),
				Body: rowTextPtr(row, "corps_texte"), Status: rowTextPtr(row, "statut"),
				Urgency: rowTextPtr(row, "urgence"), HasAttachments: rowIntValue(row, "a_pieces") != 0,
				TopicID: optIntPtr(row, "sujet_id"), CaseID: optIntPtr(row, "dossier_id"),
				FollowUpDue: rowTextPtr(row, "echeance_relance"),
				RefMessage:  rowTextPtr(row, "ref_message"), RefConversation: rowTextPtr(row, "ref_conversation"),
				Images: []int64{},
			}
			if err := d.fillWakeupMessage(ctx, c, &msg, row); err != nil {
				return err
			}
			data.Messages = append(data.Messages, msg)
		}
		return nil
	})
	if err != nil {
		return WakeupShowData{}, false, fmt.Errorf("read wake-up %d: %w", id, err)
	}
	return data, found, nil
}

func (d *DB) fillWakeupMessage(ctx context.Context, c *sql.Conn, msg *WakeupMessageRow, row map[string]any) error {
	rows, err := rowMap(ctx, c,
		"SELECT valeur FROM lien WHERE objet_table='message' AND type='lu_source' AND objet_id=? ORDER BY id DESC LIMIT 1",
		msg.ID)
	if err != nil {
		return err
	}
	if len(rows) > 0 {
		read := rowTextValue(rows[0], "valeur") == "1"
		msg.SourceRead = &read
	}
	rows, err = rowMap(ctx, c,
		"SELECT id FROM piece WHERE genre='image' AND message_id=? ORDER BY id", msg.ID)
	if err != nil {
		return err
	}
	for _, piece := range rows {
		msg.Images = append(msg.Images, rowIntValue(piece, "id"))
	}
	if msg.HasAttachments {
		var anyPiece int64
		err = c.QueryRowContext(ctx, "SELECT 1 FROM piece WHERE message_id=? LIMIT 1", msg.ID).Scan(&anyPiece)
		if err == nil {
			msg.AttachNotListed = false
		} else if errors.Is(err, sql.ErrNoRows) {
			msg.AttachNotListed = true
		} else {
			return fmt.Errorf("read the attachments of message %d: %w", msg.ID, err)
		}
	}
	msg.Precedents, err = d.wakeupPrecedents(ctx, c, msg.ChannelID, msg.ID, textValue(msg.ReceivedAt))
	if err != nil {
		return err
	}
	rows, err = rowMap(ctx, c,
		"SELECT id, canal_id, objet, auteur_nom, auteur_mail, de_titulaire, emetteur, recu_le, corps_texte "+
			"FROM message WHERE canal_id=? AND recu_le<? AND id<>? AND "+unsealedMessageCondition("message")+" ORDER BY recu_le DESC LIMIT 3",
		msg.ChannelID, textValue(msg.ReceivedAt), msg.ID)
	if err != nil {
		return err
	}
	for i := len(rows) - 1; i >= 0; i-- {
		prev := WakeupPreviousRow{
			ID:         rowIntValue(rows[i], "id"),
			AuthorName: rowTextPtr(rows[i], "auteur_nom"), AuthorMail: rowTextPtr(rows[i], "auteur_mail"),
			FromOwner: rowIntValue(rows[i], "de_titulaire") != 0, Sender: rowTextPtr(rows[i], "emetteur"),
			ReceivedAt: rowTextPtr(rows[i], "recu_le"), Body: rowTextPtr(rows[i], "corps_texte"),
			Subject: rowTextPtr(rows[i], "objet"),
		}
		prev.Precedents, err = d.wakeupPrecedents(ctx, c, msg.ChannelID, rowIntValue(rows[i], "id"), textValue(prev.ReceivedAt))
		if err != nil {
			return err
		}
		msg.Previous = append(msg.Previous, prev)
	}
	return nil
}

func (d *DB) wakeupPrecedents(ctx context.Context, c *sql.Conn, channelID, messageID int64, receivedAt string) ([]WakeupPrecedentRow, error) {
	rows, err := rowMap(ctx, c,
		"SELECT id, objet, corps_texte FROM message WHERE canal_id=? AND id<>? AND recu_le<? AND "+unsealedMessageCondition("message")+" "+
			"ORDER BY recu_le DESC LIMIT 50", channelID, messageID, receivedAt)
	if err != nil {
		return nil, err
	}
	out := []WakeupPrecedentRow{}
	for _, row := range rows {
		out = append(out, WakeupPrecedentRow{
			ID: rowIntValue(row, "id"), Subject: rowTextPtr(row, "objet"), Body: rowTextPtr(row, "corps_texte"),
		})
	}
	return out, nil
}

func textValue(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

func (m WakeupMessageRow) Required() RequiredMessage {
	return RequiredMessage{ID: m.ID, ChannelID: m.ChannelID, ChannelType: m.ChannelType,
		AuthorPersonID: m.AuthorPersonID, TopicID: m.TopicID, Sender: m.Sender,
		Status: textValue(m.Status), HasAttachments: m.HasAttachments}
}
