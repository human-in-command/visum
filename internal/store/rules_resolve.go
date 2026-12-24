//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
)

func findGovernanceGroup(ctx context.Context, c *sql.Conn, ref *string) (map[string]any, error) {
	if ref == nil {
		return nil, nil
	}
	text := *ref
	if id, err := strconv.ParseInt(text, 10, 64); err == nil && isDigits(text) {
		row, err := oneRow(ctx, c, "SELECT * FROM groupe WHERE id=?", id)
		if err != nil {
			return nil, err
		}
		if row != nil {
			return row, nil
		}
	}
	rows, err := rowMap(ctx, c, "SELECT * FROM groupe WHERE slug=?", text)
	if err != nil {
		return nil, err
	}
	candidates := make([]governanceEntity, 0, len(rows))
	for _, row := range rows {
		candidates = append(candidates, governanceEntity{ID: mustInt(row, "id"),
			Name: entityName(row, "nom", "titre", "slug", "libelle")})
	}
	picked, err := uniqueGovernanceEntity("group", candidates, text)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if mustInt(row, "id") == picked.ID {
			return row, nil
		}
	}
	return nil, fmt.Errorf("%w: group %q not found", ErrGovernanceEntityNotFound, text)
}

// A nil or empty reference names nothing.
type MandateLineRefs struct {
	Channel *string
	Person  *string
	Group   *string
	Topic   *string
}

type MandateLineIDs struct {
	ChannelID *int64
	PersonID  *int64
	GroupID   *int64
	TopicID   *int64
}

func given(ref *string) *string {
	if ref == nil || *ref == "" {
		return nil
	}
	return ref
}

func rowID(row map[string]any) *int64 {
	if row == nil {
		return nil
	}
	id := mustInt(row, "id")
	return &id
}

// In the reference order: channel, person, group, topic.
func (d *DB) ResolveMandateLine(ctx context.Context, refs MandateLineRefs) (MandateLineIDs, error) {
	var ids MandateLineIDs
	err := d.readConn(ctx, func(c *sql.Conn) error {
		channel, err := findGovernanceChannel(ctx, c, given(refs.Channel))
		if err != nil {
			return err
		}
		person, err := findGovernancePerson(ctx, c, given(refs.Person))
		if err != nil {
			return err
		}
		group, err := findGovernanceGroup(ctx, c, given(refs.Group))
		if err != nil {
			return err
		}
		topic, err := findGovernanceTopic(ctx, c, given(refs.Topic))
		if err != nil {
			return err
		}
		ids = MandateLineIDs{ChannelID: rowID(channel), PersonID: rowID(person), GroupID: rowID(group),
			TopicID: rowID(topic)}
		return nil
	})
	return ids, err
}

func (d *DB) ResolveTopics(ctx context.Context, refs []string) ([]int64, error) {
	ids := make([]int64, 0, len(refs))
	err := d.readConn(ctx, func(c *sql.Conn) error {
		for i := range refs {
			topic, err := findGovernanceTopic(ctx, c, &refs[i])
			if err != nil {
				return err
			}
			ids = append(ids, mustInt(topic, "id"))
		}
		return nil
	})
	return ids, err
}
