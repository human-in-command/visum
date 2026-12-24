// Which proposals and pre-flights a key with a reach does not find (#914 reviews). In a conversation a sealed person
// takes part in, or for a row that names them by card or address, the key finds only what it wrote itself since the
// seal: their name and address are stored as text in the other rows, which the cut of the tables cannot take out.
// Everything starts from the sealed persons and their conversations: with nobody sealed no row is read.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// sealedSinceSQL selects the sealed persons and the cards merged into them, each with the instant of the seal.
const sealedSinceSQL = "WITH RECURSIVE merged(id, le) AS (SELECT id, datetime(scelle_le) FROM main.personne " +
	"WHERE scelle_le IS NOT NULL UNION SELECT p.id, merged.le FROM main.personne p " +
	"JOIN merged ON merged.id=p.fusionnee_dans_id) SELECT id, le FROM merged"

// sealedTableStatements fill the tables of the sealed cards, of their addresses, and of the conversations they take
// part in, each with the instant of the seal. Pure.
func sealedTableStatements() []string {
	cards := " FROM temp." + reachSealedTable + " s CROSS JOIN "
	addresses := " FROM temp." + reachSealedAddressTable + " s CROSS JOIN "
	fill := "INSERT OR IGNORE INTO temp." + reachSealedMemberTable + " (canal_id, le) SELECT x.canal_id, s.le"
	received := "main.message_destinataire d ON %s CROSS JOIN main.message x ON x.id=d.message_id"
	// a conversation not created yet names its people in its reference
	pseudo := "INSERT OR IGNORE INTO temp." + reachSealedMemberTable + " (canal_id, le) SELECT c.id, s.le" + cards +
		"main.canal c ON c.ref_externe='" + core.NewChatRefPrefix + "'||s.id OR (c.ref_externe LIKE '" +
		core.NewGroupRefPrefix + "%' AND instr(','||substr(c.ref_externe," +
		"length('" + core.NewGroupRefPrefix + "')+1)||',', ','||s.id||',')>0)"
	return []string{
		"CREATE TEMP TABLE " + reachSealedTable + " (id INTEGER PRIMARY KEY, le TEXT)",
		"INSERT OR IGNORE INTO temp." + reachSealedTable + " (id, le) " + sealedSinceSQL,
		"CREATE TEMP TABLE " + reachSealedAddressTable + " (adresse TEXT, le TEXT)",
		"INSERT INTO temp." + reachSealedAddressTable + " (adresse, le) SELECT lower(i.valeur), s.le" + cards +
			"main.identite i ON i.personne_id=s.id WHERE i.type='mail'",
		"CREATE TEMP TABLE " + reachSealedMemberTable + " (canal_id INTEGER, le TEXT, PRIMARY KEY (canal_id, le))",
		fill + cards + "main.canal_membre x ON x.personne_id=s.id",
		fill + addresses + "main.canal_membre x ON lower(x.mail)=s.adresse",
		fill + cards + "main.message x ON x.auteur_personne_id=s.id",
		fill + addresses + "main.message x ON lower(x.auteur_mail)=s.adresse",
		fill + cards + fmt.Sprintf(received, "d.personne_id=s.id"),
		fill + addresses + fmt.Sprintf(received, "lower(d.mail)=s.adresse"),
		pseudo,
	}
}

// ifAnySealed is the FROM of a statement that reads table only when somebody is sealed: CROSS JOIN keeps the order.
func ifAnySealed(table string) string {
	return " FROM (SELECT 1 FROM temp." + reachSealedTable + " LIMIT 1) g CROSS JOIN main." + table + " f"
}

// own is true for a row f the calling key wrote.
func own() string {
	return "COALESCE(f.client_key_id,0) IN (SELECT id FROM temp." + reachKeyTable + ")"
}

// inSealedConversation is true for a row f of a conversation a sealed person takes part in, unless the calling key
// wrote it since their seal.
func inSealedConversation(channel string) string {
	return "EXISTS (SELECT 1 FROM temp." + reachSealedMemberTable + " x WHERE x.canal_id=" + channel +
		" AND NOT (" + own() + " AND datetime(f.cree_le)>x.le))"
}

// hiddenProposalsSQL selects the proposals a key with a reach does not find.
func hiddenProposalsSQL() string {
	return "SELECT f.id" + ifAnySealed("proposition") + " WHERE " +
		inSealedConversation("COALESCE(f.canal_id,(SELECT canal_id FROM main.message WHERE id=f.message_id))")
}

// hiddenPreflightsSQL selects the pre-flights a key with a reach does not find: besides, those that name a sealed
// person by card or by address.
func hiddenPreflightsSQL() string {
	named := "EXISTS (SELECT 1 FROM json_each(f.destinataires) j CROSS JOIN temp." + reachSealedTable +
		" s ON s.id=json_extract(j.value,'$.personne_id') WHERE NOT (" + own() + " AND datetime(f.cree_le)>s.le))"
	addressed := "(f.destinataires_mail IS NOT NULL AND EXISTS (SELECT 1 FROM temp." + reachSealedAddressTable +
		" a WHERE instr(lower(f.destinataires_mail),a.adresse)>0 AND NOT (" + own() +
		" AND datetime(f.cree_le)>a.le)))"
	return "SELECT f.id" + ifAnySealed("preflight") + " WHERE " + inSealedConversation("f.canal_id") +
		" OR " + named + " OR " + addressed
}
