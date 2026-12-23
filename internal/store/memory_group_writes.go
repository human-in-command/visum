// The group writes (ported from `cmd_ajouter` and `cmd_membre` of `assistant/services_groupe.py`):
// creating a group with its first members, and putting people in or taking them out of a group.
// The pure rules live in internal/core (memory_groups_writes.go); this file holds the SQL. Every
// membership change leaves its line in the history journal.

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

// ErrGroupSlugTaken refuses a new group whose slug is already there (`cmd_ajouter`).
var ErrGroupSlugTaken = errors.New("the group slug is already taken")

// GroupAddInput is one `group add`: the compressed name, its slug (normalized by the caller), the
// resolved people (already refused by the caller when one is not there) and the clock.
type GroupAddInput struct {
	Name      string
	Slug      string
	PeopleIDs []int64
	By        string
	Now       string
	Loc       *time.Location
}

// GroupAdd creates a group (`cmd_ajouter`): the group traced, its members joined, and the card of
// the group as it answers.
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

// GroupContext is what `group member` reads before it gates: the group, its current members
// (person id to membership line id) and the mode-matrix lines that use it.
type GroupContext struct {
	ID      int64
	Name    string
	Members map[int64]int64
	Usages  []GroupUsageLine
	// Shown is the part of Usages a refusal names to the caller (groupContextUsages).
	Shown []GroupUsageLine
}

// GroupContext reads a group and what a membership change would touch (`cmd_membre` before its
// transaction): the current member lines and the usages that decide the approval.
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

// GroupMemberInput is one `group member`: the group reference, the resolved people, whether they
// are taken out, the approval id (0 for none) and the clock.
type GroupMemberInput struct {
	GroupRef  string
	PeopleIDs []int64
	Remove    bool
	ParoleID  int64
	By        string
	Now       string
	Loc       *time.Location
}

// GroupMemberResult is what `group member` answers: the card of the group and whether a membership
// really changed.
type GroupMemberResult struct {
	Profile GroupProfile
	Changed bool
}

// GroupMember puts people in a group or takes them out (`cmd_membre`): a membership that already
// matches the intent changes nothing; each real change closes or joins a membership line and
// journals it. The card answers, without the trace `group show` adds.
func (d *DB) GroupMember(ctx context.Context, in GroupMemberInput) (GroupMemberResult, error) {
	var out GroupMemberResult
	err := d.tx(ctx, func(c *sql.Conn) error {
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

// groupLinksOnConn reads the current membership links of a group: person id to link id.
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

// groupMembershipOnConn applies one membership change: the line is closed and journaled when the
// person leaves, joined and journaled when they arrive.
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

// groupMemberAddOnConn joins one person to a group (`_ajouter_membre`): the current membership
// line and its history.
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
