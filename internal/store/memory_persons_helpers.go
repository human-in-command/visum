//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func newPersonProfile(person map[string]any) PersonProfile {
	return PersonProfile{
		ID: mustInt(person, "id"), Slug: rowString(person, "slug"), Name: personNameOf(person),
		Nature: rowString(person, "nature"), Category: textPtr(person, "categorie"),
		IsOwner:  mustInt(person, "est_titulaire") != 0,
		Archived: textPtr(person, "archive_le") != nil,
		Aliases:  []string{}, Identities: []IdentityCardLine{}, CurrentFacts: []FactLine{},
		Relations: []RelationLine{}, Topics: []PersonTopicLine{}, Notes: []PersonNoteLine{},
		FactHistory: []FactLine{}, TrustHistory: []TrustLine{},
	}
}

func fillMergedInto(ctx context.Context, c *sql.Conn, person map[string]any, profile *PersonProfile) error {
	target, ok := mapInt(person, "fusionnee_dans_id")
	if !ok || target == 0 {
		return nil
	}
	brief, err := oneRow(ctx, c, "SELECT id, slug, nom FROM personne WHERE id=?", target)
	if err != nil {
		return err
	}
	if brief != nil {
		profile.MergedInto = &PersonBrief{ID: mustInt(brief, "id"), Slug: rowString(brief, "slug"), Name: personNameOf(brief)}
	}
	return nil
}

func (d *DB) fillAliases(ctx context.Context, c *sql.Conn, profile *PersonProfile) error {
	aliasRows, err := rowMap(ctx, c, "SELECT alias FROM personne_alias WHERE personne_id=? AND "+
		d.shownElement(elementAlias, "id")+" ORDER BY id", profile.ID)
	if err != nil {
		return err
	}
	for _, row := range aliasRows {
		profile.Aliases = append(profile.Aliases, rowString(row, "alias"))
	}
	return nil
}

func (d *DB) fillIdentities(ctx context.Context, c *sql.Conn, profile *PersonProfile) error {
	identityRows, err := rowMap(ctx, c,
		"SELECT i.id, i.systeme, i.type, i.valeur, c.slug AS compte FROM identite i "+
			"LEFT JOIN compte c ON c.id=i.compte_id WHERE i.personne_id=? AND i.valide_au IS NULL AND "+
			d.shownElement(elementIdentity, "i.id")+" ORDER BY i.id", profile.ID)
	if err != nil {
		return err
	}
	for _, row := range identityRows {
		profile.Identities = append(profile.Identities, IdentityCardLine{
			ID: mustInt(row, "id"), System: rowString(row, "systeme"), Account: textPtr(row, "compte"),
			Type: rowString(row, "type"), Value: rowString(row, "valeur"),
		})
	}
	return nil
}

func fillFacts(ctx context.Context, c *sql.Conn, profile *PersonProfile, loc *time.Location) error {
	factRows, err := rowMap(ctx, c, "SELECT * FROM fait_personne WHERE personne_id=? ORDER BY attribut, id", profile.ID)
	if err != nil {
		return err
	}
	for _, row := range factRows {
		line, err := factLine(ctx, c, row, loc)
		if err != nil {
			return err
		}
		if textPtr(row, "valide_au") == nil {
			profile.CurrentFacts = append(profile.CurrentFacts, line)
		} else {
			profile.FactHistory = append(profile.FactHistory, line)
		}
	}
	return nil
}

func fillTrust(ctx context.Context, c *sql.Conn, profile *PersonProfile, loc *time.Location) error {
	confRows, err := rowMap(ctx, c, "SELECT * FROM confiance WHERE personne_id=? ORDER BY id", profile.ID)
	if err != nil {
		return err
	}
	for _, row := range confRows {
		line, err := trustLine(ctx, c, row, loc)
		if err != nil {
			return err
		}
		if textPtr(row, "valide_au") == nil {
			current := line
			profile.Trust = &current
		} else {
			profile.TrustHistory = append(profile.TrustHistory, line)
		}
	}
	return nil
}

func (d *DB) fillTopics(ctx context.Context, c *sql.Conn, profile *PersonProfile) error {
	topicRows, err := rowMap(ctx, c,
		"SELECT s.slug, s.libelle, ps.role FROM personne_sujet ps JOIN sujet s ON s.id=ps.sujet_id "+
			"WHERE ps.personne_id=? AND ps.valide_au IS NULL AND "+d.reachTopicListed("s")+" ORDER BY s.slug", profile.ID)
	if err != nil {
		return err
	}
	for _, row := range topicRows {
		profile.Topics = append(profile.Topics, PersonTopicLine{
			Slug: rowString(row, "slug"), Caption: rowString(row, "libelle"), Role: textPtr(row, "role"),
		})
	}
	return nil
}

func fillNotes(ctx context.Context, c *sql.Conn, profile *PersonProfile, loc *time.Location) error {
	noteRows, err := rowMap(ctx, c,
		"SELECT * FROM note WHERE objet_table='personne' AND objet_id=? AND valide_au IS NULL AND "+
			unsealedNoteCondition("note")+" ORDER BY id", profile.ID)
	if err != nil {
		return err
	}
	for _, row := range noteRows {
		approval, err := approvalLabel(ctx, c, mustInt(row, "parole_id"))
		if err != nil {
			return err
		}
		profile.Notes = append(profile.Notes, PersonNoteLine{
			ID: mustInt(row, "id"), Text: rowString(row, "texte"), Author: rowString(row, "auteur"),
			Source: textPtr(row, "source"), Approval: approval,
			From: localPtr(rowString(row, "valide_du"), loc),
		})
	}
	return nil
}

func fillSealAndLastInteraction(ctx context.Context, c *sql.Conn, person map[string]any, profile *PersonProfile, loc *time.Location) error {
	if core.IsPersonSealed(rowString(person, "scelle_le")) {
		profile.Seal = core.SealStateName(mustInt(person, "scelle_ecriture") != 0)
		return nil
	}
	last, err := oneRow(ctx, c, "SELECT "+personLastInteractionExpr("?", "")+" AS le", profile.ID, profile.ID, profile.ID)
	if err != nil {
		return err
	}
	if last != nil {
		profile.LastInteraction = localPtr(rowString(last, "le"), loc)
	}
	return nil
}

func rowsByPersonID(rows []map[string]any) map[int64][]map[string]any {
	byPerson := map[int64][]map[string]any{}
	for _, row := range rows {
		if pid, ok := mapInt(row, "personne_id"); ok {
			byPerson[pid] = append(byPerson[pid], row)
		}
	}
	return byPerson
}

func addTrustMarkers(ctx context.Context, c *sql.Conn, out map[int64]map[string]string, marks string, ids []int64) error {
	confRows, err := rowMap(ctx, c,
		fmt.Sprintf("SELECT id, personne_id, niveau, valide_au, remplace_id FROM confiance WHERE personne_id IN (%s) ORDER BY id DESC", marks), int64Args(ids)...)
	if err != nil {
		return err
	}
	for pid, rows := range rowsByPersonID(confRows) {
		current := currentVersionRow(rows)
		if current == nil {
			continue
		}
		if marker, ok := versionMarkerFor(current, rows, func(row map[string]any) string {
			return core.TrustLevelEnglish(rowString(row, "niveau"))
		}); ok {
			out[pid] = map[string]string{"trust": marker}
		}
	}
	return nil
}

func factVersionRows(ctx context.Context, c *sql.Conn, marks string, ids []int64, attributes []string) ([]map[string]any, error) {
	args := int64Args(ids)
	if attributes == nil {
		return rowMap(ctx, c,
			fmt.Sprintf("SELECT id, personne_id, attribut, valeur, valide_au, remplace_id FROM fait_personne WHERE personne_id IN (%s) ORDER BY id DESC", marks), args...)
	}
	if len(attributes) == 0 {
		return nil, nil
	}
	inArgs := append(append([]any{}, args...), stringArgs(attributes)...)
	return rowMap(ctx, c,
		fmt.Sprintf("SELECT id, personne_id, attribut, valeur, valide_au, remplace_id FROM fait_personne WHERE personne_id IN (%s) AND attribut IN (%s) ORDER BY id DESC",
			marks, placeHolders(len(attributes))), inArgs...)
}

func addFactMarkers(out map[int64]map[string]string, factRows []map[string]any) {
	for pid, rows := range rowsByPersonID(factRows) {
		byID := versionRowsByID(rows, func(row map[string]any) string { return rowString(row, "valeur") })
		for attr, current := range currentRowsByAttribute(rows) {
			chain := core.ReplaceChain(mustInt(current, "id"), byID)
			if marker, ok := core.VersionMarker(chain, core.MaxVersionValue); ok && mustInt(current, "remplace_id") != 0 {
				if out[pid] == nil {
					out[pid] = map[string]string{}
				}
				out[pid][core.FactAttributeEnglish(attr)] = marker
			}
		}
	}
}

func currentRowsByAttribute(rows []map[string]any) map[string]map[string]any {
	current := map[string]map[string]any{}
	for _, row := range rows {
		attr := rowString(row, "attribut")
		if textPtr(row, "valide_au") == nil {
			if _, seen := current[attr]; !seen {
				current[attr] = row
			}
		}
	}
	return current
}
