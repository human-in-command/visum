// Reading groups (ported from the read side of `assistant/services_groupe.py`): the groups
// and who is in them, and one group card with the mandates and rules that use it and its
// trace. Strictly read-only. The Python card reads its rules through the rule service
// (`services_rule.charger` + `noyau/rule.active`); the two conditions of an active rule are
// applied here as SQL, with `nowISO` injected.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"time"
)

// GroupMemberLine is one member of a group.
type GroupMemberLine struct {
	ID    int64   `json:"id"`
	Slug  string  `json:"slug"`
	Name  string  `json:"name"`
	Since *string `json:"since"`
}

// GroupUsageLine is one mode-matrix row about a group (`regle_mode` + its mandate).
type GroupUsageLine struct {
	Mandate *int64  `json:"mandate"`
	Title   *string `json:"title"`
	State   *string `json:"state"`
	Send    string  `json:"send"`
}

// GroupTraceLine is one membership change in the history journal.
type GroupTraceLine struct {
	At      *string `json:"at"`
	Person  *string `json:"person"`
	Removed bool    `json:"removed"`
	By      string  `json:"by"`
}

// GroupProfile is the card of a group (`group show`). Rules holds the ids of the active
// rules targeting the group; Trace is present only when the journal has lines.
type GroupProfile struct {
	ID       int64             `json:"id"`
	Slug     string            `json:"slug"`
	Name     string            `json:"name"`
	Members  []GroupMemberLine `json:"members"`
	Mandates []GroupUsageLine  `json:"mandates"`
	Rules    []int64           `json:"rules"`
	Trace    []GroupTraceLine  `json:"trace,omitempty"`
}

// GroupListLine is one group of the listing, with the names of its members.
type GroupListLine struct {
	ID      int64    `json:"id"`
	Slug    string   `json:"slug"`
	Name    string   `json:"name"`
	Members []string `json:"members"`
}

// GroupListResult is the answer of `group list`.
type GroupListResult struct {
	Groups []GroupListLine `json:"groups"`
}

// groupMembersOnConn reads the current members of a group, by name then id.
func groupMembersOnConn(ctx context.Context, c *sql.Conn, groupID int64, loc *time.Location) ([]GroupMemberLine, error) {
	rows, err := rowMap(ctx, c,
		"SELECT gm.valide_du, pe.id, pe.slug, pe.nom FROM groupe_membre gm JOIN personne pe ON pe.id=gm.personne_id "+
			"WHERE gm.groupe_id=? AND gm.valide_au IS NULL ORDER BY pe.nom, pe.id", groupID)
	if err != nil {
		return nil, err
	}
	members := []GroupMemberLine{}
	for _, row := range rows {
		members = append(members, GroupMemberLine{
			ID: mustInt(row, "id"), Slug: rowString(row, "slug"), Name: rowString(row, "nom"),
			Since: localPtr(rowString(row, "valide_du"), loc),
		})
	}
	return members, nil
}

// ResolveGroupOnConn reads a group by numeric id or by slug
// (`services_regles.trouver_groupe`).
func ResolveGroupOnConn(ctx context.Context, c *sql.Conn, ref string) (map[string]any, error) {
	if isDigits(ref) {
		id := mustParseDigits(ref)
		row, err := oneRow(ctx, c, "SELECT * FROM groupe WHERE id=?", id)
		if err == nil && row != nil {
			return row, nil
		}
		if err != nil {
			return nil, err
		}
	}
	row, err := oneRow(ctx, c, "SELECT * FROM groupe WHERE slug=?", ref)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, fmt.Errorf("%w: %s", ErrGroupNotFound, ref)
	}
	return row, nil
}

func mustParseDigits(ref string) int64 {
	id, _ := strconv.ParseInt(ref, 10, 64)
	return id
}

// GroupList is `group list` (groupe cmd_lister).
func (d *DB) GroupList(ctx context.Context, loc *time.Location) (GroupListResult, error) {
	result := GroupListResult{Groups: []GroupListLine{}}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, "SELECT * FROM groupe ORDER BY nom, id")
		if err != nil {
			return err
		}
		for _, row := range rows {
			members, err := groupMembersOnConn(ctx, c, mustInt(row, "id"), loc)
			if err != nil {
				return err
			}
			names := []string{}
			for _, member := range members {
				names = append(names, member.Name)
			}
			result.Groups = append(result.Groups, GroupListLine{
				ID: mustInt(row, "id"), Slug: rowString(row, "slug"), Name: rowString(row, "nom"), Members: names,
			})
		}
		return nil
	})
	if err != nil {
		return GroupListResult{}, err
	}
	return result, nil
}

// groupUsageRowsOnConn reads the mode-matrix rows about a group (`services_groupe.usages`): the
// system ones, those of active mandates, and of proposed ones, of every key.
func groupUsageRowsOnConn(ctx context.Context, c *sql.Conn, groupID int64, nowISO string) ([]map[string]any, error) {
	return rowMap(ctx, c,
		"SELECT r.mandat_id, m.titre, m.etat, r.envoi, m.client_key_id AS mandat_client_key_id "+
			"FROM regle_mode r LEFT JOIN mandat m ON m.id=r.mandat_id "+
			"WHERE r.groupe_id=? AND (r.mandat_id IS NULL OR (m.etat IN ('actif','propose') AND (m.expire_le IS NULL OR m.expire_le>?))) ORDER BY r.id",
		groupID, nowISO)
}

func groupUsageLines(rows []map[string]any) []GroupUsageLine {
	usages := []GroupUsageLine{}
	for _, row := range rows {
		usages = append(usages, GroupUsageLine{
			Mandate: intPtr(row, "mandat_id"), Title: textPtr(row, "titre"),
			State: textPtr(row, "etat"), Send: rowString(row, "envoi"),
		})
	}
	return usages
}

// groupContextUsages is every use of a group, which decides the approval, and the ones the caller sees, which a
// refusal names.
func (d *DB) groupContextUsages(rows []map[string]any) (all, shown []GroupUsageLine) {
	return groupUsageLines(rows), groupUsageLines(d.seenGroupUsages(rows))
}

// groupCardOnConn reads the card of a group (`services_groupe._fiche`): its members, the mandates
// and the rules that use it, by the injected now.
func (d *DB) groupCardOnConn(ctx context.Context, c *sql.Conn, group map[string]any, nowISO string,
	loc *time.Location) (GroupProfile, error) {
	gid := mustInt(group, "id")
	profile := GroupProfile{
		ID: gid, Slug: rowString(group, "slug"), Name: rowString(group, "nom"),
		Members: []GroupMemberLine{}, Mandates: []GroupUsageLine{}, Rules: []int64{},
	}
	members, err := groupMembersOnConn(ctx, c, gid, loc)
	if err != nil {
		return GroupProfile{}, err
	}
	profile.Members = members
	usageRows, err := groupUsageRowsOnConn(ctx, c, gid, nowISO)
	if err != nil {
		return GroupProfile{}, err
	}
	profile.Mandates = groupUsageLines(d.seenGroupUsages(usageRows))
	ruleRows, err := rowMap(ctx, c,
		"SELECT DISTINCT r.id FROM rule r JOIN rule_target t ON t.rule_id=r.id "+
			"WHERE t.groupe_id=? AND r.retiree_le IS NULL AND (r.fin_le IS NULL OR r.fin_le>?) ORDER BY r.id",
		gid, nowISO)
	if err != nil {
		return GroupProfile{}, err
	}
	for _, row := range ruleRows {
		profile.Rules = append(profile.Rules, mustInt(row, "id"))
	}
	return profile, nil
}

// GroupShow is `group show` (groupe cmd_voir). nowISO is the injected « now » that decides
// which mandates and rules still count.
func (d *DB) GroupShow(ctx context.Context, ref string, nowISO string, loc *time.Location) (GroupProfile, error) {
	var profile GroupProfile
	err := d.readConn(ctx, func(c *sql.Conn) error {
		group, err := ResolveGroupOnConn(ctx, c, ref)
		if err != nil {
			return err
		}
		profile, err = d.groupCardOnConn(ctx, c, group, nowISO, loc)
		if err != nil {
			return err
		}
		traceRows, err := rowMap(ctx, c,
			"SELECT h.le, pe.nom AS personne, CASE WHEN h.apres IS NULL THEN 1 ELSE 0 END AS retire, h.par "+
				"FROM historique h JOIN groupe_membre gm ON gm.id=h.ligne_id JOIN personne pe ON pe.id=gm.personne_id "+
				"WHERE h.table_nom='groupe_membre' AND h.champ='membre' AND gm.groupe_id=? ORDER BY h.id", profile.ID)
		if err != nil {
			return err
		}
		for _, row := range traceRows {
			profile.Trace = append(profile.Trace, GroupTraceLine{
				At: localPtr(rowString(row, "le"), loc), Person: textPtr(row, "personne"),
				Removed: mustInt(row, "retire") != 0, By: rowString(row, "par"),
			})
		}
		return nil
	})
	if err != nil {
		return GroupProfile{}, err
	}
	return profile, nil
}
