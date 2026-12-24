// Targets of an outbound write and the sealed persons (#352): the reads a send, a mail, a reaction or a calendar
// write makes before leaving, over the definition of sealed_filter.go. Read-only.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"strings"
)

// anyPersonSealedSQL counts the sealed persons among n identifiers.
func anyPersonSealedSQL(n int) string {
	return "SELECT COUNT(*) FROM (" + sealedPersonIDsSQL + ") s WHERE s.id IN (" + placeHolders(n) + ")"
}

// channelSealedSQL counts the sealed conversations holding the given identifier.
func channelSealedSQL() string {
	return "SELECT COUNT(*) FROM (" + sealedChannelIDsSQL() + ") s WHERE s.canal_id=?"
}

// sealedAddressesSQL selects, among n lower-case addresses, those that identify a sealed person.
func sealedAddressesSQL(n int) string {
	return "SELECT lower(valeur) AS adresse FROM main.identite WHERE type='mail' AND personne_id IN (" +
		sealedPersonIDsSQL + ") AND lower(valeur) IN (" + placeHolders(n) + ")"
}

// addressKey is the form two addresses are compared in.
func addressKey(address string) string {
	return strings.ToLower(strings.TrimSpace(address))
}

// addressesAmong keeps the addresses, as given, whose key is in found. Pure.
func addressesAmong(addresses []string, found map[string]bool) []string {
	out := []string{}
	for _, address := range addresses {
		if found[addressKey(address)] {
			out = append(out, address)
		}
	}
	return out
}

// AnyPersonSealed reports whether one of these persons is sealed.
func (d *DB) AnyPersonSealed(ctx context.Context, personIDs []int64) (bool, error) {
	if len(personIDs) == 0 {
		return false, nil
	}
	args := make([]any, len(personIDs))
	for i, id := range personIDs {
		args[i] = id
	}
	return d.countsSome(ctx, anyPersonSealedSQL(len(args)), args...)
}

// ChannelTargetSealed reports whether a write to this conversation reaches a sealed one (sealed_filter.go): a
// one-to-one with a sealed person, or a conversation whose non-owner participants are all sealed.
func (d *DB) ChannelTargetSealed(ctx context.Context, channelID int64) (bool, error) {
	return d.countsSome(ctx, channelSealedSQL(), channelID)
}

func (d *DB) countsSome(ctx context.Context, query string, args ...any) (bool, error) {
	var count int64
	err := d.readConn(ctx, func(c *sql.Conn) error {
		return c.QueryRowContext(ctx, query, args...).Scan(&count)
	})
	return count > 0, err
}

// SealedRecipients answers the addresses that belong to a sealed person, whatever their case.
func (d *DB) SealedRecipients(ctx context.Context, addresses []string) ([]string, error) {
	if len(addresses) == 0 {
		return []string{}, nil
	}
	args := make([]any, len(addresses))
	for i, address := range addresses {
		args[i] = addressKey(address)
	}
	found := map[string]bool{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, sealedAddressesSQL(len(args)), args...)
		for _, row := range rows {
			found[addressKey(rowString(row, "adresse"))] = true
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return addressesAmong(addresses, found), nil
}

// AnyoneSealed reports whether a person is sealed at all.
func (d *DB) AnyoneSealed(ctx context.Context) (bool, error) {
	return d.countsSome(ctx, "SELECT COUNT(*) FROM ("+sealedPersonIDsSQL+")")
}

// OwnerAddresses are the addresses known to be the owner's.
func (d *DB) OwnerAddresses(ctx context.Context) ([]string, error) {
	out := []string{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		return eachRow(ctx, c, ownerMailsSQL, func(scan scanFunc) error {
			var address string
			if err := scan(&address); err != nil {
				return err
			}
			out = append(out, address)
			return nil
		})
	})
	return out, err
}

// sealedMessageRefsSQL selects, among n source references, those of a sealed stored message.
func sealedMessageRefsSQL(n int) string {
	return "SELECT m.ref_message AS ref FROM main.message m WHERE m.ref_message IN (" + placeHolders(n) + ") AND " +
		sealedMessageCondition("m")
}

// SealedMessageRefs answers the source references that stand for a sealed stored message.
func (d *DB) SealedMessageRefs(ctx context.Context, refs []string) (map[string]bool, error) {
	found := map[string]bool{}
	if len(refs) == 0 {
		return found, nil
	}
	args := make([]any, len(refs))
	for i, ref := range refs {
		args[i] = ref
	}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, sealedMessageRefsSQL(len(args)), args...)
		for _, row := range rows {
			found[rowString(row, "ref")] = true
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return found, nil
}

// EventParticipant is one participant of a stored event: the person when resolved, the address when known.
type EventParticipant struct {
	PersonID *int64
	Mail     string
}

// EventParticipants reads the participants of a stored event.
func (d *DB) EventParticipants(ctx context.Context, eventID int64) ([]EventParticipant, error) {
	var out []EventParticipant
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, "SELECT personne_id, mail FROM evenement_participant WHERE evenement_id=?", eventID)
		for _, row := range rows {
			out = append(out, EventParticipant{PersonID: intPtr(row, "personne_id"), Mail: rowString(row, "mail")})
		}
		return err
	})
	return out, err
}
