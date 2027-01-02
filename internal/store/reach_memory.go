// A key's reach cuts people (kept: in a conversation or meeting in reach, the owner, absorbed cards) and cases for
// every command: whatever resolves a person finds nobody else. Styles are cut only for memory commands (#799);
// what is known of a person in reach is cut element by element, by origin (reach_elements.go, #930).

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

const (
	reachPersonTable = "visum_reach_personne"
	reachPeople      = "(SELECT id FROM temp." + reachPersonTable + ")"
	reachCaseTable   = "visum_reach_dossier"
)

const reachGroups = "(SELECT groupe_id FROM main.groupe_membre WHERE valide_au IS NULL AND personne_id IN " + reachPeople +
	" AND personne_id NOT IN (SELECT id FROM main.personne WHERE est_titulaire=1))"

type reachView struct{ table, where string }

var reachPeopleViews = []reachView{
	{"personne", "+t.id IN " + reachPeople},
	{"personne_alias", "+t.personne_id IN " + reachPeople + notFromUnreachedMerge(elementAlias)},
	{"identite", "+t.personne_id IN " + reachPeople + notFromUnreachedMerge(elementIdentity)},
	{"dossier", "+t.id IN (SELECT id FROM temp." + reachCaseTable + ")"},
}

var reachMemoryViews = []reachView{
	// a style written for a person, group, topic or conversation out of reach is left out: without its target, it would read
	// as a style for everyone
	{"style_titulaire", "(t.personne_id IS NULL OR +t.personne_id IN " + reachPeople + ") AND (t.canal_id IS NULL OR " +
		"+t.canal_id IN " + reachChannels + ") AND (t.groupe_id IS NULL OR +t.groupe_id IN " + reachGroups +
		") AND (t.sujet_id IS NULL OR +t.sujet_id IN " + reachOwnTopics + ")"},
}

// Runs once the cut views are in place: the people in reach are read from them.
func reachPersonFillStatements() []string {
	anyChannel := " FROM (SELECT 1 FROM temp." + reachChannelTable + " LIMIT 1) g CROSS JOIN "
	return []string{
		"INSERT INTO temp." + reachPersonTable + " (id) " +
			"SELECT id FROM main.personne WHERE est_titulaire=1 " +
			"UNION SELECT t.personne_id FROM temp." + reachChannelTable +
			" c CROSS JOIN main.canal_membre t ON t.canal_id=c.id " +
			"WHERE t.personne_id IS NOT NULL AND " + participantUnsealed("t.personne_id") + " AND " +
			addressUnsealed("t.mail") + " " +
			"UNION SELECT t.organisateur_id FROM temp." + reachEventTable +
			" e CROSS JOIN main.evenement t ON t.id=e.id WHERE t.organisateur_id IS NOT NULL " +
			"UNION SELECT t.personne_id FROM (SELECT 1 FROM temp." + reachEventTable +
			" LIMIT 1) g CROSS JOIN main.evenement_participant t WHERE t.personne_id IS NOT NULL AND " +
			"+t.evenement_id IN " + reachEvents + " AND " + participantUnsealed("t.personne_id") + " AND " +
			addressUnsealed("t.mail"),
		"INSERT OR IGNORE INTO temp." + reachPersonTable + " (id) SELECT p.id" + anyChannel + "main.personne p " +
			"WHERE +p.id NOT IN " + reachPeople + " AND " + participantUnsealed("p.id") + " AND EXISTS (" +
			"SELECT 1 FROM main.message m WHERE m.auteur_personne_id=p.id AND +m.canal_id IN " + reachChannels +
			" AND " + authorUnsealed("m") + ")",
		"INSERT OR IGNORE INTO temp." + reachPersonTable + " (id) SELECT t.personne_id" + anyChannel +
			"main.message_destinataire t WHERE t.personne_id IS NOT NULL AND +t.personne_id NOT IN " + reachPeople +
			" AND " + participantUnsealed("t.personne_id") + " AND " + addressUnsealed("t.mail") + " AND " +
			messageInReach("t.message_id"),
		"INSERT OR IGNORE INTO temp." + reachPersonTable + " (id) SELECT t.personne_id" + anyChannel +
			"main.message_reaction t WHERE t.personne_id IS NOT NULL AND +t.personne_id NOT IN " + reachPeople +
			" AND " + participantUnsealed("t.personne_id") + " AND " + messageInReach("t.message_id"),
	}
}

// reachSealedDrop takes the sealed persons out of the people in reach, with the cards merged into them: a key with a
// reach is answered for them as for a person that does not exist, by every command.
const reachSealedDrop = "DELETE FROM temp." + reachPersonTable + " WHERE id IN (" +
	"WITH RECURSIVE merged(id) AS (" + sealedPersonIDsSQL +
	" UNION SELECT p.id FROM main.personne p JOIN merged ON merged.id=p.fusionnee_dans_id) SELECT id FROM merged)"

// reachCaseFill fills the table of the cases in reach: the ones that hold a message of a conversation in reach. A case
// with no such message is not shown, even when it names a person in reach, nor one about sealed persons alone.
var reachCaseFill = "INSERT INTO temp." + reachCaseTable + " (id) " +
	"SELECT DISTINCT m.dossier_id FROM main.message m WHERE m.dossier_id IS NOT NULL AND +m.canal_id IN " +
	reachChannels + " AND ((" + channelUnsealed("m.canal_id") + " AND " + authorUnsealed("m") + ") OR " +
	"EXISTS (SELECT 1 FROM main.dossier_personne dp JOIN main.personne p ON p.id=dp.personne_id " +
	"WHERE dp.dossier_id=m.dossier_id AND p.est_titulaire=0 AND " + participantUnsealed("p.id") + "))"

// Runs after the fills: a sealed conversation still counts for the cases it shares with other people.
const reachSealedChannelDrop = "DELETE FROM temp." + reachChannelTable + " WHERE id IN (SELECT id FROM temp." +
	reachSealedChannelTable + ")"

// The conversation cut must already be in place on the connection.
func reachPeopleStatements() []string {
	stmts := append([]string{"CREATE TEMP TABLE " + reachPersonTable + " (id INTEGER PRIMARY KEY)"},
		reachPersonFillStatements()...)
	stmts = append(stmts, reachMergedFill())
	stmts = append(stmts, reachMergedHiddenStatements()...)
	stmts = append(stmts, reachSealedDrop,
		"CREATE TEMP TABLE "+reachCaseTable+" (id INTEGER PRIMARY KEY)", reachCaseFill)
	for _, v := range reachPeopleViews {
		stmts = append(stmts, v.create())
	}
	return append(stmts, reachSealedChannelDrop)
}

// Runs once the people are cut.
func reachMemoryStatements() []string {
	stmts := []string{}
	for _, v := range reachMemoryViews {
		stmts = append(stmts, v.create())
	}
	return stmts
}

// The TEMP view shadows the table, so it reads `main` explicitly.
func (v reachView) create() string {
	if v.table == "canal" {
		return "CREATE TEMP VIEW canal AS " + shownChannels + " WHERE " + v.where
	}
	return "CREATE TEMP VIEW " + v.table + " AS SELECT t.* FROM main." + v.table + " AS t WHERE " + v.where
}

func installedReachViews(memory bool) []reachView {
	views := append(append(append([]reachView(nil), reachViews...), reachPeopleViews...), reachRuleViews()...)
	views = append(views, reachElementViews()...)
	if memory {
		views = append(views, reachMemoryViews...)
	}
	return views
}

func reachStatements(r *core.Reach, memory bool) []string {
	stmts := append(append(reachInstallStatements(r), reachPeopleStatements()...), reachRuleStatements()...)
	stmts = append(stmts, reachElementStatements()...)
	if memory {
		stmts = append(stmts, reachMemoryStatements()...)
	}
	return stmts
}

// All the spaces without a reach.
func (d *DB) ReachSpaceSlugs(ctx context.Context) (map[string]bool, error) {
	out := map[string]bool{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		return eachRow(ctx, c, "SELECT slug FROM espace", func(scan scanFunc) error {
			var slug string
			if err := scan(&slug); err != nil {
				return err
			}
			out[slug] = true
			return nil
		})
	})
	if err != nil {
		return nil, fmt.Errorf("read the spaces in reach: %w", err)
	}
	return out, nil
}
