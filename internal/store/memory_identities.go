//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type IdentityPersonBrief struct {
	ID   int64  `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

type IdentityLine struct {
	ID        int64               `json:"id"`
	Person    IdentityPersonBrief `json:"person"`
	System    string              `json:"system"`
	Account   *string             `json:"account"`
	Type      string              `json:"type"`
	Value     string              `json:"value"`
	Since     *string             `json:"since_local"`
	ByName    bool                `json:"by_name"`
	Confirmed bool                `json:"confirmed"`
}

type IdentitiesResult struct {
	Identities []IdentityLine `json:"identities"`
	Total      int            `json:"total"`
	ToConfirm  int            `json:"to_confirm"`
	Note       *string        `json:"note,omitempty"`
}

const byNameNote = "some identifiers were linked by name alone: `visum person identities --by-name` lists them, " +
	"then `visum person identity-confirm` keeps those that are right and `visum person identity-unlink` removes the others"

func byNameIdentities(ctx context.Context, c *sql.Conn) (map[int64]bool, map[int64]bool, error) {
	journalRows, err := rowMap(ctx, c,
		"SELECT ligne_id, apres, le FROM historique WHERE table_nom='personne' AND champ=?", core.IdentityAttachedField)
	if err != nil {
		return nil, nil, err
	}
	journal := []core.IdentityJournalRow{}
	for _, row := range journalRows {
		journal = append(journal, core.IdentityJournalRow{
			LineID: mustInt(row, "ligne_id"), After: rowString(row, "apres"), At: rowString(row, "le"),
		})
	}
	identityRows, err := rowMap(ctx, c, "SELECT id, personne_id, type, cree_le FROM identite WHERE valide_au IS NULL")
	if err != nil {
		return nil, nil, err
	}
	identities := []core.IdentityLinkRow{}
	for _, row := range identityRows {
		identities = append(identities, core.IdentityLinkRow{
			ID: mustInt(row, "id"), PersonID: mustInt(row, "personne_id"), Type: rowString(row, "type"),
			CreatedAt: rowString(row, "cree_le"),
		})
	}
	mergeRows, err := rowMap(ctx, c, "SELECT id, fusionnee_dans_id FROM personne WHERE fusionnee_dans_id IS NOT NULL")
	if err != nil {
		return nil, nil, err
	}
	merges := map[int64]int64{}
	for _, row := range mergeRows {
		if target, ok := mapInt(row, "fusionnee_dans_id"); ok {
			merges[mustInt(row, "id")] = target
		}
	}
	linked := core.IdentitiesLinkedByName(journal, identities, merges)
	decisionRows, err := rowMap(ctx, c,
		"SELECT ligne_id, apres FROM historique WHERE table_nom='identite' AND champ=? ORDER BY id", core.IdentityDecisionField)
	if err != nil {
		return nil, nil, err
	}
	decisions := map[int64]string{}
	for _, row := range decisionRows {
		decisions[mustInt(row, "ligne_id")] = rowString(row, "apres")
	}
	confirmed := map[int64]bool{}
	for id := range linked {
		confirmed[id] = decisions[id] == core.IdentityConfirmed
	}
	return linked, confirmed, nil
}

func (d *DB) personIdentitiesWaitingOnConn(ctx context.Context, c *sql.Conn, linked map[int64]bool, confirmed map[int64]bool) (int, error) {
	shown, err := rowMap(ctx, c, "SELECT id FROM identite WHERE valide_au IS NULL AND "+d.shownElement(elementIdentity, "id"))
	if err != nil {
		return 0, err
	}
	waiting := 0
	for _, row := range shown {
		id := mustInt(row, "id")
		if _, byName := linked[id]; byName && !confirmed[id] {
			waiting++
		}
	}
	return waiting, nil
}

func (d *DB) personIdentitiesRowsOnConn(ctx context.Context, c *sql.Conn, hasPerson bool, personID int64) ([]map[string]any, error) {
	query := "SELECT i.id, i.systeme, i.type, i.valeur, i.cree_le, c.slug AS compte, p.id AS pid, p.slug, p.nom " +
		"FROM identite i JOIN personne p ON p.id=i.personne_id LEFT JOIN compte c ON c.id=i.compte_id WHERE i.valide_au IS NULL AND " + d.shownElement(elementIdentity, "i.id")
	args := []any{}
	if hasPerson {
		query += " AND i.personne_id=?"
		args = append(args, personID)
	}
	return rowMap(ctx, c, query+" ORDER BY p.nom, i.id", args...)
}

func (d *DB) PersonIdentities(ctx context.Context, personRef string, byNameOnly bool, loc *time.Location) (IdentitiesResult, error) {
	var personID int64
	hasPerson := false
	if personRef != "" {
		person, _, err := d.resolvePerson(ctx, personRef)
		if err != nil {
			return IdentitiesResult{}, err
		}
		personID = mustInt(person, "id")
		hasPerson = true
	}
	result := IdentitiesResult{Identities: []IdentityLine{}}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		linked, confirmed, err := byNameIdentities(ctx, c)
		if err != nil {
			return err
		}
		waiting, err := d.personIdentitiesWaitingOnConn(ctx, c, linked, confirmed)
		if err != nil {
			return err
		}
		rows, err := d.personIdentitiesRowsOnConn(ctx, c, hasPerson, personID)
		if err != nil {
			return err
		}
		sealed, err := sealedAmong(ctx, c)
		if err != nil {
			return err
		}
		for _, row := range rows {
			id := mustInt(row, "id")
			since := rowString(row, "cree_le")
			if sealed[mustInt(row, "pid")] {
				since = "" // it dates their first message
			}
			isConfirmed := confirmed[id]
			_, isByName := linked[id]
			if byNameOnly && (!isByName || isConfirmed) {
				continue
			}
			result.Identities = append(result.Identities, IdentityLine{
				ID: id,
				Person: IdentityPersonBrief{
					ID: mustInt(row, "pid"), Slug: rowString(row, "slug"), Name: rowString(row, "nom"),
				},
				System: rowString(row, "systeme"), Account: textPtr(row, "compte"),
				Type: rowString(row, "type"), Value: rowString(row, "valeur"),
				Since: localPtr(since, loc), ByName: isByName, Confirmed: isConfirmed,
			})
		}
		result.ToConfirm = waiting
		if waiting > 0 {
			note := byNameNote
			result.Note = &note
		}
		return nil
	})
	if err != nil {
		return IdentitiesResult{}, err
	}
	result.Total = len(result.Identities)
	return result, nil
}
