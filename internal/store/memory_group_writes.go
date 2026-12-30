//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

var ErrGroupSlugTaken = errors.New("the group slug is already taken")

// The caller normalizes the slug and refuses a person who is not there.
type GroupAddInput struct {
	Name      string
	Slug      string
	PeopleIDs []int64
	By        string
	Now       string
	Loc       *time.Location
}

func (d *DB) GroupAdd(ctx context.Context, in GroupAddInput) (GroupProfile, error) {
	var out GroupProfile
	err := d.tx(ctx, func(c *sql.Conn) error {
		existant, err := oneRow(ctx, c, "SELECT id FROM groupe WHERE slug=?", in.Slug)
		if err != nil {
			return err
		}
		if existant != nil {
			return fmt.Errorf("%w: %s", ErrGroupSlugTaken, in.Slug)
		}
		gid, err := d.insertTracedOnConn(ctx, c, "groupe", in.By, 0, true,
			Field{Name: "slug", Value: in.Slug}, Field{Name: "nom", Value: in.Name})
		if err != nil {
			return err
		}
		for _, personID := range in.PeopleIDs {
			if err := d.groupMemberAddOnConn(ctx, c, gid, personID, 0, in.By, in.Now); err != nil {
				return err
			}
		}
		group, err := oneRow(ctx, c, "SELECT * FROM groupe WHERE id=?", gid)
		if err != nil {
			return err
		}
		out, err = d.groupCardOnConn(ctx, c, group, in.Now, in.Loc)
		return err
	})
	return out, err
}

// Members maps a person id to its membership line id.
type GroupContext struct {
	ID      int64
	Name    string
	Members map[int64]int64
	Usages  []GroupUsageLine
	// Shown is the part of Usages a refusal names to the caller (groupContextUsages).
	Shown []GroupUsageLine
}

func (d *DB) GroupContext(ctx context.Context, ref, nowISO string) (GroupContext, error) {
	var out GroupContext
	err := d.readConn(ctx, func(c *sql.Conn) error {
		group, err := ResolveGroupOnConn(ctx, c, ref)
		if err != nil {
			return err
		}
		out = GroupContext{ID: mustInt(group, "id"), Name: rowString(group, "nom"),
			Members: map[int64]int64{}, Usages: []GroupUsageLine{}}
		rows, err := rowMap(ctx, c, "SELECT id, personne_id FROM groupe_membre WHERE groupe_id=? AND valide_au IS NULL",
			out.ID)
		if err != nil {
			return err
		}
		for _, row := range rows {
			out.Members[mustInt(row, "personne_id")] = mustInt(row, "id")
		}
		usageRows, err := groupUsageRowsOnConn(ctx, c, out.ID, nowISO)
		if err != nil {
			return err
		}
		out.Usages, out.Shown = d.groupContextUsages(usageRows)
		return nil
	})
	return out, err
}

// An approval id of 0 is none.
type GroupMemberInput struct {
	GroupRef  string
	PeopleIDs []int64
	Remove    bool
	ParoleID  int64
	By        string
	Now       string
	Loc       *time.Location
}

type GroupMemberResult struct {
	Profile GroupProfile
	Changed bool
}

func (d *DB) GroupMember(ctx context.Context, in GroupMemberInput) (GroupMemberResult, error) {
	var out GroupMemberResult
	err := d.txKeeping(ctx, in.ParoleID, func(c *sql.Conn) error {
		group, err := ResolveGroupOnConn(ctx, c, in.GroupRef)
		if err != nil {
			return err
		}
		gid := mustInt(group, "id")
		links, err := groupLinksOnConn(ctx, c, gid)
		if err != nil {
			return err
		}
		members := make(map[int64]bool, len(links))
		for personID := range links {
			members[personID] = true
		}
		changes := core.GroupChanges(members, in.PeopleIDs, in.Remove)
		for _, personID := range changes {
			if err := d.groupMembershipOnConn(ctx, c, gid, links, personID, in.Remove,
				in.ParoleID, in.By, in.Now); err != nil {
				return err
			}
		}
		profile, err := d.groupCardOnConn(ctx, c, group, in.Now, in.Loc)
		if err != nil {
			return err
		}
		out = GroupMemberResult{Profile: profile, Changed: len(changes) > 0}
		return nil
	})
	return out, err
}

// Person id to membership link id.
func groupLinksOnConn(ctx context.Context, c *sql.Conn, groupID int64) (map[int64]int64, error) {
	rows, err := rowMap(ctx, c,
		"SELECT id, personne_id FROM groupe_membre WHERE groupe_id=? AND valide_au IS NULL", groupID)
	if err != nil {
		return nil, err
	}
	links := map[int64]int64{}
	for _, row := range rows {
		links[mustInt(row, "personne_id")] = mustInt(row, "id")
	}
	return links, nil
}

func (d *DB) groupMembershipOnConn(ctx context.Context, c *sql.Conn, groupID int64, links map[int64]int64,
	personID int64, remove bool, paroleID int64, by, now string) error {
	if !remove {
		return d.groupMemberAddOnConn(ctx, c, groupID, personID, paroleID, by, now)
	}
	lienID := links[personID]
	if err := d.CloseVersionOnConn(ctx, c, "groupe_membre", lienID, now); err != nil {
		return err
	}
	return d.historizeOnConn(ctx, c, "groupe_membre", lienID, "membre", personID, nil, by, paroleID)
}

func (d *DB) groupMemberAddOnConn(ctx context.Context, c *sql.Conn, groupID, personID, paroleID int64, by, now string) error {
	lienID, err := d.insertTracedOnConn(ctx, c, "groupe_membre", by, paroleID, false,
		Field{Name: "groupe_id", Value: groupID},
		Field{Name: "personne_id", Value: personID},
		Field{Name: "parole_id", Value: nullInt64(paroleID)},
		Field{Name: "valide_du", Value: now})
	if err != nil {
		return err
	}
	return d.historizeOnConn(ctx, c, "groupe_membre", lienID, "membre", nil, personID, by, paroleID)
}
