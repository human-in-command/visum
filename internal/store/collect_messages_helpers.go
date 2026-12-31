//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

func (b *ingestBatch) tryMoveMail(ctx context.Context, c *sql.Conn, m core.SourceMessage,
	channelID int64) (bool, error) {
	if m.InternetMessageID == "" {
		return false, nil
	}
	channel, err := b.followChannelMetaFor(ctx, c, channelID)
	if err != nil {
		return false, err
	}
	rows, err := rowMap(ctx, c,
		"SELECT m.id, m.canal_id, m.ref_conversation, m.ref_message, m.recu_le, m.statut "+
			"FROM message m JOIN canal c ON c.id=m.canal_id "+
			"WHERE m.internet_message_id=? AND c.systeme=? AND c.compte_id IS ?",
		m.InternetMessageID, b.system, int64PtrOrNil(channel.accountID))
	if err != nil || len(rows) == 0 {
		return false, err
	}
	candidates := make([]core.MovedMailCandidate, 0, len(rows))
	for _, r := range rows {
		candidates = append(candidates, core.MovedMailCandidate{
			ID:              mustInt(r, "id"),
			ChannelID:       mustInt(r, "canal_id"),
			ConversationRef: rowString(r, "ref_conversation"),
			MessageRef:      rowString(r, "ref_message"),
			ReceivedAt:      rowString(r, "recu_le"),
			Status:          rowString(r, "statut"),
		})
	}
	way, targetID := core.DecideMovedMail(candidates, m.Ref, channelID, m.ConversationRef, m.ReceivedAt, b.passRefs)
	if way != core.MovedMailMoved {
		return false, nil
	}
	return true, b.moveMail(ctx, c, targetID, m)
}

func (b *ingestBatch) moveMail(ctx context.Context, c *sql.Conn, messageID int64, m core.SourceMessage) error {
	return b.db.moveMailOnConn(ctx, c, messageID, m, b.now, b.tr.T("msg.collecte.graph_id_updated"))
}

// Only the remote ids move, message and pieces: everything else is kept.
func (d *DB) moveMailOnConn(ctx context.Context, c *sql.Conn, messageID int64, m core.SourceMessage,
	at, reason string) error {
	before, err := oneRow(ctx, c,
		"SELECT m.statut, c.systeme FROM message m JOIN canal c ON c.id=m.canal_id WHERE m.id=?", messageID)
	if err != nil {
		return err
	}
	if before == nil {
		return fmt.Errorf("%w: message #%d", ErrRowNotFound, messageID)
	}
	if _, err := d.updateOnConn(ctx, c, "message", messageID, "code", 0,
		Field{Name: "ref_message", Value: m.Ref},
		Field{Name: "a_pieces", Value: boolToInt(m.HasAttachments)},
	); err != nil {
		return err
	}
	if _, err := linkOnConn(ctx, c, "message", messageID, rowString(before, "systeme"), "message_id", m.Ref, ""); err != nil {
		return err
	}
	if err := d.updateMovedAttachmentsOnConn(ctx, c, messageID, messageIngestFiles(m)); err != nil {
		return err
	}
	return d.AddStateOnConn(ctx, c, "message_statut", messageID, rowString(before, "statut"), "code", reason, 0, at)
}

// A row without a counterpart stays: a partial listing must not lose what is known.
func (d *DB) updateMovedAttachmentsOnConn(ctx context.Context, c *sql.Conn,
	messageID int64, fresh []core.IngestFile) error {
	rows, err := rowMap(ctx, c, "SELECT id, ref_piece, nom FROM piece WHERE message_id=?", messageID)
	if err != nil {
		return err
	}
	existing := make([]core.StoredAttachment, 0, len(rows))
	for _, r := range rows {
		existing = append(existing, core.StoredAttachment{
			ID:   mustInt(r, "id"),
			Ref:  rowString(r, "ref_piece"),
			Name: rowString(r, "nom"),
		})
	}
	for _, pair := range core.PairAttachments(existing, fresh) {
		if pair.ExistingID == nil {
			kind := pair.File.Kind
			if kind == "" {
				kind = core.AttachmentKindFile
			}
			if _, err := d.insertOnConn(ctx, c, "piece", "code", 0, false,
				Field{Name: "message_id", Value: messageID},
				Field{Name: "ref_piece", Value: nullString(pair.File.ID)},
				Field{Name: "nom", Value: nullString(pair.File.Name)},
				Field{Name: "type", Value: nullString(pair.File.Type)},
				Field{Name: "taille", Value: pair.File.Size},
				Field{Name: "genre", Value: kind},
			); err != nil {
				return err
			}
			continue
		}
		if _, err := d.updateOnConn(ctx, c, "piece", *pair.ExistingID, "code", 0,
			Field{Name: "ref_piece", Value: nullString(pair.File.ID)}); err != nil {
			return err
		}
	}
	return nil
}

func (b *ingestBatch) handleMeetingInviteDedup(ctx context.Context, c *sql.Conn,
	m core.SourceMessage, mid int64) (bool, error) {
	if m.MeetingType != "request" && m.MeetingType != "cancel" {
		return false, nil
	}
	mailIDs := core.EventIdentifiers(m.ICalUID, m.EventRef)
	for _, ident := range mailIDs {
		if _, err := linkOnConn(ctx, c, "message", mid, b.system, ident.Type, ident.Value, ""); err != nil {
			return false, err
		}
	}
	if len(mailIDs) > 0 {
		extended, err := b.extendEventIdentifiers(ctx, c, mailIDs)
		if err != nil {
			return false, err
		}
		existing, err := b.dedupCandidates(ctx, c, "agenda")
		if err != nil {
			return false, err
		}
		if agendaMID, ok := core.MatchEventDedup(extended, m.ReceivedAt, existing, core.DefaultEventDedupWindowMinutes); ok {
			markBatchPaired(b.meetingAgenda, agendaMID)
			if err := b.db.AddStateOnConn(ctx, c, "message_statut", mid, "clos", "code",
				core.CalendarDuplicateReason(agendaMID), 0, b.now); err != nil {
				return false, err
			}
			if _, err := linkOnConn(ctx, c, "message", mid, b.system, "agenda_dedup",
				strconv.FormatInt(agendaMID, 10), ""); err != nil {
				return false, err
			}
			return true, nil
		}
	}
	b.meetingMails = append(b.meetingMails, core.EventDedupCandidate{
		MessageID: mid, Identifiers: mailIDs, ReceivedAt: m.ReceivedAt,
	})
	return false, nil
}

// canWakeOwnerExchange says whether the common rules let the owner's message wake, and which keys keep it from
// waking them: those whose own rules silence the conversation or the interlocutor (visum#961).
func (b *ingestBatch) canWakeOwnerExchange(ctx context.Context, c *sql.Conn, channelID int64,
	channelType string, topicID *int64) (bool, []keyFollowRow, error) {
	if !containsString(core.OwnerExchangeChannelTypes, channelType) {
		return false, nil, nil
	}
	meta, err := b.followChannelMetaFor(ctx, c, channelID)
	if err != nil {
		return false, nil, err
	}
	accountID := b.accountID
	if accountID == nil {
		accountID = meta.accountID
	}
	cid := channelID
	ch := core.FollowMessageFeatures{
		ChannelID:   &cid,
		ChannelType: channelType,
		ExternalRef: meta.ref,
		TopicID:     topicID,
		AccountID:   accountID,
	}
	reader, err := newFollowFacts(ctx, c)
	if err != nil {
		return false, nil, err
	}
	place, err := reader.place(ctx, c, ch, b.now)
	if err != nil {
		return false, nil, err
	}
	ch = ch.WithStoredFacts(place)
	var other *int64
	theirs := ch
	if channelType == core.ChannelTypeChat1a1 {
		if other, err = b.interlocutor1a1(ctx, c, channelID); err != nil {
			return false, nil, err
		}
		theirs.AuthorPersonID = other
		facts, err := reader.message(ctx, c, theirs, followMessage{ReceivedAt: b.now})
		if err != nil {
			return false, nil, err
		}
		theirs = theirs.WithStoredFacts(facts)
	}
	wakes := func(rules []core.FollowRule) bool {
		return core.ConversationCanWakeExchange(rules, ch) &&
			(channelType != core.ChannelTypeChat1a1 || core.InterlocutorCanWakeExchange(rules, other, theirs))
	}
	if !wakes(b.followRules) {
		return false, nil, nil
	}
	sets, err := b.keysReaching(ctx, c, channelID)
	if err != nil {
		return false, nil, err
	}
	silent := []keyFollowRow{}
	for _, set := range sets {
		if wakes(set.rules) {
			continue
		}
		res := core.ResolveFollowRule(set.rules, theirs, "")
		if res.Rule == nil {
			res = core.ResolveFollowRule(set.rules, ch, "")
		}
		if res.Rule != nil && res.Rule.ID != nil {
			silent = append(silent, keyFollowRow{keyID: set.keyID, ruleID: *res.Rule.ID,
				follows: core.KeyFollow{Urgency: "aucune", Silent: true}})
		}
	}
	return true, silent, nil
}

func (b *ingestBatch) interlocutor1a1(ctx context.Context, c *sql.Conn, channelID int64) (*int64, error) {
	owner, err := b.ownerID(ctx, c)
	if err != nil {
		return nil, err
	}
	members, err := rowMap(ctx, c,
		"SELECT DISTINCT personne_id FROM canal_membre "+
			"WHERE canal_id=? AND parti_le IS NULL AND personne_id IS NOT NULL", channelID)
	if err != nil {
		return nil, err
	}
	var candidates []int64
	for _, m := range members {
		if pid, ok := mapInt(m, "personne_id"); ok && (owner == nil || pid != *owner) {
			candidates = append(candidates, pid)
		}
	}
	if len(candidates) == 1 {
		return &candidates[0], nil
	}
	others, err := rowMap(ctx, c,
		"SELECT DISTINCT auteur_personne_id FROM message "+
			"WHERE canal_id=? AND emetteur='autrui' AND auteur_personne_id IS NOT NULL", channelID)
	if err != nil {
		return nil, err
	}
	if len(others) == 1 {
		if pid, ok := mapInt(others[0], "auteur_personne_id"); ok {
			return &pid, nil
		}
	}
	return nil, nil
}

func (b *ingestBatch) channelTitleFor(ctx context.Context, c *sql.Conn, channelID int64) (string, error) {
	if title, ok := b.channelTitles[channelID]; ok {
		return title, nil
	}
	row, err := oneRow(ctx, c, "SELECT titre FROM "+b.db.storedChannels()+" WHERE id=?", channelID)
	if err != nil {
		return "", err
	}
	title := ""
	if row != nil {
		title = rowString(row, "titre")
	}
	b.channelTitles[channelID] = title
	return title, nil
}

func (b *ingestBatch) channelAttachmentFor(ctx context.Context, c *sql.Conn, channelID int64) (channelAttachment, error) {
	if cached, ok := b.attachments[channelID]; ok {
		return cached, nil
	}
	row, err := oneRow(ctx, c,
		"SELECT sujet_id, dossier_id FROM message WHERE canal_id=? AND (sujet_id IS NOT NULL OR dossier_id IS NOT NULL) "+
			"ORDER BY recu_le DESC, id DESC LIMIT 1", channelID)
	if err != nil {
		return channelAttachment{}, err
	}
	att := channelAttachment{}
	if row != nil {
		att = channelAttachment{topicID: intPtr(row, "sujet_id"), caseID: intPtr(row, "dossier_id")}
	}
	b.attachments[channelID] = att
	return att, nil
}

func (b *ingestBatch) followChannelMetaFor(ctx context.Context, c *sql.Conn, channelID int64) (followChannelMeta, error) {
	if cached, ok := b.followChannels[channelID]; ok {
		return cached, nil
	}
	row, err := oneRow(ctx, c, "SELECT ref_externe, compte_id FROM canal WHERE id=?", channelID)
	if err != nil {
		return followChannelMeta{}, err
	}
	meta := followChannelMeta{}
	if row != nil {
		meta = followChannelMeta{ref: rowString(row, "ref_externe"), accountID: intPtr(row, "compte_id")}
	}
	b.followChannels[channelID] = meta
	return meta, nil
}

func (b *ingestBatch) extendEventIdentifiers(ctx context.Context, c *sql.Conn,
	ids []core.EventIdentifier) ([]core.EventIdentifier, error) {
	if len(ids) == 0 {
		return ids, nil
	}
	refs, uids, seen := splitEventIdentifiers(ids)
	clauses, args := b.eventBridgeWhere(refs, uids)
	if len(clauses) == 0 {
		return ids, nil
	}
	rows, err := rowMap(ctx, c,
		"SELECT e.ref_evenement, e.ical_uid FROM evenement e JOIN canal c ON c.id=e.canal_id "+
			"WHERE c.systeme=? AND (e.compte_id IS ?) AND (e.espace_id IS ?) AND ("+strings.Join(clauses, " OR ")+")",
		args...)
	if err != nil {
		return nil, err
	}
	out := append([]core.EventIdentifier(nil), ids...)
	for _, r := range rows {
		refVal, uidVal := rowString(r, "ref_evenement"), rowString(r, "ical_uid")
		if uidVal != "" && containsString(refs, refVal) {
			out = appendUniqueEventID(out, seen, core.EventIdentifier{Type: "ical_uid", Value: uidVal})
		}
		if refVal != "" && containsString(uids, uidVal) {
			out = appendUniqueEventID(out, seen, core.EventIdentifier{Type: "event_id", Value: refVal})
		}
	}
	return out, nil
}

func splitEventIdentifiers(ids []core.EventIdentifier) ([]string, []string, map[core.EventIdentifier]bool) {
	var refs, uids []string
	seen := make(map[core.EventIdentifier]bool, len(ids))
	for _, id := range ids {
		seen[id] = true
		switch id.Type {
		case "event_id":
			refs = append(refs, id.Value)
		case "ical_uid":
			uids = append(uids, id.Value)
		}
	}
	return refs, uids, seen
}

func (b *ingestBatch) eventBridgeWhere(refs, uids []string) ([]string, []any) {
	var clauses []string
	args := []any{b.system, int64PtrOrNil(b.accountID), int64PtrOrNil(b.spaceID)}
	if len(refs) > 0 {
		clauses = append(clauses, "e.ref_evenement IN ("+placeHolders(len(refs))+")")
		for _, r := range refs {
			args = append(args, r)
		}
	}
	if len(uids) > 0 {
		clauses = append(clauses, "e.ical_uid IN ("+placeHolders(len(uids))+")")
		for _, u := range uids {
			args = append(args, u)
		}
	}
	return clauses, args
}

func appendUniqueEventID(out []core.EventIdentifier, seen map[core.EventIdentifier]bool,
	id core.EventIdentifier) []core.EventIdentifier {
	if seen[id] {
		return out
	}
	seen[id] = true
	return append(out, id)
}

func (b *ingestBatch) dedupCandidates(ctx context.Context, c *sql.Conn,
	kind string) ([]core.EventDedupCandidate, error) {
	source := b.meetingAgenda
	channelType := core.ChannelAgenda
	if kind == "mails" {
		source = b.meetingMails
		channelType = core.ChannelMail
	}
	byID := map[int64]*core.EventDedupCandidate{}
	for _, cand := range source {
		cp := cand
		cp.Identifiers = append([]core.EventIdentifier(nil), cand.Identifiers...)
		byID[cand.MessageID] = &cp
	}
	rows, err := rowMap(ctx, c,
		"SELECT l.objet_id AS message_id, l.type AS type_lien, l.valeur, m.recu_le "+
			"FROM lien l JOIN message m ON m.id=l.objet_id JOIN canal c ON c.id=m.canal_id "+
			"WHERE l.objet_table='message' AND l.systeme=? AND l.type IN ('ical_uid','event_id') "+
			"AND c.systeme=? AND c.type=? AND (c.compte_id IS ?) AND (c.espace_id IS ?) "+
			"AND m.statut <> 'ignore' AND m.de_titulaire = 0",
		b.system, b.system, channelType, int64PtrOrNil(b.accountID), int64PtrOrNil(b.spaceID))
	if err != nil {
		return nil, err
	}
	paired, err := b.loadAgendaDedupPaired(ctx, c, len(rows) > 0, kind == "agenda")
	if err != nil {
		return nil, err
	}
	mergeAgendaDedupRows(byID, rows, paired)
	out := make([]core.EventDedupCandidate, 0, len(byID))
	for _, entry := range byID {
		ext, err := b.extendEventIdentifiers(ctx, c, entry.Identifiers)
		if err != nil {
			return nil, err
		}
		entry.Identifiers = ext
		out = append(out, *entry)
	}
	return out, nil
}

func (b *ingestBatch) loadAgendaDedupPaired(ctx context.Context, c *sql.Conn,
	needed, includeTargetID bool) (map[int64]bool, error) {
	paired := map[int64]bool{}
	if !needed {
		return paired, nil
	}
	dedupRows, err := rowMap(ctx, c,
		"SELECT objet_id, valeur FROM lien WHERE objet_table='message' AND systeme=? AND type='agenda_dedup'",
		b.system)
	if err != nil {
		return nil, err
	}
	for _, r := range dedupRows {
		paired[mustInt(r, "objet_id")] = true
		if includeTargetID {
			if target, err := strconv.ParseInt(rowString(r, "valeur"), 10, 64); err == nil {
				paired[target] = true
			}
		}
	}
	return paired, nil
}

func mergeAgendaDedupRows(byID map[int64]*core.EventDedupCandidate, rows []map[string]any, paired map[int64]bool) {
	for _, r := range rows {
		mid := mustInt(r, "message_id")
		entry, ok := byID[mid]
		if !ok {
			entry = &core.EventDedupCandidate{
				MessageID:  mid,
				ReceivedAt: rowString(r, "recu_le"),
				Paired:     paired[mid],
			}
			byID[mid] = entry
		} else {
			entry.Paired = entry.Paired || paired[mid]
			if entry.ReceivedAt == "" {
				entry.ReceivedAt = rowString(r, "recu_le")
			}
		}
		entry.Identifiers = append(entry.Identifiers, core.EventIdentifier{
			Type: rowString(r, "type_lien"), Value: rowString(r, "valeur"),
		})
	}
}

func markBatchPaired(list []core.EventDedupCandidate, messageID int64) {
	for i := range list {
		if list[i].MessageID == messageID {
			list[i].Paired = true
		}
	}
}

func messageIngestFiles(m core.SourceMessage) []core.IngestFile {
	out := make([]core.IngestFile, 0, len(m.Attachments)+len(m.Images))
	for _, p := range m.Attachments {
		out = append(out, core.IngestFile{SourceFile: p, Kind: core.AttachmentKindFile})
	}
	for _, img := range m.Images {
		out = append(out, core.IngestFile{SourceFile: img, Kind: core.AttachmentKindImage})
	}
	return out
}

func toMessageRecipients(recipients []core.SourceRecipient) []core.MessageRecipient {
	out := make([]core.MessageRecipient, 0, len(recipients))
	for _, r := range recipients {
		out = append(out, core.MessageRecipient{Mail: r.Mail, Role: r.Role})
	}
	return out
}

// Corrects the race where a send ref is recorded after the message was collected.
func (d *DB) fixSentSendersOnConn(ctx context.Context, c *sql.Conn) (int64, error) {
	copies, err := sentCopiesOnConn(ctx, c, d.nowISO())
	if err != nil {
		return 0, err
	}
	rows, err := rowMap(ctx, c, "SELECT m.id FROM message m WHERE m.ref_message IN "+
		"(SELECT ref_message FROM envoi WHERE ref_message IS NOT NULL) AND "+sentCopyNotYetAgent)
	if err != nil {
		return 0, fmt.Errorf("fix sent message senders: %w", err)
	}
	for _, row := range rows {
		copies[mustInt(row, "id")] = true
	}
	var fixed int64
	for _, id := range slices.Sorted(maps.Keys(copies)) {
		changed, err := d.updateOnConn(ctx, c, "message", id, "code", 0, Field{Name: "emetteur", Value: core.SenderAgent})
		if err != nil {
			return 0, fmt.Errorf("fix sent message senders: %w", err)
		}
		fixed += int64(len(changed))
	}
	return fixed, nil
}
