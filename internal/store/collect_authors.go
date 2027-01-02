// Every operation runs on the caller's open transaction connection.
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

type authorInput struct {
	Name        string
	Mail        string
	AccountID   string
	AppID       string
	Phone       string
	MessagingID string
	ChannelID   *int64
	Create      bool
}

func (b *ingestBatch) ownerID(ctx context.Context, c *sql.Conn) (*int64, error) {
	if b.ownerLoaded {
		return b.ownerIDVal, nil
	}
	row, err := oneRow(ctx, c, "SELECT id FROM personne WHERE est_titulaire=1 ORDER BY id LIMIT 1")
	if err != nil {
		return nil, err
	}
	if row != nil {
		id := mustInt(row, "id")
		b.ownerIDVal = &id
	}
	b.ownerLoaded = true
	return b.ownerIDVal, nil
}

func personByIdentityOnConn(ctx context.Context, c *sql.Conn, kind, value string) (*int64, error) {
	if value == "" {
		return nil, nil
	}
	row, err := oneRow(ctx, c,
		"SELECT personne_id FROM identite WHERE type=? AND lower(valeur)=lower(?) AND valide_au IS NULL "+
			"ORDER BY id DESC LIMIT 1", kind, value)
	if err != nil || row == nil {
		return nil, err
	}
	return intPtr(row, "personne_id"), nil
}

func asciiLower(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			buf := []byte(s)
			for ; i < len(buf); i++ {
				if buf[i] >= 'A' && buf[i] <= 'Z' {
					buf[i] += 'a' - 'A'
				}
			}
			return string(buf)
		}
	}
	return s
}

func identityCacheKey(kind, value string) string {
	return kind + "\x00" + asciiLower(value)
}

func cloneInt64Ptr(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func (b *ingestBatch) personByIdentity(ctx context.Context, c *sql.Conn, kind, value string) (*int64, error) {
	if value == "" {
		return nil, nil
	}
	key := identityCacheKey(kind, value)
	if cached, ok := b.identCache[key]; ok {
		return cloneInt64Ptr(cached), nil
	}
	pid, err := personByIdentityOnConn(ctx, c, kind, value)
	if err != nil {
		return nil, err
	}
	if b.identCache == nil {
		b.identCache = map[string]*int64{}
	}
	b.identCache[key] = cloneInt64Ptr(pid)
	return pid, nil
}

func personNatureOnConn(ctx context.Context, c *sql.Conn, pid int64) (string, error) {
	row, err := oneRow(ctx, c, "SELECT nature FROM personne WHERE id=?", pid)
	if err != nil {
		return "", err
	}
	if row == nil {
		return core.NatureHuman, nil
	}
	return rowString(row, "nature"), nil
}

func (b *ingestBatch) originFor(ctx context.Context, c *sql.Conn, channelID *int64) (channelOrigin, error) {
	if b.accountID != nil || channelID == nil {
		return channelOrigin{system: b.system, accountID: b.accountID, spaceID: b.spaceID}, nil
	}
	if cached, ok := b.origins[*channelID]; ok {
		return cached, nil
	}
	row, err := oneRow(ctx, c, "SELECT systeme, compte_id, espace_id FROM canal WHERE id=?", *channelID)
	if err != nil {
		return channelOrigin{}, err
	}
	origin := channelOrigin{system: b.system}
	if row != nil {
		origin = channelOrigin{
			system:    rowString(row, "systeme"),
			accountID: intPtr(row, "compte_id"),
			spaceID:   intPtr(row, "espace_id"),
		}
	}
	b.origins[*channelID] = origin
	return origin, nil
}

func (b *ingestBatch) linkIdentities(ctx context.Context, c *sql.Conn, pid int64,
	idents []core.AuthorIdentifier, channelID *int64) error {
	origin, err := b.originFor(ctx, c, channelID)
	if err != nil {
		return err
	}
	for _, ident := range idents {
		key := []Field{
			{Name: "personne_id", Value: pid},
			{Name: "systeme", Value: origin.system},
			{Name: "compte_id", Value: int64PtrOrNil(origin.accountID)},
			{Name: "espace_id", Value: int64PtrOrNil(origin.spaceID)},
			{Name: "type", Value: ident.Type},
			{Name: "valeur", Value: ident.Value},
		}
		if _, _, err := b.db.versionOnConn(ctx, c, "identite", key, nil, b.now, "code", 0); err != nil {
			return err
		}
		delete(b.identCache, identityCacheKey(ident.Type, ident.Value))
	}
	return nil
}

func freeSlugOnConn(ctx context.Context, c *sql.Conn, base string) (string, error) {
	if base == "" {
		base = core.AttachUnknown
	}
	slug := base
	for n := 1; ; n++ {
		row, err := oneRow(ctx, c, "SELECT id FROM personne WHERE slug=?", slug)
		if err != nil {
			return "", err
		}
		if row == nil {
			return slug, nil
		}
		slug = fmt.Sprintf("%s-%d", base, n+1)
	}
}

func (b *ingestBatch) createPerson(ctx context.Context, c *sql.Conn, in authorInput,
	idents []core.AuthorIdentifier) (int64, string, error) {
	nature := core.AuthorNature(in.Name, in.Mail, in.AccountID, in.Phone, in.MessagingID, b.defaultCountryCode)
	tel := ""
	if in.Phone != "" {
		tel, _ = core.TryNormalizePhoneNumber(in.Phone, nil, b.defaultCountryCode)
	}
	msgID := strings.TrimSpace(in.MessagingID)
	base := core.PersonSlugBase(in.Name, in.Mail, tel, msgID)
	slug, err := freeSlugOnConn(ctx, c, base)
	if err != nil {
		return 0, "", err
	}
	displayName := firstNonEmpty(in.Name, in.Mail, tel, msgID, base)
	pid, err := b.db.insertOnConn(ctx, c, "personne", "code", 0, true,
		Field{Name: "slug", Value: slug},
		Field{Name: "nom", Value: displayName},
		Field{Name: "nature", Value: nature},
		Field{Name: "est_titulaire", Value: int64(0)},
	)
	if err != nil {
		return 0, "", err
	}
	if err := b.linkIdentities(ctx, c, pid, idents, in.ChannelID); err != nil {
		return 0, "", err
	}
	if nature != "humain" { //nolint:misspell // stored default nature, shared with Python
		origin, err := b.originFor(ctx, c, in.ChannelID)
		if err != nil {
			return 0, "", err
		}
		if err := markCollectedOnConn(ctx, c, pid, origin); err != nil {
			return 0, "", err
		}
	}
	_, _, err = b.db.versionOnConn(ctx, c, "confiance",
		[]Field{{Name: "personne_id", Value: pid}},
		[]Field{
			{Name: "niveau", Value: "a_qualifier"},
			{Name: "raison", Value: b.tr.T("msg.collecte.created_unknown_author")},
			{Name: "source", Value: "observe"},
		},
		b.now, "code", 0)
	if err != nil {
		return 0, "", err
	}
	b.created[pid] = true
	return pid, nature, nil
}

func (b *ingestBatch) linkAwaitingConfirmation(ctx context.Context, c *sql.Conn,
	ident core.AuthorIdentifier) (bool, error) {
	if !b.unconfirmedReady {
		linked, confirmed, err := byNameIdentities(ctx, c)
		if err != nil {
			return false, err
		}
		b.unconfirmedIDs = map[int64]bool{}
		for id := range linked {
			if !confirmed[id] {
				b.unconfirmedIDs[id] = true
			}
		}
		b.unconfirmedReady = true
	}
	if len(b.unconfirmedIDs) == 0 {
		return false, nil
	}
	row, err := oneRow(ctx, c,
		"SELECT id FROM identite WHERE type=? AND lower(valeur)=lower(?) AND valide_au IS NULL "+
			"ORDER BY id DESC LIMIT 1", ident.Type, ident.Value)
	if err != nil || row == nil {
		return false, err
	}
	return b.unconfirmedIDs[mustInt(row, "id")], nil
}

// Resolved by certain identifiers only, never by display name (visum#144).
func (b *ingestBatch) attachAuthor(ctx context.Context, c *sql.Conn,
	in authorInput) (*int64, bool, string, error) {
	idents := core.AuthorIdentifiers(in.Mail, in.AccountID, in.AppID, in.Phone, in.MessagingID, b.defaultCountryCode)
	if len(idents) == 0 {
		nature := ""
		if in.Name != "" {
			nature = core.AuthorNature(in.Name, in.Mail, in.AccountID, in.Phone, in.MessagingID, b.defaultCountryCode)
		}
		return nil, false, nature, nil
	}
	key := authorCacheKey(idents)
	if cached, ok := b.authors[key]; ok {
		nature, err := personNatureOnConn(ctx, c, cached)
		if err != nil {
			return nil, false, "", err
		}
		pid := cached
		return &pid, b.created[cached], nature, nil
	}
	resolved := make([]core.ResolvedIdentifier, len(idents))
	for i, ident := range idents {
		pid, err := b.personByIdentity(ctx, c, ident.Type, ident.Value)
		if err != nil {
			return nil, false, "", err
		}
		resolved[i] = core.ResolvedIdentifier{Type: ident.Type, Value: ident.Value, PersonID: pid}
	}
	way, pid, free := core.DecideAuthorAttachment(resolved)
	if way == core.AttachByIdentity && len(free) > 0 {
		if err := b.attachFreeIdentities(ctx, c, *pid, resolved, free, in.ChannelID); err != nil {
			return nil, false, "", err
		}
	} else if way == core.AttachCreate && in.Create {
		createdID, _, err := b.createPerson(ctx, c, in, idents)
		if err != nil {
			return nil, false, "", err
		}
		pid = &createdID
	}
	if pid == nil {
		return nil, false, "", nil
	}
	b.authors[key] = *pid
	nature, err := personNatureOnConn(ctx, c, *pid)
	if err != nil {
		return nil, false, "", err
	}
	return pid, way == core.AttachCreate, nature, nil
}

func (b *ingestBatch) attachFreeIdentities(ctx context.Context, c *sql.Conn, pid int64,
	resolved []core.ResolvedIdentifier, free []core.AuthorIdentifier, channelID *int64) error {
	unconfirmed, err := b.linkAwaitingConfirmation(ctx, c, firstMatchedIdentifier(resolved))
	if err != nil || unconfirmed {
		return err
	}
	return b.linkIdentities(ctx, c, pid, free, channelID)
}

func (b *ingestBatch) personGroups(ctx context.Context, c *sql.Conn, pid *int64) ([]int64, error) {
	if pid == nil {
		return []int64{}, nil
	}
	if cached, ok := b.groups[*pid]; ok {
		return cached, nil
	}
	rows, err := rowMap(ctx, c,
		"SELECT groupe_id FROM groupe_membre WHERE personne_id=? AND valide_au IS NULL", *pid)
	if err != nil {
		return nil, err
	}
	groups := make([]int64, 0, len(rows))
	for _, r := range rows {
		if gid, ok := mapInt(r, "groupe_id"); ok {
			groups = append(groups, gid)
		}
	}
	b.groups[*pid] = groups
	return groups, nil
}

func isPersonKnownOnConn(ctx context.Context, c *sql.Conn, pid int64) (bool, error) {
	known, err := knownPeopleForIDs(ctx, c, []int64{pid})
	if err != nil {
		return false, err
	}
	return known[pid], nil
}

func (b *ingestBatch) isPersonKnown(ctx context.Context, c *sql.Conn, pid int64) (bool, error) {
	if known, ok := b.knownCache[pid]; ok {
		return known, nil
	}
	known, err := isPersonKnownOnConn(ctx, c, pid)
	if err != nil {
		return false, err
	}
	if b.knownCache == nil {
		b.knownCache = map[int64]bool{}
	}
	b.knownCache[pid] = known
	return known, nil
}

func (b *ingestBatch) knownMapForAuthor(ctx context.Context, c *sql.Conn,
	pid *int64, created bool) (map[int64]bool, error) {
	if pid == nil || created {
		return map[int64]bool{}, nil
	}
	known, err := b.isPersonKnown(ctx, c, *pid)
	if err != nil {
		return nil, err
	}
	return knownMapFor(*pid, known), nil
}

func knownMapFor(pid int64, known bool) map[int64]bool {
	if !known {
		return map[int64]bool{}
	}
	return map[int64]bool{pid: true}
}

func isTriageReply(fromOwner bool, sender string) bool {
	switch sender {
	case core.SenderOwner, core.SenderAgent, core.SenderPresumedAgent:
		return true
	case "":
		return fromOwner
	default:
		return false
	}
}

func dropUnknownKnownEntries(cache map[int64]bool) {
	for id, known := range cache {
		if !known {
			delete(cache, id)
		}
	}
}

func channelHasOwnerReplyForMessageOnConn(ctx context.Context, c *sql.Conn,
	channelID int64, channelType, receivedAt string) (bool, error) {
	if channelType == core.ChannelTypeChat1a1 {
		row, err := oneRow(ctx, c,
			"SELECT 1 AS hit FROM message r WHERE r.canal_id=? AND "+triageReplyUnindexed+" LIMIT 1",
			channelID)
		return row != nil, err
	}
	row, err := oneRow(ctx, c,
		"SELECT 1 AS hit FROM message r WHERE r.canal_id=? AND r.recu_le>? AND "+triageReplyUnindexed+" LIMIT 1",
		channelID, receivedAt)
	return row != nil, err
}

func (b *ingestBatch) updateKnownCacheAfterInsert(ctx context.Context, c *sql.Conn,
	channelID int64, channelType string, pid *int64, fromOwner bool, sender, receivedAt string) error {
	if isTriageReply(fromOwner, sender) {
		dropUnknownKnownEntries(b.knownCache)
		return nil
	}
	if pid == nil {
		return nil
	}
	known, cached := b.knownCache[*pid]
	if !cached || known {
		return nil
	}
	replied, err := channelHasOwnerReplyForMessageOnConn(ctx, c, channelID, channelType, receivedAt)
	if err != nil {
		return err
	}
	if replied {
		b.knownCache[*pid] = true
	}
	return nil
}

func (b *ingestBatch) autoMandateCoverage(ctx context.Context, c *sql.Conn, channelID int64,
	channelType string, pid *int64, presumedTopicID *int64) (bool, []int64, error) {
	groups, err := b.personGroups(ctx, c, pid)
	if err != nil {
		return false, nil, err
	}
	cid := channelID
	ct := channelType
	sendCtx := core.SendContext{
		ChannelID:     &cid,
		ChannelType:   &ct,
		TopicID:       nil,
		Interlocutors: []core.SendInterlocutor{{PersonID: pid, Groups: groups}},
	}
	covered, topics := core.CoveredByAutoMandate(b.matrix, core.WokenMessage{Send: sendCtx, PresumedTopic: presumedTopicID},
		b.defaultMark)
	return covered, topics, nil
}

func authorCacheKey(idents []core.AuthorIdentifier) string {
	var sb strings.Builder
	for i, ident := range idents {
		if i > 0 {
			sb.WriteByte('\x00')
		}
		sb.WriteString(ident.Type)
		sb.WriteByte('=')
		sb.WriteString(ident.Value)
	}
	return sb.String()
}

func firstMatchedIdentifier(resolved []core.ResolvedIdentifier) core.AuthorIdentifier {
	for _, r := range resolved {
		if r.PersonID != nil {
			return core.AuthorIdentifier{Type: r.Type, Value: r.Value}
		}
	}
	return core.AuthorIdentifier{}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
