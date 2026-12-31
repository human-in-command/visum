// The topic a pre-flight reads for a message answered: the one the send will obey, whatever was declared and whatever
// the key may name (#929).

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"

	"github.com/human-in-command/visum/internal/core"
)

// Only a topic set explicitly on the message is obeyed; nil without one.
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

func (d *DB) UnconfirmedTopic(ctx context.Context, msg *PreflightMessageRow) (*core.UnconfirmedTopic, error) {
	if msg == nil || msg.TopicID == nil || obeyedTopic(msg) != nil {
		return nil, nil
	}
	var out *core.UnconfirmedTopic
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT slug, libelle, perimetre, "+d.reachTopicCondition("sujet")+
			" AS nomme FROM sujet WHERE id=?", *msg.TopicID)
		if err != nil || row == nil {
			return err
		}
		out = &core.UnconfirmedTopic{ID: *msg.TopicID, Perimeter: rowString(row, "perimetre")}
		if mustInt(row, "nomme") != 0 {
			out.Slug, out.Label = rowString(row, "slug"), rowString(row, "libelle")
		}
		return nil
	})
	return out, err
}

func (d *DB) ReservedTopics(ctx context.Context, preflightID int64, messageID *int64) ([]core.PreflightTopic, error) {
	var out []core.PreflightTopic
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, guardTopicReserveSQL, preflightID, messageID, preflightID)
		if err != nil {
			return err
		}
		for _, row := range rows {
			topic := core.PreflightTopic{Label: rowString(row, "libelle"), Perimeter: rowString(row, "perimetre")}
			if !core.IsReservedTopicScope(topic.Perimeter) {
				continue
			}
			if d.reach != nil {
				named, err := oneRow(ctx, c, "SELECT id FROM sujet WHERE id=?"+d.namedTopic(), mustInt(row, "id"))
				if err != nil {
					return err
				}
				if named == nil {
					topic.Label = ""
				}
			}
			out = append(out, topic)
		}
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
