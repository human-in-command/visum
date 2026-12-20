// Channel, channel-member and source-read-state SQL writes for collection ingest (ported from
// `_canal`, `rattacher_membres`, `_poser_lien_unique` and `_appliquer_etats_lecture` of
// `assistant/collecte.py`). Every operation runs on the caller's open transaction connection.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// ingestChannels writes every collected channel inside its own savepoint, indexing valid channels
// by ref for subsequent message ingest and recording rejected channel refs so their messages never
// fall back to a forged group-chat channel. Fatal savepoint/context errors abort the batch.
func (b *ingestBatch) ingestChannels(ctx context.Context, c *sql.Conn,
	channels []core.SourceChannel, res *IngestResult) (map[string]*core.SourceChannel, map[string]bool, error) {
	byRef := make(map[string]*core.SourceChannel, len(channels))
	rejected := map[string]bool{}
	for i := range channels {
		if err := ctx.Err(); err != nil {
			return nil, nil, fmt.Errorf("%w: %w", errIngestAborted, err)
		}
		ch := &channels[i]
		if problem := core.ValidateIngestChannel(*ch); problem != "" {
			res.Warnings = append(res.Warnings, fmt.Sprintf("channel skipped: %s", problem))
			if ch.Ref != "" {
				rejected[ch.Ref] = true
				res.FailedChannels = appendUniqueString(res.FailedChannels, ch.Ref)
			}
			continue
		}
		byRef[ch.Ref] = ch
		if err := b.underSavepoint(ctx, c, "ch", func() error {
			_, _, err := b.ensureChannel(ctx, c, ch.Ref, ch)
			return err
		}); err != nil {
			if isFatalIngestError(ctx, err) {
				return nil, nil, err
			}
			res.Warnings = append(res.Warnings, fmt.Sprintf("channel skipped: store error %s", ch.Ref))
			res.FailedChannels = appendUniqueString(res.FailedChannels, ch.Ref)
		}
	}
	return byRef, rejected, nil
}

// ensureChannel returns (channelID, channelType), creating or updating the channel and its members
// (`collecte._canal`).
func (b *ingestBatch) ensureChannel(ctx context.Context, c *sql.Conn, ref string,
	src *core.SourceChannel) (int64, string, error) {
	if cached, ok := b.channels[ref]; ok {
		return cached.id, cached.ctype, nil
	}
	row, err := b.lookupChannelOnConn(ctx, c, ref)
	if err != nil {
		return 0, "", err
	}
	cid, ctype, title, err := b.upsertChannelRow(ctx, c, ref, src, row)
	if err != nil {
		return 0, "", err
	}
	b.channels[ref] = channelRefEntry{id: cid, ctype: ctype}
	b.channelTitles[cid] = title
	if src == nil {
		return cid, ctype, nil
	}
	if err := b.attachMembers(ctx, c, cid, src.Members, ctype); err != nil {
		return 0, "", err
	}
	if src.Unread != nil {
		if err := setUniqueLinkOnConn(ctx, c, "canal", cid, b.system, "non_lu_source",
			boolOneZero(*src.Unread)); err != nil {
			return 0, "", err
		}
	}
	return cid, ctype, nil
}

func (b *ingestBatch) upsertChannelRow(ctx context.Context, c *sql.Conn, ref string,
	src *core.SourceChannel, row map[string]any) (int64, string, string, error) {
	if row != nil {
		cid := mustInt(row, "id")
		ctype := rowString(row, "type")
		title := rowString(row, "titre")
		if src != nil && src.Title != "" && src.Title != title {
			if _, err := b.db.updateOnConn(ctx, c, "canal", cid, "code", 0,
				Field{Name: "titre", Value: src.Title}); err != nil {
				return 0, "", "", err
			}
			title = src.Title
		}
		return cid, ctype, title, nil
	}
	ctype := core.ChannelTypeGroupChat
	var title, tool string
	if src != nil {
		if src.Type != "" {
			ctype = src.Type
		}
		title, tool = src.Title, src.Tool
	}
	if tool == "" {
		tool = core.ToolFor(b.system, ctype)
	}
	cid, err := b.db.insertOnConn(ctx, c, "canal", "code", 0, true,
		Field{Name: "systeme", Value: b.system},
		Field{Name: "type", Value: ctype},
		Field{Name: "ref_externe", Value: ref},
		Field{Name: "titre", Value: nullString(title)},
		Field{Name: "compte_id", Value: int64PtrOrNil(b.accountID)},
		Field{Name: "espace_id", Value: int64PtrOrNil(b.spaceID)},
		Field{Name: "outil", Value: tool},
	)
	if err != nil {
		return 0, "", "", err
	}
	linkKind := "chat_id"
	if ctype == core.ChannelMail {
		linkKind = "conversation_id"
	}
	if _, err := linkOnConn(ctx, c, "canal", cid, b.system, linkKind, ref, ""); err != nil {
		return 0, "", "", err
	}
	return cid, ctype, title, nil
}

func (b *ingestBatch) lookupChannelOnConn(ctx context.Context, c *sql.Conn, ref string) (map[string]any, error) {
	if b.accountID == nil {
		return oneRow(ctx, c,
			"SELECT id, type, titre FROM canal WHERE systeme=? AND ref_externe=? ORDER BY id LIMIT 1",
			b.system, ref)
	}
	row, err := oneRow(ctx, c,
		"SELECT id, type, titre FROM canal WHERE systeme=? AND compte_id=? AND ref_externe=?",
		b.system, *b.accountID, ref)
	if err != nil || row != nil {
		return row, err
	}
	row, err = oneRow(ctx, c,
		"SELECT id, type, titre FROM canal WHERE systeme=? AND compte_id IS NULL AND ref_externe=?",
		b.system, ref)
	if err != nil || row == nil {
		return row, err
	}
	tool := core.ToolFor(b.system, rowString(row, "type"))
	if _, err := c.ExecContext(ctx,
		"UPDATE canal SET compte_id=?, espace_id=COALESCE(espace_id, ?), outil=COALESCE(outil, ?) WHERE id=?",
		*b.accountID, int64PtrOrNil(b.spaceID), tool, mustInt(row, "id")); err != nil {
		return nil, fmt.Errorf("attach account to channel: %w", err)
	}
	return row, nil
}

// attachMembers records channel members and resolves their person ids (`collecte.rattacher_membres`).
func (b *ingestBatch) attachMembers(ctx context.Context, c *sql.Conn, channelID int64,
	members []core.SourcePerson, channelType string) error {
	if len(members) == 0 {
		return nil
	}
	existingRows, err := loadActiveMembersOnConn(ctx, c, channelID)
	if err != nil {
		return err
	}
	for _, m := range members {
		if err := b.attachOneMember(ctx, c, channelID, channelType, m, &existingRows); err != nil {
			return err
		}
	}
	return nil
}

func loadActiveMembersOnConn(ctx context.Context, c *sql.Conn, channelID int64) ([]core.StoredChannelMember, error) {
	rows, err := rowMap(ctx, c,
		"SELECT id, mail, nom, personne_id, ref_compte FROM canal_membre "+
			"WHERE canal_id=? AND parti_le IS NULL ORDER BY id", channelID)
	if err != nil {
		return nil, err
	}
	out := make([]core.StoredChannelMember, 0, len(rows))
	for _, r := range rows {
		out = append(out, core.StoredChannelMember{
			ID:         mustInt(r, "id"),
			Mail:       rowString(r, "mail"),
			Name:       rowString(r, "nom"),
			PersonID:   intPtr(r, "personne_id"),
			AccountRef: rowString(r, "ref_compte"),
		})
	}
	return out, nil
}

func (b *ingestBatch) attachOneMember(ctx context.Context, c *sql.Conn, channelID int64,
	channelType string, m core.SourcePerson, rows *[]core.StoredChannelMember) error {
	acct := m.AccountID
	msgID := strings.TrimSpace(m.MessagingID)
	refAcct := acct
	if refAcct == "" {
		refAcct = msgID
	}
	if refAcct == "" && m.Phone == "" && strings.TrimSpace(m.Mail) == "" && core.NormalizeName(m.Name) == "" {
		return nil
	}
	matched := core.MatchChannelMember(*rows, m)
	if matched != nil && matched.PersonID != nil && (matched.AccountRef != "" || refAcct == "") {
		_, err := c.ExecContext(ctx, "UPDATE canal_membre SET vu_le=? WHERE id=?", b.now, matched.ID)
		return err
	}
	pid, err := b.resolveMemberPerson(ctx, c, channelID, channelType, m, matched)
	if err != nil {
		return err
	}
	if matched != nil {
		if _, err := c.ExecContext(ctx,
			"UPDATE canal_membre SET vu_le=?, personne_id=COALESCE(personne_id, ?), "+
				"ref_compte=COALESCE(ref_compte, ?) WHERE id=?",
			b.now, int64PtrOrNil(pid), nullString(refAcct), matched.ID); err != nil {
			return err
		}
		if matched.PersonID == nil {
			matched.PersonID = pid
		}
		if matched.AccountRef == "" {
			matched.AccountRef = refAcct
		}
		return nil
	}
	id, err := b.db.insertOnConn(ctx, c, "canal_membre", "code", 0, false,
		Field{Name: "canal_id", Value: channelID},
		Field{Name: "personne_id", Value: int64PtrOrNil(pid)},
		Field{Name: "mail", Value: nullString(m.Mail)},
		Field{Name: "nom", Value: nullString(m.Name)},
		Field{Name: "attendu", Value: int64(0)},
		Field{Name: "vu_le", Value: b.now},
		Field{Name: "ref_compte", Value: nullString(refAcct)},
	)
	if err != nil {
		return err
	}
	*rows = append(*rows, core.StoredChannelMember{
		ID: id, Mail: m.Mail, Name: m.Name, PersonID: pid, AccountRef: refAcct,
	})
	return nil
}

func (b *ingestBatch) resolveMemberPerson(ctx context.Context, c *sql.Conn, channelID int64,
	channelType string, m core.SourcePerson, matched *core.StoredChannelMember) (*int64, error) {
	mail := ""
	if !m.MailUncertain {
		mail = strings.ToLower(strings.TrimSpace(m.Mail))
	}
	telNorm := ""
	if m.Phone != "" {
		telNorm, _ = core.TryNormalizePhoneNumber(m.Phone, nil, b.defaultCountryCode)
	}
	if (mail != "" && b.ownerAddrSet[mail]) || (telNorm != "" && b.ownerPhoneSet[telNorm]) {
		return b.ownerID(ctx, c)
	}
	msgID := strings.TrimSpace(m.MessagingID)
	create := channelType == core.ChannelTypeChat1a1 &&
		(len(b.ownerAddrSet) > 0 || len(b.ownerPhoneSet) > 0 || telNorm != "" || msgID != "") &&
		(matched == nil || matched.PersonID == nil)
	pid, _, _, err := b.attachAuthor(ctx, c, authorInput{
		Name: m.Name, Mail: mail, AccountID: m.AccountID,
		Phone: m.Phone, MessagingID: msgID, ChannelID: &channelID, Create: create,
	})
	return pid, err
}

// setUniqueLinkOnConn stores or updates one metadata link without creating duplicates
// (`collecte._poser_lien_unique`).
func setUniqueLinkOnConn(ctx context.Context, c *sql.Conn, objectTable string, objectID int64,
	system, kind, value string) error {
	row, err := oneRow(ctx, c,
		"SELECT id, valeur FROM lien WHERE objet_table=? AND objet_id=? AND systeme=? AND type=? "+
			"ORDER BY id DESC LIMIT 1", objectTable, objectID, system, kind)
	if err != nil {
		return err
	}
	if row == nil {
		_, err = c.ExecContext(ctx,
			"INSERT INTO lien (objet_table, objet_id, systeme, type, valeur) VALUES (?,?,?,?,?)",
			objectTable, objectID, system, kind, value)
		return err
	}
	if rowString(row, "valeur") != value {
		_, err = c.ExecContext(ctx, "UPDATE lien SET valeur=? WHERE id=?", value, mustInt(row, "id"))
		return err
	}
	return nil
}

type readStateAction int

const (
	readStateIgnore readStateAction = iota
	readStateMessage
	readStateChannel
)

// classifyReadState decides how one SourceReadState applies without touching SQLite:
//   - empty ChannelRef -> ignore;
//   - non-empty MessageRef with nil Read -> ignore (never fall through to channel-wide read);
//   - non-empty MessageRef with non-nil Read -> message-level read state;
//   - empty MessageRef -> channel-level read state.
func classifyReadState(item core.SourceReadState) readStateAction {
	if strings.TrimSpace(item.ChannelRef) == "" {
		return readStateIgnore
	}
	if strings.TrimSpace(item.MessageRef) != "" {
		if item.Read == nil {
			return readStateIgnore
		}
		return readStateMessage
	}
	return readStateChannel
}

// applyReadStates updates source read/unread metadata links (`non_lu_source`, `lu_source`) without
// ever closing a message (`collecte._appliquer_etats_lecture`).
func (b *ingestBatch) applyReadStates(ctx context.Context, c *sql.Conn, states []core.SourceReadState) error {
	for _, item := range states {
		action := classifyReadState(item)
		if action == readStateIgnore {
			continue
		}
		cid, found, err := b.findChannelIDOnConn(ctx, c, item.ChannelRef)
		if err != nil || !found {
			if err != nil {
				return err
			}
			continue
		}
		if action == readStateMessage {
			if err := b.applyMessageReadState(ctx, c, cid, item.MessageRef, *item.Read); err != nil {
				return err
			}
			continue
		}
		if err := b.applyChannelReadState(ctx, c, cid, item); err != nil {
			return err
		}
	}
	return nil
}

func (b *ingestBatch) findChannelIDOnConn(ctx context.Context, c *sql.Conn, ref string) (int64, bool, error) {
	var row map[string]any
	var err error
	if b.accountID != nil {
		row, err = oneRow(ctx, c,
			"SELECT id FROM canal WHERE systeme=? AND compte_id=? AND ref_externe=?",
			b.system, *b.accountID, ref)
		if err == nil && row == nil {
			row, err = oneRow(ctx, c,
				"SELECT id FROM canal WHERE systeme=? AND compte_id IS NULL AND ref_externe=?",
				b.system, ref)
		}
	} else {
		row, err = oneRow(ctx, c,
			"SELECT id FROM canal WHERE systeme=? AND ref_externe=? ORDER BY id LIMIT 1",
			b.system, ref)
	}
	if err != nil || row == nil {
		return 0, false, err
	}
	return mustInt(row, "id"), true, nil
}

func (b *ingestBatch) applyMessageReadState(ctx context.Context, c *sql.Conn,
	cid int64, msgRef string, read bool) error {
	target, err := oneRow(ctx, c,
		"SELECT id, recu_le FROM message WHERE canal_id=? AND ref_message=? AND de_titulaire=0",
		cid, msgRef)
	if err != nil || target == nil {
		return err
	}
	if !read {
		return setUniqueLinkOnConn(ctx, c, "message", mustInt(target, "id"), b.system, "lu_source", "0")
	}
	msgs, err := rowMap(ctx, c,
		"SELECT id FROM message WHERE canal_id=? AND de_titulaire=0 AND recu_le<=?",
		cid, rowString(target, "recu_le"))
	if err != nil {
		return err
	}
	for _, msg := range msgs {
		if err := setUniqueLinkOnConn(ctx, c, "message", mustInt(msg, "id"), b.system, "lu_source", "1"); err != nil {
			return err
		}
	}
	return nil
}

func (b *ingestBatch) applyChannelReadState(ctx context.Context, c *sql.Conn,
	cid int64, item core.SourceReadState) error {
	if err := setUniqueLinkOnConn(ctx, c, "canal", cid, b.system, "non_lu_source",
		boolOneZero(item.Unread)); err != nil {
		return err
	}
	if !item.Unread {
		msgs, err := rowMap(ctx, c, "SELECT id FROM message WHERE canal_id=? AND de_titulaire=0", cid)
		if err != nil {
			return err
		}
		for _, msg := range msgs {
			if err := setUniqueLinkOnConn(ctx, c, "message", mustInt(msg, "id"), b.system, "lu_source", "1"); err != nil {
				return err
			}
		}
		return nil
	}
	var target map[string]any
	var err error
	if item.LastMessageRef != "" {
		target, err = oneRow(ctx, c,
			"SELECT id FROM message WHERE canal_id=? AND ref_message=? AND de_titulaire=0",
			cid, item.LastMessageRef)
		if err != nil {
			return err
		}
	}
	if target == nil {
		target, err = oneRow(ctx, c,
			"SELECT id FROM message WHERE canal_id=? AND de_titulaire=0 ORDER BY recu_le DESC, id DESC LIMIT 1",
			cid)
		if err != nil || target == nil {
			return err
		}
	}
	return setUniqueLinkOnConn(ctx, c, "message", mustInt(target, "id"), b.system, "lu_source", "0")
}

func appendUniqueString(list []string, value string) []string {
	if value == "" {
		return list
	}
	for _, existing := range list {
		if existing == value {
			return list
		}
	}
	return append(list, value)
}
