package store

import (
	"context"
	"database/sql"
	"strconv"

	"github.com/human-in-command/visum/internal/core"
)

func (d *DB) BriefTopicRow(ctx context.Context, ref string) (map[string]any, bool, error) {
	var row map[string]any
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		if isDigits(ref) {
			id, perr := strconv.ParseInt(ref, 10, 64)
			if perr != nil {
				return nil //nolint:nilerr // a number too large for an id names no topic
			}
			row, err = oneRow(ctx, c, "SELECT * FROM sujet WHERE id=? AND "+d.reachTopicCondition("sujet"), id)
			return err
		}
		row, err = oneRow(ctx, c, "SELECT * FROM sujet WHERE slug=? AND "+d.reachTopicCondition("sujet"), ref)
		return err
	})
	return row, row != nil, err
}

func (d *DB) BriefMessageRow(ctx context.Context, id int64) (map[string]any, bool, error) {
	var row map[string]any
	found := false
	err := d.readConn(ctx, func(c *sql.Conn) error {
		r, rerr := oneRow(ctx, c, readableMessageByIDSQL(), id)
		if rerr != nil {
			return rerr
		}
		row, found = r, r != nil
		return nil
	})
	return row, found, err
}

// nil when there is none.
func (d *DB) BriefCanalOf(ctx context.Context, id int64) (map[string]any, error) {
	var row map[string]any
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var rerr error
		row, rerr = oneRow(ctx, c, "SELECT * FROM canal WHERE id=?", id)
		return rerr
	})
	return row, err
}

func (d *DB) BriefChannelsAll(ctx context.Context) ([]map[string]any, error) {
	var rows []map[string]any
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var rerr error
		rows, rerr = rowMap(ctx, c, "SELECT * FROM canal")
		return rerr
	})
	return rows, err
}

func (d *DB) BriefInterlocuteurs(ctx context.Context, canal map[string]any,
	message map[string]any) ([]int64, error) {
	var authorID *int64
	if message != nil {
		authorID = intPtr(message, "auteur_personne_id")
	}
	var contacts []core.SendInterlocutor
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		contacts, err = governanceInterlocutors(ctx, c, canal, authorID)
		return err
	})
	if err != nil {
		return nil, err
	}
	ids := []int64{}
	for _, contact := range contacts {
		if contact.PersonID != nil {
			ids = append(ids, *contact.PersonID)
		}
	}
	return ids, nil
}

// 0 when absent.
func BriefRowInt(row map[string]any, key string) int64 { return mustInt(row, key) }

func BriefRowInt64Ptr(row map[string]any, key string) *int64 { return intPtr(row, key) }

func BriefRowString(row map[string]any, key string) string { return rowString(row, key) }

func BriefRowTextPtr(row map[string]any, key string) *string { return textPtr(row, key) }
