// Persons are only looked up by their identifiers here, never created or completed (#352).
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

type sealedIngest struct {
	sealed         map[int64]bool // sealed persons; their messages are dropped
	sourceChannels map[string]*core.SourceChannel
	sourceMessages []core.SourceMessage
	participants   map[string][]sealedParticipant // by channel ref
}

func newSealedIngest(sealed map[int64]bool, collection core.Collection) sealedIngest {
	return sealedIngest{sealed: sealed, sourceMessages: collection.Messages,
		participants: map[string][]sealedParticipant{}}
}

func loadSealedPersonsOnConn(ctx context.Context, c *sql.Conn) (map[int64]bool, error) {
	rows, err := rowMap(ctx, c, sealedPersonIDsSQL)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]bool, len(rows))
	for _, row := range rows {
		out[mustInt(row, "id")] = true
	}
	return out, nil
}

// One sealed match is enough.
func (b *ingestBatch) sealedIdentity(ctx context.Context, c *sql.Conn, mail, accountID, appID, phone,
	messagingID string) (sealedParticipant, error) {
	var out sealedParticipant
	out.Owner = b.ownerAddrSet[strings.ToLower(strings.TrimSpace(mail))]
	if phone != "" {
		tel, _ := core.TryNormalizePhoneNumber(phone, nil, b.defaultCountryCode)
		out.Owner = out.Owner || (tel != "" && b.ownerPhoneSet[tel])
	}
	ownerID, err := b.ownerID(ctx, c)
	if err != nil {
		return out, err
	}
	for _, ident := range core.AuthorIdentifiers(mail, accountID, appID, phone, messagingID, b.defaultCountryCode) {
		pid, err := b.personByIdentity(ctx, c, ident.Type, ident.Value)
		if err != nil {
			return out, err
		}
		if pid == nil {
			continue
		}
		out.Owner = out.Owner || (ownerID != nil && *pid == *ownerID)
		out.Sealed = out.Sealed || b.sealed[*pid]
	}
	return out, nil
}

func (b *ingestBatch) sealedMessage(ctx context.Context, c *sql.Conn, m core.SourceMessage,
	channelID int64, channelType string) (bool, error) {
	if len(b.sealed) == 0 {
		return false, nil
	}
	author := sealedParticipant{}
	if !m.FromOwner && channelType != core.ChannelNotes {
		var err error
		author, err = b.sealedIdentity(ctx, c, m.Author.Mail, m.Author.AccountID, m.AuthorAppID,
			m.Author.Phone, m.Author.MessagingID)
		if err != nil {
			return false, err
		}
	}
	participants, err := b.conversationParticipants(ctx, c, m.ChannelRef, channelID)
	if err != nil {
		return false, err
	}
	return dropsSealedMessage(author.Sealed, channelType, participants), nil
}

// The blind copies among the typed addresses are participants too.
func mailParticipants(m core.SourceMessage) []core.SourceRecipient {
	if m.MailFacts == nil {
		return m.Recipients
	}
	return append(append([]core.SourceRecipient{}, m.Recipients...), m.MailFacts.Addresses...)
}

// A new conversation is judged on the whole batch, not on the messages written before this one. Cached per
// channel ref, which a rolled-back savepoint cannot hand to another channel.
func (b *ingestBatch) conversationParticipants(ctx context.Context, c *sql.Conn, ref string,
	channelID int64) ([]sealedParticipant, error) {
	if cached, ok := b.participants[ref]; ok {
		return cached, nil
	}
	out, err := b.storedParticipants(ctx, c, channelID)
	if err != nil {
		return nil, err
	}
	var persons []core.SourcePerson
	if ch := b.sourceChannels[ref]; ch != nil {
		persons = append(persons, ch.Members...)
	}
	for _, m := range b.sourceMessages {
		if m.ChannelRef != ref {
			continue
		}
		if !m.FromOwner {
			author, err := b.sealedIdentity(ctx, c, m.Author.Mail, m.Author.AccountID, m.AuthorAppID,
				m.Author.Phone, m.Author.MessagingID)
			if err != nil {
				return nil, err
			}
			out = append(out, author)
		}
		for _, r := range mailParticipants(m) {
			if (r.Mail != "" || r.Name != "") && (r.Role == "to" || r.Role == "cc" || r.Role == core.MailRoleBcc) {
				persons = append(persons, core.SourcePerson{Name: r.Name, Mail: r.Mail})
			}
		}
	}
	for _, p := range persons {
		participant, err := b.sealedIdentity(ctx, c, p.Mail, p.AccountID, "", p.Phone, p.MessagingID)
		if err != nil {
			return nil, err
		}
		out = append(out, participant)
	}
	b.participants[ref] = out
	return out, nil
}

type storedParticipantRow struct {
	personID       *int64
	owner          bool
	unresolvedMail string
}

func storedParticipantsSQL() string {
	return "SELECT p.personne_id, COALESCE(pe.est_titulaire,0) AS titulaire, " +
		"CASE WHEN p.personne_id IS NULL THEN lower(COALESCE(p.mail,'')) ELSE '' END AS mail " +
		"FROM (" + channelParticipantsSQL("?") + ") p LEFT JOIN personne pe ON pe.id=p.personne_id"
}

func unresolvedParticipantMails(rows []storedParticipantRow) map[string]bool {
	var needed map[string]bool
	for _, r := range rows {
		if r.personID == nil && r.unresolvedMail != "" {
			if needed == nil {
				needed = map[string]bool{}
			}
			needed[r.unresolvedMail] = true
		}
	}
	return needed
}

func buildStoredParticipants(rows []storedParticipantRow, sealed map[int64]bool,
	ownerMails map[string]bool) []sealedParticipant {
	out := make([]sealedParticipant, 0, len(rows))
	for _, r := range rows {
		owner := r.owner || (r.personID == nil && r.unresolvedMail != "" && ownerMails[r.unresolvedMail])
		out = append(out, sealedParticipant{
			Owner:  owner,
			Sealed: r.personID != nil && sealed[*r.personID],
		})
	}
	return out
}

func (b *ingestBatch) storedParticipants(ctx context.Context, c *sql.Conn,
	channelID int64) ([]sealedParticipant, error) {
	rows, err := rowMap(ctx, c, storedParticipantsSQL(), channelID, channelID, channelID)
	if err != nil {
		return nil, err
	}
	parsed := make([]storedParticipantRow, 0, len(rows))
	for _, row := range rows {
		parsed = append(parsed, storedParticipantRow{
			personID:       intPtr(row, "personne_id"),
			owner:          rowIntValue(row, "titulaire") != 0,
			unresolvedMail: rowString(row, "mail"),
		})
	}
	needed := unresolvedParticipantMails(parsed)
	var ownerMails map[string]bool
	if len(needed) > 0 {
		ownerMails, err = ownerMailsForUnresolvedOnConn(ctx, c, needed)
		if err != nil {
			return nil, err
		}
	}
	return buildStoredParticipants(parsed, b.sealed, ownerMails), nil
}
