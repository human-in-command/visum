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

// No origin means an unknown one.
type CardElement struct {
	Table   string
	ID      int64
	Origins []string // "common", "space:<slug>", "key:<label>", "account:<slug>", "message"
}

// A personID of 0 reads the elements of everybody.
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

func (d *DB) LimitedKeysExist(ctx context.Context) (bool, error) {
	return d.countsSome(ctx, "SELECT COUNT(*) FROM main.client_key WHERE revoked_at IS NULL AND id IN "+
		"(SELECT client_key_id FROM main.client_key_reach)")
}

// For a call without a reach only.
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

// Where the owner had placed the Elsewhere ones: "common", or a space slug.
type Placing struct {
	Placed, Left, Elsewhere int
	Where                   []string
}

// A personID of 0 is everybody, space 0 is common to every agent; an element already placed is left where it is.
func (d *DB) PlaceElements(ctx context.Context, personID, spaceID int64) (Placing, error) {
	column, value := "commun", int64(1)
	if spaceID != 0 {
		column, value = "espace_id", spaceID
	}
	out := Placing{Where: []string{}}
	err := d.tx(ctx, func(c *sql.Conn) error {
		origins, err := elementOrigins(ctx, c, nil)
		if err != nil {
			return err
		}
		recorded, err := recordedOrigins(ctx, c)
		if err != nil {
			return err
		}
		spaces, err := spaceSlugsOnConn(ctx, c)
		if err != nil {
			return err
		}
		rows, err := rowMap(ctx, c, personElementsSQL(personID))
		if err != nil {
			return err
		}
		for _, row := range rows {
			table, id := rowString(row, "table_nom"), mustInt(row, "id")
			if where := placedElsewhere(recorded[table][id], spaceID, spaces); where != "" {
				out.Elsewhere++
				if !slices.Contains(out.Where, where) {
					out.Where = append(out.Where, where)
				}
			}
			if len(origins[table][id]) > 0 {
				continue
			}
			if _, err := c.ExecContext(ctx, "INSERT OR IGNORE INTO element_origine (table_nom, ligne_id, "+column+
				") VALUES (?,?,?)", table, id, value); err != nil {
				return err
			}
			out.Placed++
		}
		slices.Sort(out.Where)
		out.Left, err = unplacedOnConn(ctx, c, personID)
		return err
	})
	if err != nil {
		return Placing{}, fmt.Errorf("place the elements: %w", err)
	}
	return out, nil
}

func spaceSlugsOnConn(ctx context.Context, c *sql.Conn) (map[int64]string, error) {
	rows, err := rowMap(ctx, c, "SELECT id, slug FROM espace")
	if err != nil {
		return nil, err
	}
	out := map[int64]string{}
	for _, row := range rows {
		out[mustInt(row, "id")] = rowString(row, "slug")
	}
	return out, nil
}

// "" when the owner had not placed it elsewhere than asked. Space 0 is common.
func placedElsewhere(origins []core.ElementOrigin, spaceID int64, spaces map[int64]string) string {
	for _, o := range origins {
		switch {
		case o.Common && spaceID != 0:
			return "common"
		case o.PlacedSpace != 0 && o.PlacedSpace != spaceID:
			return spaces[o.PlacedSpace]
		}
	}
	return ""
}

// Takes back only what the owner placed (spaces, "common"): what a key or a message gives stays.
// A personID of 0 is everybody.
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
		left, err = unplacedOnConn(ctx, c, personID)
		return err
	})
	if err != nil {
		return 0, 0, fmt.Errorf("clear the placed elements: %w", err)
	}
	return cleared, left, nil
}

// A personID of 0 counts everybody.
func unplacedOnConn(ctx context.Context, c *sql.Conn, personID int64) (int, error) {
	origins, err := elementOrigins(ctx, c, nil)
	if err != nil {
		return 0, err
	}
	rows, err := rowMap(ctx, c, personElementsSQL(personID))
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
