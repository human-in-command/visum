// Author resolution, person creation and mandate coverage SQL helpers for collection ingest
// (ported from `rattacher_auteur`, `_creer_personne`, `_lien_a_confirmer`, `_groupes_de` and
// `couverture_mandat_auto` of `assistant/collecte.py`). Every operation runs on the caller's open
// transaction connection.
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

// authorInput holds the raw source fields of an author to resolve against `identite` / `personne`.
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

// attachAuthor resolves an author by certain identifiers only, never by display name
// (`collecte.rattacher_auteur`, visum#144). Returns (personID, created, nature, err).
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
		pid, err := personByIdentityOnConn(ctx, c, ident.Type, ident.Value)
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

func (b *ingestBatch) knownPersons(ctx context.Context, c *sql.Conn) (map[int64]bool, error) {
	if b.knownLoaded {
		return b.known, nil
	}
	rows, err := rowMap(ctx, c, triageKnownSQL)
	if err != nil {
		return nil, err
	}
	b.known = make(map[int64]bool, len(rows))
	for _, r := range rows {
		if id, ok := mapInt(r, "id"); ok {
			b.known[id] = true
		}
	}
	b.knownLoaded = true
	return b.known, nil
}

// autoMandateCoverage checks whether a message is covered by an active automatic mandate without a
// topic, or would become covered once its topic is qualified (`collecte.couverture_mandat_auto`).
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
