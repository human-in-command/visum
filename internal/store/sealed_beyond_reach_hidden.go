// In a conversation a sealed person takes part in, or for a row naming them, a key with a reach finds only what
// it wrote since the seal (#914): their name and address are text in other rows, which the table cut cannot
// take out.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

const sealedSinceSQL = "WITH RECURSIVE merged(id, le) AS (SELECT id, datetime(scelle_le) FROM main.personne " +
	"WHERE scelle_le IS NOT NULL UNION SELECT p.id, merged.le FROM main.personne p " +
	"JOIN merged ON merged.id=p.fusionnee_dans_id) SELECT id, le FROM merged"

func sealedTableStatements() []string {
	cards := " FROM temp." + reachSealedTable + " s CROSS JOIN "
	anyAddress := " FROM (SELECT 1 FROM temp." + reachSealedAddressTable + " LIMIT 1) g CROSS JOIN "
	byAddress := " CROSS JOIN temp." + reachSealedAddressTable + " s ON s.adresse=lower(%s)"
	fill := "INSERT OR IGNORE INTO temp." + reachSealedMemberTable + " (canal_id, le) SELECT x.canal_id, s.le"
	received := "main.message_destinataire d ON %s CROSS JOIN main.message x ON x.id=d.message_id"
	// a conversation not created yet names its people in its reference
	pseudo := "WITH pc AS MATERIALIZED (SELECT c.id, c.ref_externe FROM (SELECT 1 FROM temp." + reachSealedTable +
		" LIMIT 1) g CROSS JOIN main.canal c WHERE c.ref_externe LIKE '" +
		core.NewChatRefPrefix + "%' OR c.ref_externe LIKE '" + core.NewGroupRefPrefix + "%') " +
		"INSERT OR IGNORE INTO temp." + reachSealedMemberTable + " (canal_id, le) SELECT c.id, s.le" + cards +
		"pc c ON c.ref_externe='" + core.NewChatRefPrefix + "'||s.id OR (c.ref_externe LIKE '" +
		core.NewGroupRefPrefix + "%' AND instr(','||substr(c.ref_externe," +
		"length('" + core.NewGroupRefPrefix + "')+1)||',', ','||s.id||',')>0)"
	return []string{
		"CREATE TEMP TABLE " + reachSealedTable + " (id INTEGER PRIMARY KEY, le TEXT)",
		"INSERT OR IGNORE INTO temp." + reachSealedTable + " (id, le) " + sealedSinceSQL,
		"CREATE TEMP TABLE " + reachSealedAddressTable + " (adresse TEXT, le TEXT)",
		"INSERT INTO temp." + reachSealedAddressTable + " (adresse, le) SELECT lower(i.valeur), s.le" + cards +
			"main.identite i ON i.personne_id=s.id WHERE i.type='mail'",
		"CREATE INDEX temp." + reachSealedAddressTable + "_a ON " + reachSealedAddressTable + " (adresse, le)",
		"CREATE TEMP TABLE " + reachSealedMemberTable + " (canal_id INTEGER, le TEXT, PRIMARY KEY (canal_id, le))",
		fill + cards + "main.canal_membre x ON x.personne_id=s.id",
		fill + anyAddress + "main.canal_membre x" + fmt.Sprintf(byAddress, "x.mail") + " WHERE x.mail IS NOT NULL",
		fill + cards + "main.message x ON x.auteur_personne_id=s.id",
		fill + anyAddress + "main.message x" + fmt.Sprintf(byAddress, "x.auteur_mail") +
			" WHERE x.auteur_mail IS NOT NULL",
		fill + cards + fmt.Sprintf(received, "d.personne_id=s.id"),
		fill + anyAddress + "main.message_destinataire d" + fmt.Sprintf(byAddress, "d.mail") +
			" CROSS JOIN main.message x ON x.id=d.message_id WHERE d.mail IS NOT NULL",
		pseudo,
	}
}

// CROSS JOIN keeps the order: table is read only when somebody is sealed.
func ifAnySealed(table string) string {
	return " FROM (SELECT 1 FROM temp." + reachSealedTable + " LIMIT 1) g CROSS JOIN main." + table + " f"
}

func own() string {
	return "COALESCE(f.client_key_id,0) IN (SELECT id FROM temp." + reachKeyTable + ")"
}

func inSealedConversation(channel string) string {
	return "EXISTS (SELECT 1 FROM temp." + reachSealedMemberTable + " x WHERE x.canal_id=" + channel +
		" AND NOT (" + own() + " AND datetime(f.cree_le)>x.le))"
}

func hiddenProposalsSQL() string {
	return "SELECT f.id" + ifAnySealed("proposition") + " WHERE " +
		inSealedConversation("COALESCE(f.canal_id,(SELECT canal_id FROM main.message WHERE id=f.message_id))")
}

func hiddenPreflightsSQL() string {
	named := "EXISTS (SELECT 1 FROM json_each(f.destinataires) j CROSS JOIN temp." + reachSealedTable +
		" s ON s.id=json_extract(j.value,'$.personne_id') WHERE NOT (" + own() + " AND datetime(f.cree_le)>s.le))"
	addressed := "(f.destinataires_mail IS NOT NULL AND EXISTS (SELECT 1 FROM temp." + reachSealedAddressTable +
		" a WHERE instr(lower(f.destinataires_mail),a.adresse)>0 AND NOT (" + own() +
		" AND datetime(f.cree_le)>a.le)))"
	return "SELECT f.id" + ifAnySealed("preflight") + " WHERE " + inSealedConversation("f.canal_id") +
		" OR " + named + " OR " + addressed
}
