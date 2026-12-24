// What the owner reads and sets of the origins (#930): the elements of a card with where each comes from, and the
// command that puts the ones of no known origin in a space, or declares them common to every agent.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// CardElement is one element of a card and what is known of its origin, nothing for an unknown one.
type CardElement struct {
	Table   string
	ID      int64
	Origins []string // "common", "space:<slug>", "key:<label>", "account:<slug>", "message"
}

// personElementsSQL reads the elements as (table, id) pairs, of one person, or of all of them for 0.
func personElementsSQL(personID int64) string {
	id := strconv.FormatInt(personID, 10)
	arm := func(table, where, of string) string {
		if personID != 0 {
			where += " AND " + of
		}
		return "SELECT '" + table + "' AS table_nom, id FROM main." + table + " WHERE " + where
	}
	own := "personne_id=" + id
	return strings.Join([]string{
		arm(elementFact, "1", own), arm(elementTrust, "1", own), arm(elementTopic, "1", own),
		arm(elementAlias, "1", own), arm(elementIdentity, "1", own),
		arm(elementNote, "objet_table='personne'", "objet_id="+id),
		arm(elementRelation, "1", "(de_personne_id="+id+" OR vers_personne_id="+id+")"),
		arm(elementCardTypes, "(categorie IS NOT NULL OR nature<>'humain')", "id="+id),
	}, " UNION ALL ")
}

// LimitedKeysExist says some key in service has a reach, so that origins matter.
func (d *DB) LimitedKeysExist(ctx context.Context) (bool, error) {
	return d.countsSome(ctx, "SELECT COUNT(*) FROM main.client_key WHERE revoked_at IS NULL AND id IN "+
		"(SELECT client_key_id FROM main.client_key_reach)")
}

// CardOrigins reads the elements of one card with where each comes from. For a call without a reach only.
func (d *DB) CardOrigins(ctx context.Context, personID int64) ([]CardElement, error) {
	out := []CardElement{}
	if d.reach != nil || personID == 0 {
		return out, nil
	}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		names := map[string]string{}
		for kind, query := range map[string]string{
			"space":   "SELECT id, slug AS name FROM espace",
			"key":     "SELECT id, label AS name FROM client_key",
			"account": "SELECT id, slug AS name FROM compte",
		} {
			rows, err := rowMap(ctx, c, query)
			if err != nil {
				return err
			}
			for _, row := range rows {
				names[kind+strconv.FormatInt(mustInt(row, "id"), 10)] = kind + ":" + rowString(row, "name")
			}
		}
		origins, err := elementOrigins(ctx, c, nil)
		if err != nil {
			return err
		}
		rows, err := rowMap(ctx, c, personElementsSQL(personID))
		if err != nil {
			return err
		}
		for _, row := range rows {
			element := CardElement{Table: rowString(row, "table_nom"), ID: mustInt(row, "id"), Origins: []string{}}
			for _, o := range origins[element.Table][element.ID] {
				word := originWord(o, names)
				if word != "" && !slices.Contains(element.Origins, word) {
					element.Origins = append(element.Origins, word)
				}
			}
			out = append(out, element)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read the origins of the card: %w", err)
	}
	return out, nil
}

func originWord(o core.ElementOrigin, names map[string]string) string {
	name := func(kind string, id int64) string { return names[kind+strconv.FormatInt(id, 10)] }
	switch {
	case o.Common:
		return "common"
	case o.PlacedSpace != 0:
		return name("space", o.PlacedSpace)
	case o.WriterKey != 0:
		return name("key", o.WriterKey)
	case o.Account != nil:
		return name("account", *o.Account)
	case o.Space != nil:
		return name("space", *o.Space)
	}
	return "message"
}

// PlaceElements gives an origin to every element of one person, or of all of them for 0, that has none: a space, or
// common to every agent for space 0. It answers how many it placed, and how many elements of any person are still of
// no known origin.
func (d *DB) PlaceElements(ctx context.Context, personID, spaceID int64) (placed, left int, err error) {
	column, value := "commun", int64(1)
	if spaceID != 0 {
		column, value = "espace_id", spaceID
	}
	err = d.tx(ctx, func(c *sql.Conn) error {
		origins, err := elementOrigins(ctx, c, nil)
		if err != nil {
			return err
		}
		rows, err := rowMap(ctx, c, personElementsSQL(personID))
		if err != nil {
			return err
		}
		for _, row := range rows {
			table, id := rowString(row, "table_nom"), mustInt(row, "id")
			if len(origins[table][id]) > 0 {
				continue
			}
			if _, err := c.ExecContext(ctx, "INSERT OR IGNORE INTO element_origine (table_nom, ligne_id, "+column+
				") VALUES (?,?,?)", table, id, value); err != nil {
				return err
			}
			placed++
		}
		left, err = unplacedOnConn(ctx, c)
		return err
	})
	if err != nil {
		return 0, 0, fmt.Errorf("place the elements: %w", err)
	}
	return placed, left, nil
}

// ClearPlaced takes back what the owner placed on one person, or on all of them for 0: the spaces and "common". What
// a key or a message gives stays. It answers how many elements it took an origin from, and how many of any person are
// of no known origin.
func (d *DB) ClearPlaced(ctx context.Context, personID int64) (cleared, left int, err error) {
	err = d.tx(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, personElementsSQL(personID))
		if err != nil {
			return err
		}
		for _, row := range rows {
			done, err := c.ExecContext(ctx, "DELETE FROM element_origine WHERE table_nom=? AND ligne_id=? AND "+
				"(commun=1 OR espace_id IS NOT NULL)", rowString(row, "table_nom"), mustInt(row, "id"))
			if err != nil {
				return err
			}
			if n, err := done.RowsAffected(); err != nil {
				return err
			} else if n > 0 {
				cleared++
			}
		}
		left, err = unplacedOnConn(ctx, c)
		return err
	})
	if err != nil {
		return 0, 0, fmt.Errorf("clear the placed elements: %w", err)
	}
	return cleared, left, nil
}

// unplacedOnConn counts the elements of any person that have no known origin.
func unplacedOnConn(ctx context.Context, c *sql.Conn) (int, error) {
	origins, err := elementOrigins(ctx, c, nil)
	if err != nil {
		return 0, err
	}
	rows, err := rowMap(ctx, c, personElementsSQL(0))
	if err != nil {
		return 0, err
	}
	left := 0
	for _, row := range rows {
		if len(origins[rowString(row, "table_nom")][mustInt(row, "id")]) == 0 {
			left++
		}
	}
	return left, nil
}
