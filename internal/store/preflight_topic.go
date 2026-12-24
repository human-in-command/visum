// The topic a pre-flight reads for a message answered: the one the send will obey, whatever was declared and whatever
// the key may name (#929).

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"

	"github.com/human-in-command/visum/internal/core"
)

// obeyedTopic is the topic of a message the send obeys, the one set on it explicitly; nil when there is none.
func obeyedTopic(msg *PreflightMessageRow) *int64 {
	if msg == nil || msg.TopicSource != "explicite" {
		return nil
	}
	return msg.TopicID
}

// HiddenMessageTopic is the topic a message is filed under when the key of the caller may not name it: its number and
// its perimeter, never its name. Nil without a reach, without such a topic and for a topic the key names.
func (d *DB) HiddenMessageTopic(ctx context.Context, msg *PreflightMessageRow) (*PreflightTopicRow, error) {
	id := obeyedTopic(msg)
	if d.reach == nil || id == nil {
		return nil, nil
	}
	var out *PreflightTopicRow
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT perimetre, "+d.reachTopicCondition("sujet")+" AS nomme FROM sujet WHERE id=?", *id)
		if err != nil || row == nil || mustInt(row, "nomme") != 0 {
			return err
		}
		out = &PreflightTopicRow{ID: *id, Perimeter: rowString(row, "perimetre")}
		return nil
	})
	return out, err
}

// announcedMode resolves the matrix for the pre-flight. An answer is read twice when the topic declared is not the
// one of the message: see core.AnnouncedMode. obeyed reports that the topic of the message decided.
func announcedMode(resolve func(topic *int64) core.SendMode, declared *int64,
	msg *PreflightMessageRow) (mode core.SendMode, obeyed bool) {
	id := obeyedTopic(msg)
	if id == nil {
		return resolve(declared), false
	}
	if declared != nil && *declared == *id {
		return resolve(id), true
	}
	mode, byDeclared := core.AnnouncedMode(resolve(id), resolve(declared))
	return mode, !byDeclared
}
