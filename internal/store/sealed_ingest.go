// Ingest side of the sealed persons (#352): reads who is sealed and who takes part in a conversation, stored and in
// the collected batch, for the decision of sealed_filter.go. Persons are only looked up by their identifiers, never
// created or completed here. When nobody is sealed, nothing more is read.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// sealedIngest is the part of an ingest batch the sealed persons need.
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

// sealedIdentity says whether the identifiers of a collected person are the owner's or a sealed person's. One sealed
// match is enough.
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
		pid, err := personByIdentityOnConn(ctx, c, ident.Type, ident.Value)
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

// sealedMessage reports whether a collected message of the channel must be dropped.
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

// mailParticipants are the recipients of a collected mail, the blind copies among its typed addresses
// included.
func mailParticipants(m core.SourceMessage) []core.SourceRecipient {
	if m.MailFacts == nil {
		return m.Recipients
	}
	return append(append([]core.SourceRecipient{}, m.Recipients...), m.MailFacts.Addresses...)
}

// conversationParticipants gathers the stored participants of a channel and those the batch brings: a new
// conversation is judged on the whole batch, not on the messages written before this one. Cached per channel
// ref, which a rolled-back savepoint cannot hand to another channel.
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

func (b *ingestBatch) storedParticipants(ctx context.Context, c *sql.Conn,
	channelID int64) ([]sealedParticipant, error) {
	rows, err := rowMap(ctx, c,
		"SELECT p.personne_id, COALESCE(pe.est_titulaire,0) AS titulaire, "+
			"(p.personne_id IS NULL AND lower(COALESCE(p.mail,'')) IN ("+ownerMailsSQL+")) AS adresse_titulaire "+
			"FROM ("+channelParticipantsSQL("?")+") p LEFT JOIN personne pe ON pe.id=p.personne_id",
		channelID, channelID, channelID)
	if err != nil {
		return nil, err
	}
	out := make([]sealedParticipant, 0, len(rows))
	for _, row := range rows {
		pid := intPtr(row, "personne_id")
		out = append(out, sealedParticipant{
			Owner:  rowIntValue(row, "titulaire") != 0 || rowIntValue(row, "adresse_titulaire") != 0,
			Sealed: pid != nil && b.sealed[*pid],
		})
	}
	return out, nil
}
