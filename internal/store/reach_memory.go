// The people and the owner's memory under a client key's reach, on top of the conversation cut of reach_views.go. The
// people in reach are the ones who appear in a conversation or a meeting in reach (author, recipient, member, reaction,
// participant, organiser), the owner, and the people the owner merged into one of them. They are read once per call from
// the cut views, then the tables that name a person by row are shadowed the same way as the conversation tables, for
// every command: whatever resolves a person finds nobody else, and the cases are cut the same way. The styles are cut
// only for the commands over that memory (the memory entries of the command table, #799). What is known of a person in
// reach is cut element by element, by its origin (reach_elements.go, #930).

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

// reachView is one table a reach shadows, with the condition that keeps a row of `t`.
type reachView struct{ table, where string }

// reachPeopleViews are the tables that name a person, and the cases, shadowed besides reachViews for every command.
var reachPeopleViews = []reachView{
	{"personne", "+t.id IN " + reachPeople},
	{"personne_alias", "+t.personne_id IN " + reachPeople},
	{"identite", "+t.personne_id IN " + reachPeople},
	{"dossier", "+t.id IN (SELECT id FROM temp." + reachCaseTable + ")"},
}

// reachMemoryViews are the tables shadowed besides those for a command over the owner's memory.
var reachMemoryViews = []reachView{
	// a style written for a person or a conversation out of reach is left out: shown without its target, it would read
	// as a style for everyone
	{"style_titulaire", "(t.personne_id IS NULL OR +t.personne_id IN " + reachPeople + ") AND (t.canal_id IS NULL OR " +
		"+t.canal_id IN " + reachChannels + ")"},
}

// reachPersonFill fills the table of the people in reach from the cut views, which are in place when it runs.
const reachPersonFill = "INSERT INTO temp." + reachPersonTable + " (id) " +
	"SELECT auteur_personne_id FROM temp.message WHERE auteur_personne_id IS NOT NULL " +
	"UNION SELECT personne_id FROM temp.message_destinataire WHERE personne_id IS NOT NULL " +
	"UNION SELECT personne_id FROM temp.message_reaction WHERE personne_id IS NOT NULL " +
	"UNION SELECT personne_id FROM temp.canal_membre WHERE personne_id IS NOT NULL " +
	"UNION SELECT personne_id FROM temp.evenement_participant WHERE personne_id IS NOT NULL " +
	"UNION SELECT organisateur_id FROM temp.evenement WHERE organisateur_id IS NOT NULL " +
	"UNION SELECT id FROM main.personne WHERE est_titulaire=1"

// reachMergedFill adds the people merged into a person in reach, through every merge: their card says where they went.
const reachMergedFill = "INSERT OR IGNORE INTO temp." + reachPersonTable + " (id) " +
	"WITH RECURSIVE merged(id) AS (" +
	"SELECT p.id FROM main.personne p WHERE p.fusionnee_dans_id IN " + reachPeople +
	" UNION SELECT p.id FROM main.personne p JOIN merged ON merged.id=p.fusionnee_dans_id) SELECT id FROM merged"

// reachSealedDrop takes the sealed persons out of the people in reach, with the cards merged into them: a key with a
// reach is answered for them as for a person that does not exist, by every command.
const reachSealedDrop = "DELETE FROM temp." + reachPersonTable + " WHERE id IN (" +
	"WITH RECURSIVE merged(id) AS (" + sealedPersonIDsSQL +
	" UNION SELECT p.id FROM main.personne p JOIN merged ON merged.id=p.fusionnee_dans_id) SELECT id FROM merged)"

// reachCaseFill fills the table of the cases in reach: the ones that hold a message of a conversation in reach. A case
// with no such message is not shown, even when it names a person in reach.
const reachCaseFill = "INSERT INTO temp." + reachCaseTable + " (id) " +
	"SELECT DISTINCT dossier_id FROM temp.message WHERE dossier_id IS NOT NULL"

// reachPeopleStatements cut the people and the cases on a connection whose conversation cut is in place. Pure.
func reachPeopleStatements() []string {
	stmts := []string{"CREATE TEMP TABLE " + reachPersonTable + " (id INTEGER PRIMARY KEY)", reachPersonFill,
		reachMergedFill, reachSealedDrop,
		"CREATE TEMP TABLE " + reachCaseTable + " (id INTEGER PRIMARY KEY)", reachCaseFill}
	for _, v := range reachPeopleViews {
		stmts = append(stmts, v.create())
	}
	return stmts
}

// reachMemoryStatements cut the rest of the owner's memory, once the people are cut. Pure.
func reachMemoryStatements() []string {
	stmts := []string{}
	for _, v := range reachMemoryViews {
		stmts = append(stmts, v.create())
	}
	return stmts
}

// create is the statement of the TEMP view that shadows the table, reading `main` explicitly.
func (v reachView) create() string {
	return "CREATE TEMP VIEW " + v.table + " AS SELECT t.* FROM main." + v.table + " AS t WHERE " + v.where
}

// installedReachViews are the views the cut of this call puts in place. Pure.
func installedReachViews(memory bool) []reachView {
	views := append(append(append([]reachView(nil), reachViews...), reachPeopleViews...), reachRuleViews()...)
	views = append(views, reachElementViews()...)
	if memory {
		views = append(views, reachMemoryViews...)
	}
	return views
}

// reachStatements are the statements that cut one connection to a reach, the rest of the owner's memory included when
// memory holds. Pure.
func reachStatements(r *core.Reach, memory bool) []string {
	stmts := append(append(reachInstallStatements(r), reachPeopleStatements()...), reachRuleStatements()...)
	stmts = append(stmts, reachElementStatements()...)
	if memory {
		stmts = append(stmts, reachMemoryStatements()...)
	}
	return stmts
}

// ReachSpaceSlugs answers the slugs of the spaces the call sees: the ones in reach, all of them without a reach.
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
