// Resolving the references of a mandate line and of `mandate topics` (ported from `trouver_canal`,
// `trouver_personne`, `trouver_groupe` and `trouver_sujet` of `assistant/services_regles.py`): read-only, in the
// order the reference resolves them, refusing an unknown or ambiguous reference with a GovernanceEntityError.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
)

// findGovernanceGroup resolves a group reference: id, else exact slug.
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

// MandateLineRefs are the references a matrix line names; nil (or empty) for none.
type MandateLineRefs struct {
	Channel *string
	Person  *string
	Group   *string
	Topic   *string
}

// MandateLineIDs are the resolved ids of a matrix line.
type MandateLineIDs struct {
	ChannelID *int64
	PersonID  *int64
	GroupID   *int64
	TopicID   *int64
}

// given is a reference that names something: present and not empty.
func given(ref *string) *string {
	if ref == nil || *ref == "" {
		return nil
	}
	return ref
}

// rowID is the id of a resolved row, nil when nothing was named.
func rowID(row map[string]any) *int64 {
	if row == nil {
		return nil
	}
	id := mustInt(row, "id")
	return &id
}

// ResolveMandateLine resolves the references of one line in the reference order: channel, person, group, topic.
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

// ResolveTopics resolves the topics of `mandate topics`, in the order given.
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
