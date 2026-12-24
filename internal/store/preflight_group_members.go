//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"slices"
	"strconv"
	"strings"
)

// Unknown have no contact record. Hidden counts the members out of the key's reach: they receive
// the reply too, and their names are not read. The owner is in none of these.
type PreflightGroupMembers struct {
	People  []PreflightPersonRow
	Unknown []string
	Hidden  int
}

func (d *DB) PreflightGroupMembersOf(ctx context.Context, channelID int64) (PreflightGroupMembers, error) {
	var out PreflightGroupMembers
	err := d.readConn(ctx, func(c *sql.Conn) error {
		owners, err := ownerIDsOnConn(ctx, c)
		if err != nil {
			return err
		}
		ownerMails, err := ownerAddressesInDBOnConn(ctx, c)
		if err != nil {
			return err
		}
		rows, err := rowMap(ctx, c,
			"SELECT * FROM personne WHERE est_titulaire=0 AND id IN "+
				"(SELECT personne_id FROM canal_membre WHERE canal_id=? AND parti_le IS NULL AND personne_id IS NOT NULL) "+
				"ORDER BY id", channelID)
		if err != nil {
			return err
		}
		shownPeople := map[int64]bool{}
		for _, row := range rows {
			out.People = append(out.People, *personRowFromMap(row))
			shownPeople[mustInt(row, "id")] = true
		}
		visible, err := rowMap(ctx, c,
			"SELECT id, personne_id, mail, nom FROM canal_membre WHERE canal_id=? AND parti_le IS NULL ORDER BY id", channelID)
		if err != nil {
			return err
		}
		members := groupMemberReader{owners: owners, ownerMails: ownerMails, people: shownPeople}
		var shown map[string]bool
		out.Unknown, shown = members.unknown(visible)
		if d.reach == nil {
			return nil
		}
		all, err := rowMap(ctx, c,
			"SELECT id, personne_id, mail, nom FROM main.canal_membre WHERE canal_id=? AND parti_le IS NULL", channelID)
		if err != nil {
			return err
		}
		out.Hidden = members.hidden(all, shown)
		return nil
	})
	return out, err
}

type groupMemberReader struct {
	owners     []int64
	ownerMails map[string]bool
	people     map[int64]bool
}

func (g groupMemberReader) unknown(rows []map[string]any) ([]string, map[string]bool) {
	var names []string
	shown := map[string]bool{}
	for _, row := range rows {
		key, owner := groupMemberKey(row, g.owners, g.ownerMails)
		pid, known := mapInt(row, "personne_id")
		if owner || (known && !g.people[pid]) {
			continue
		}
		shown[key] = true
		if !known {
			names = append(names, unknownMemberName(row))
		}
	}
	return names, shown
}

func (g groupMemberReader) hidden(rows []map[string]any, shown map[string]bool) int {
	count := 0
	for _, row := range rows {
		if key, owner := groupMemberKey(row, g.owners, g.ownerMails); !owner && !shown[key] {
			count++
		}
	}
	return count
}

// The owner is known by their person record or, without one, by an address of theirs.
func groupMemberKey(row map[string]any, owners []int64, ownerMails map[string]bool) (string, bool) {
	if pid, known := mapInt(row, "personne_id"); known {
		return "p" + strconv.FormatInt(pid, 10), slices.Contains(owners, pid)
	}
	id := strconv.FormatInt(mustInt(row, "id"), 10)
	mail := rowString(row, "mail")
	return "r" + id, mail != "" && ownerMails[strings.ToLower(mail)]
}

func unknownMemberName(row map[string]any) string {
	if name := rowString(row, "nom"); name != "" {
		return name
	}
	if mail := rowString(row, "mail"); mail != "" {
		return mail
	}
	return "#" + strconv.FormatInt(mustInt(row, "id"), 10)
}
