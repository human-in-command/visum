// A card absorbed by a merge (#930) is in reach only by the rows that named it before; a key that reaches none is
// answered as for a missing card, and is not led from the absorbed name or address to the kept card.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

const reachMergedTable = "visum_reach_fusion"

// Reference the merge log stores, then the view the moved row must be in, as the cut views of reachPersonFill read.
var reachMergedSources = [][2]string{
	{"message.auteur_personne_id", "message"},
	{"message_destinataire.personne_id", "message_destinataire"},
	{"message_reaction.personne_id", "message_reaction"},
	{"canal_membre.personne_id", "canal_membre"},
	{"evenement_participant.personne_id", "evenement_participant"},
	{"evenement.organisateur_id", "evenement"},
}

// A merge log action holds ids, or objects with an id.
func movedRowsSQL(reference string) string {
	return "SELECT f.absorbe_id AS personne, CASE x.type WHEN 'object' THEN json_extract(x.value,'$.id') " +
		"ELSE x.value END AS ligne FROM main.fusion_personne f, " +
		"json_each(f.deplacements,'$.actions.\"" + reference + "\"') a, json_each(a.value) x"
}

func reachMergedFill() string {
	arms := make([]string, 0, len(reachMergedSources))
	for _, s := range reachMergedSources {
		arms = append(arms, "SELECT m.personne FROM ("+movedRowsSQL(s[0])+") m WHERE EXISTS (SELECT 1 FROM temp."+
			s[1]+" t WHERE t.id=m.ligne)")
	}
	return "INSERT OR IGNORE INTO temp." + reachPersonTable + " (id) " + strings.Join(arms, " UNION ")
}

// Aliases and addresses from a card out of reach stay hidden: they moved to the kept card, or the merge wrote
// its name there.
func reachMergedHiddenStatements() []string {
	unreached := " NOT IN " + reachPeople
	insert := "INSERT OR IGNORE INTO temp." + reachMergedTable + " (table_nom, id) "
	stmts := []string{"CREATE TEMP TABLE " + reachMergedTable +
		" (table_nom TEXT NOT NULL, id INTEGER NOT NULL, PRIMARY KEY (table_nom, id))"}
	for _, table := range []string{elementAlias, elementIdentity} {
		stmts = append(stmts, insert+"SELECT '"+table+"', m.ligne FROM ("+movedRowsSQL(table+".personne_id")+
			") m WHERE m.personne"+unreached)
	}
	// the kept card of a merge may have been merged again since
	return append(stmts, "WITH RECURSIVE chain(absorbe, garde) AS ("+
		"SELECT absorbe_id, garde_id FROM main.fusion_personne WHERE absorbe_id"+unreached+
		" UNION SELECT chain.absorbe, p.fusionnee_dans_id FROM chain JOIN main.personne p ON p.id=chain.garde "+
		"WHERE p.fusionnee_dans_id IS NOT NULL) "+
		insert+"SELECT '"+elementAlias+"', a.id FROM chain "+
		"JOIN main.fusion_personne f ON f.absorbe_id=chain.absorbe, "+
		"json_each(f.deplacements,'$.alias_ajoutes') x JOIN main.personne_alias a ON a.personne_id=chain.garde "+
		"AND (a.alias_normalise=json_extract(x.value,'$.alias_normalise') OR a.alias=json_extract(x.value,'$.alias'))")
}

func notFromUnreachedMerge(table string) string {
	return " AND t.id NOT IN (SELECT id FROM temp." + reachMergedTable + " WHERE table_nom='" + table + "')"
}

const personSpacesSQL = "SELECT COALESCE(r.espace_id, c.espace_id) AS espace FROM (" +
	"SELECT espace_id, compte_id FROM identite WHERE personne_id=?1 " +
	"UNION ALL SELECT espace_id, compte_id FROM canal WHERE id IN (" +
	"SELECT canal_id FROM canal_membre WHERE personne_id=?1 " +
	"UNION SELECT canal_id FROM message WHERE auteur_personne_id=?1 " +
	"UNION SELECT m.canal_id FROM message m JOIN message_destinataire d ON d.message_id=m.id WHERE d.personne_id=?1) " +
	"UNION ALL SELECT espace_id, compte_id FROM evenement WHERE organisateur_id=?1 OR id IN (" +
	"SELECT evenement_id FROM evenement_participant WHERE personne_id=?1)" +
	") r LEFT JOIN compte c ON c.id=r.compte_id"

// A call with a reach is not told: it would learn of a space it does not read.
func (d *DB) mergeCrossesSpacesOnConn(ctx context.Context, c *sql.Conn, keptID, absorbedID int64) (bool, error) {
	if d.reach != nil {
		return false, nil
	}
	var found int
	err := c.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM ("+personSpacesSQL+") a WHERE a.espace IS NOT NULL "+
		"AND a.espace NOT IN (SELECT espace FROM ("+strings.ReplaceAll(personSpacesSQL, "?1", "?2")+
		") WHERE espace IS NOT NULL))", absorbedID, keptID).Scan(&found)
	if err != nil {
		return false, fmt.Errorf("read the spaces of the merged cards: %w", err)
	}
	return found == 1, nil
}
