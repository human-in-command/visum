//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

func anyPersonSealedSQL(n int) string {
	return "SELECT COUNT(*) FROM (" + sealedPersonIDsSQL + ") s WHERE s.id IN (" + placeHolders(n) + ")"
}

func channelSealedSQL() string {
	return "SELECT COUNT(*) FROM (" + sealedChannelIDsSQL() + ") s WHERE s.canal_id=?"
}

func sealedAddressesSQL(n int) string {
	return "SELECT lower(valeur) AS adresse FROM main.identite WHERE type='mail' AND personne_id IN (" +
		sealedPersonIDsSQL + ") AND lower(valeur) IN (" + placeHolders(n) + ")"
}

func addressKey(address string) string {
	return strings.ToLower(strings.TrimSpace(address))
}

func addressesAmong(addresses []string, found map[string]bool) []string {
	out := []string{}
	for _, address := range addresses {
		if found[addressKey(address)] {
			out = append(out, address)
		}
	}
	return out
}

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

func closedAmongSQL(n, m int, channel bool) string {
	query := "SELECT COUNT(*) FROM main.personne WHERE scelle_le IS NOT NULL AND scelle_ecriture=0 AND (id IN (" +
		placeHolders(n) + ") OR id IN (SELECT personne_id FROM main.identite WHERE type='mail' AND lower(valeur) IN (" +
		placeHolders(m) + "))"
	if channel {
		query += " OR id IN (SELECT personne_id FROM (" + channelParticipantsSQL("?") + ") WHERE personne_id IS NOT NULL)"
	}
	return query + ")"
}

// The strictest seal among those a write to this conversation, persons and addresses reaches (#914).
func (d *DB) TargetSeal(ctx context.Context, channelID int64, personIDs []int64,
	addresses []string) (core.TargetSeal, error) {
	channel, err := d.ChannelTargetSealed(ctx, channelID)
	if err != nil {
		return core.SealFull, err
	}
	people, err := d.AnyPersonSealed(ctx, personIDs)
	if err != nil {
		return core.SealFull, err
	}
	found, err := d.SealedRecipients(ctx, addresses)
	if err != nil {
		return core.SealFull, err
	}
	if !channel && !people && len(found) == 0 {
		return core.SealNone, nil
	}
	args := []any{}
	for _, id := range personIDs {
		args = append(args, id)
	}
	for _, address := range addresses {
		args = append(args, addressKey(address))
	}
	if channel {
		args = append(args, channelID, channelID, channelID)
	}
	closed, err := d.countsSome(ctx, closedAmongSQL(len(personIDs), len(addresses), channel), args...)
	if err != nil || closed {
		return core.SealFull, err
	}
	return core.SealReading, nil
}

// Sealed: a one-to-one with a sealed person, or a conversation whose non-owner participants are all sealed.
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

// Matched whatever the case of the address.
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

func (d *DB) AnyoneSealed(ctx context.Context) (bool, error) {
	return d.countsSome(ctx, "SELECT COUNT(*) FROM ("+sealedPersonIDsSQL+")")
}

func ownerMailSetOnConn(ctx context.Context, c *sql.Conn) (map[string]bool, error) {
	addrs := map[string]bool{}
	err := eachRow(ctx, c, ownerMailsSQL, func(scan scanFunc) error {
		var address string
		if err := scan(&address); err != nil {
			return err
		}
		if key := addressKey(address); key != "" {
			addrs[key] = true
		}
		return nil
	})
	return addrs, err
}

func (d *DB) OwnerAddresses(ctx context.Context) ([]string, error) {
	out := []string{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		addrs, err := ownerMailSetOnConn(ctx, c)
		if err != nil {
			return err
		}
		out = make([]string, 0, len(addrs))
		for addr := range addrs {
			out = append(out, addr)
		}
		slices.Sort(out)
		return nil
	})
	return out, err
}

func sealedMessageRefsSQL(n int) string {
	return "SELECT m.ref_message AS ref FROM main.message m WHERE m.ref_message IN (" + placeHolders(n) + ") AND " +
		sealedMessageCondition("m")
}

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

type EventParticipant struct {
	PersonID *int64
	Mail     string
}

func (d *DB) EventParticipants(ctx context.Context, eventID int64) ([]EventParticipant, error) {
	var out []EventParticipant
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, // every participant, the ones a reach does not show included: this read decides a write
			"SELECT personne_id, mail FROM main.evenement_participant WHERE evenement_id=?", eventID)
		for _, row := range rows {
			out = append(out, EventParticipant{PersonID: intPtr(row, "personne_id"), Mail: rowString(row, "mail")})
		}
		return err
	})
	return out, err
}
