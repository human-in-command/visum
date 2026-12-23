// Who a reply to a message of a group chat goes to, read for `preflight open --message` (#895). Strictly read-only.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"slices"
	"strconv"
	"strings"
)

// PreflightGroupMembers is who a reply to a group chat reaches. People are the members with a contact record, the
// owner excluded, in the order of their records. Unknown are the members with no contact record, the owner excluded,
// each named by its name, else its address, else its number. Hidden counts the members the reach of the key does not
// show: they receive the reply too, and their names are not read.
type PreflightGroupMembers struct {
	People  []PreflightPersonRow
	Unknown []string
	Hidden  int
}

// PreflightGroupMembersOf reads the current members of a group chat (#895).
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

// groupMemberReader sorts the membership rows of a group: who the owner is, and the people already listed.
type groupMemberReader struct {
	owners     []int64
	ownerMails map[string]bool
	people     map[int64]bool
}

// unknown names the members of the rows with no contact record, the owner excluded, and answers the key of every
// member the answer shows, listed or named.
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

// hidden counts the members of the rows the answer does not show, the owner excluded.
func (g groupMemberReader) hidden(rows []map[string]any, shown map[string]bool) int {
	count := 0
	for _, row := range rows {
		if key, owner := groupMemberKey(row, g.owners, g.ownerMails); !owner && !shown[key] {
			count++
		}
	}
	return count
}

// groupMemberKey names a current membership row by its person, else by the row; owner reports whether the member is
// the owner, by their person record or, without one, by an address of theirs.
func groupMemberKey(row map[string]any, owners []int64, ownerMails map[string]bool) (string, bool) {
	if pid, known := mapInt(row, "personne_id"); known {
		return "p" + strconv.FormatInt(pid, 10), slices.Contains(owners, pid)
	}
	id := strconv.FormatInt(mustInt(row, "id"), 10)
	mail := rowString(row, "mail")
	return "r" + id, mail != "" && ownerMails[strings.ToLower(mail)]
}

// unknownMemberName names a member with no contact record: its name, else its address, else its number.
func unknownMemberName(row map[string]any) string {
	if name := rowString(row, "nom"); name != "" {
		return name
	}
	if mail := rowString(row, "mail"); mail != "" {
		return mail
	}
	return "#" + strconv.FormatInt(mustInt(row, "id"), 10)
}
