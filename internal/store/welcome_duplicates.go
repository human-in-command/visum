// The duplicate-person suggestion count of `welcome` (ported from
// `services_fusion.nombre_suggestions`): the pairs another pass suggests are the same
// person, dismissed pairs followed through the merges left out. Strictly read-only.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"

	"github.com/human-in-command/visum/internal/core"
)

// duplicateSuggestions counts the undecided duplicate-person suggestions
// (`services_fusion.nombre_suggestions`).
func duplicateSuggestions(ctx context.Context, c *sql.Conn) (int, error) {
	people, err := fusionPeople(ctx, c)
	if err != nil {
		return 0, err
	}
	alias := []core.FusionAlias{}
	aliasRows, err := rowMap(ctx, c, "SELECT personne_id, alias_normalise FROM personne_alias")
	if err != nil {
		return 0, err
	}
	for _, row := range aliasRows {
		alias = append(alias, core.FusionAlias{PersonID: mustInt(row, "personne_id"), Normalized: rowString(row, "alias_normalise")})
	}
	identities, err := fusionIdentities(ctx, c)
	if err != nil {
		return 0, err
	}
	memberRows, err := rowMap(ctx, c,
		"SELECT DISTINCT mail, ref_compte FROM canal_membre WHERE mail IS NOT NULL AND ref_compte IS NOT NULL AND parti_le IS NULL")
	if err != nil {
		return 0, err
	}
	members := make([]core.FusionMember, 0, len(memberRows))
	for _, row := range memberRows {
		members = append(members, core.FusionMember{Mail: rowString(row, "mail"), Ref: rowString(row, "ref_compte")})
	}
	distinctRows, err := rowMap(ctx, c, "SELECT personne_a_id, personne_b_id FROM personne_distincte")
	if err != nil {
		return 0, err
	}
	dismissed := make([][2]int64, 0, len(distinctRows))
	for _, row := range distinctRows {
		dismissed = append(dismissed, [2]int64{mustInt(row, "personne_a_id"), mustInt(row, "personne_b_id")})
	}
	fusionRows, err := rowMap(ctx, c, "SELECT id, fusionnee_dans_id AS dans FROM personne WHERE fusionnee_dans_id IS NOT NULL")
	if err != nil {
		return 0, err
	}
	fusions := map[int64]int64{}
	for _, row := range fusionRows {
		fusions[mustInt(row, "id")] = mustInt(row, "dans")
	}
	commons := core.FusionCommonMembers(members, identities)
	candidates := core.FusionCandidates(people, alias, identities, core.FusionFinalPairs(dismissed, fusions), commons)
	count := 0
	for _, candidate := range candidates {
		if len(core.FusionSuggestionReasons(candidate)) > 0 {
			count++
		}
	}
	return count, nil
}

func fusionPeople(ctx context.Context, c *sql.Conn) ([]core.FusionPerson, error) {
	rows, err := rowMap(ctx, c,
		"SELECT p.id, p.slug, p.nom, p.nature, p.est_titulaire FROM personne p WHERE p.archive_le IS NULL AND p.fusionnee_dans_id IS NULL")
	if err != nil {
		return nil, err
	}
	out := make([]core.FusionPerson, 0, len(rows))
	for _, row := range rows {
		out = append(out, core.FusionPerson{
			ID: mustInt(row, "id"), Slug: rowString(row, "slug"), Name: rowString(row, "nom"),
			Nature: rowString(row, "nature"), IsOwner: mustInt(row, "est_titulaire") != 0,
		})
	}
	return out, nil
}

func fusionIdentities(ctx context.Context, c *sql.Conn) ([]core.FusionIdentity, error) {
	rows, err := rowMap(ctx, c, "SELECT personne_id, type, valeur FROM identite WHERE valide_au IS NULL")
	if err != nil {
		return nil, err
	}
	out := make([]core.FusionIdentity, 0, len(rows))
	for _, row := range rows {
		out = append(out, core.FusionIdentity{
			PersonID: mustInt(row, "personne_id"), Type: rowString(row, "type"), Value: rowString(row, "valeur"),
		})
	}
	return out, nil
}
