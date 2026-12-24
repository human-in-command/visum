// The elements of the person cards under a client key's reach (#930), on top of the people cut: each fact, trust level,
// note, topic, link, address and surname is shown only when core.ElementShown says so of its origins. The facts, trust
// levels, topics, links and person notes are cut by their views, so that every read shows the same; a read that allows
// or refuses something names `main.` and reads them all. The addresses, surnames, categories and natures resolve who a
// write reaches, so their tables stay whole and each read that shows them adds shownElement.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

const reachElementTable = "visum_reach_element"

// The tables whose rows have an origin, by the name element_origine stores.
const (
	elementFact      = "fait_personne"
	elementTrust     = "confiance"
	elementNote      = "note"
	elementAlias     = "personne_alias"
	elementTopic     = "personne_sujet"
	elementRelation  = "relation"
	elementIdentity  = "identite"
	elementCardTypes = "personne"
)

// elementRows reads, for each table of elements, its rows with what they say of their own origin: the account and
// space they were collected from, the text that may name the message proving them, and whether they tell nothing and
// are anyone's to read: the trust level still to qualify that the collection or the creation of a person writes, with
// the reason they write, and a surname that is the name of the card.
var elementRows = map[string]string{
	elementFact: "SELECT id, NULL, NULL, preuve, 0 FROM main.fait_personne",
	elementTrust: "SELECT id, NULL, NULL, NULL, niveau='a_qualifier' AND parole_id IS NULL AND " +
		"(source='suppose' AND raison IS 'nouvelle personne' OR source='observe' AND raison IN " +
		"('created by the collection (unknown author)','créée par la collecte (auteur inconnu)')) FROM main.confiance",
	elementNote: "SELECT id, NULL, NULL, source, 0 FROM main.note WHERE objet_table='personne'",
	elementAlias: "SELECT a.id, NULL, NULL, NULL, a.alias=p.nom FROM main.personne_alias a " +
		"JOIN main.personne p ON p.id=a.personne_id",
	elementTopic:    "SELECT id, NULL, NULL, NULL, 0 FROM main.personne_sujet",
	elementRelation: "SELECT id, NULL, NULL, NULL, 0 FROM main.relation",
	elementIdentity: "SELECT id, compte_id, espace_id, NULL, 0 FROM main.identite",
	elementCardTypes: "SELECT id, NULL, NULL, NULL, 0 FROM main.personne WHERE categorie IS NOT NULL OR " +
		"nature<>'humain'",
}

// shownElementIDs is the ids of one table of elements the call is shown.
func shownElementIDs(table string) string {
	return "(SELECT id FROM temp." + reachElementTable + " WHERE table_nom='" + table + "')"
}

// shownElement keeps a row the card may show, column naming its id in the query, for the tables no view cuts.
func (d *DB) shownElement(table, column string) string {
	if d.reach == nil {
		return "1=1"
	}
	return column + " IN " + shownElementIDs(table)
}

// reachElementViews are the views of the elements no write guard reads through.
func reachElementViews() []reachView {
	out := []reachView{}
	for _, table := range []string{elementFact, elementTrust, elementTopic, elementRelation} {
		out = append(out, reachView{table, "+t.id IN " + shownElementIDs(table)})
	}
	return out
}

// reachElementStatements cut the elements, once the messages are cut. Pure.
func reachElementStatements() []string {
	stmts := []string{"CREATE TEMP TABLE " + reachElementTable +
		" (table_nom TEXT NOT NULL, id INTEGER NOT NULL, PRIMARY KEY (table_nom, id))"}
	for _, v := range reachElementViews() {
		stmts = append(stmts, v.create())
	}
	return stmts
}

// recordedOrigins is what element_origine holds, by table and row, each writing key with the reach it has.
func recordedOrigins(ctx context.Context, c *sql.Conn) (map[string]map[int64][]core.ElementOrigin, error) {
	placed, err := rowMap(ctx, c, "SELECT table_nom, ligne_id, client_key_id, espace_id, compte_id, commun FROM main.element_origine")
	if err != nil {
		return nil, fmt.Errorf("read the origins: %w", err)
	}
	writers := map[int64]*core.Reach{}
	out := map[string]map[int64][]core.ElementOrigin{}
	for _, row := range placed {
		o := core.ElementOrigin{Common: mustInt(row, "commun") == 1}
		if id, ok := mapInt(row, "espace_id"); ok {
			o.PlacedSpace = id
		}
		if id, ok := mapInt(row, "compte_id"); ok {
			o.Account = &id
		}
		if key, ok := mapInt(row, "client_key_id"); ok {
			if _, read := writers[key]; !read {
				if writers[key], err = resolveClientKeyReachOnConn(ctx, c, key, false); err != nil {
					return nil, err
				}
			}
			o.WriterKey, o.Writer = key, writers[key]
		}
		table := rowString(row, "table_nom")
		if out[table] == nil {
			out[table] = map[int64][]core.ElementOrigin{}
		}
		id := mustInt(row, "ligne_id")
		out[table][id] = append(out[table][id], o)
	}
	return out, nil
}

// elementOrigins is what is known of the origins of every element, by table and row. seen holds the messages the
// reader is shown, nil for a reader that only asks whether an origin is known.
func elementOrigins(ctx context.Context, c *sql.Conn, seen map[int64]bool) (map[string]map[int64][]core.ElementOrigin,
	error) {
	written, err := recordedOrigins(ctx, c)
	if err != nil {
		return nil, err
	}
	out := map[string]map[int64][]core.ElementOrigin{}
	for table, query := range elementRows {
		out[table] = map[int64][]core.ElementOrigin{}
		err := eachRow(ctx, c, query, func(scan scanFunc) error {
			var id int64
			var account, space sql.NullInt64
			var proof sql.NullString
			var free bool
			if err := scan(&id, &account, &space, &proof, &free); err != nil {
				return err
			}
			origins := written[table][id]
			if free {
				origins = append(origins, core.ElementOrigin{Common: true})
			}
			if account.Valid || space.Valid {
				origins = append(origins, core.ElementOrigin{Account: nullableID(account), Space: nullableID(space)})
			}
			if message := core.ProofMessage(proof.String); message != 0 {
				origins = append(origins, core.ElementOrigin{MessageSeen: seen[message]})
			}
			out[table][id] = origins
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("read the elements of %s: %w", table, err)
		}
	}
	return out, nil
}

// provingMessagesInReach is the messages a proof names that the reach shows: only those are looked up.
func provingMessagesInReach(ctx context.Context, c *sql.Conn) (map[int64]bool, error) {
	cited := []string{}
	for _, table := range []string{elementFact, elementNote} {
		err := eachRow(ctx, c, elementRows[table], func(scan scanFunc) error {
			var id int64
			var account, space sql.NullInt64
			var proof sql.NullString
			var free bool
			if err := scan(&id, &account, &space, &proof, &free); err != nil {
				return err
			}
			if message := core.ProofMessage(proof.String); message != 0 {
				cited = append(cited, strconv.FormatInt(message, 10))
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("read the proofs of %s: %w", table, err)
		}
	}
	seen := map[int64]bool{}
	for start := 0; start < len(cited); start += 500 {
		err := eachRow(ctx, c, "SELECT id FROM temp.message WHERE id IN ("+
			strings.Join(cited[start:min(start+500, len(cited))], ",")+")", func(scan scanFunc) error {
			var id int64
			if err := scan(&id); err != nil {
				return err
			}
			seen[id] = true
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("read the proving messages in reach: %w", err)
		}
	}
	return seen, nil
}

// cutElementsOnConn fills the table of the elements the reach is shown.
func (d *DB) cutElementsOnConn(ctx context.Context, c *sql.Conn) error {
	seen, err := provingMessagesInReach(ctx, c)
	if err != nil {
		return err
	}
	origins, err := elementOrigins(ctx, c, seen)
	if err != nil {
		return err
	}
	for table, rows := range origins {
		values := []string{}
		for id, known := range rows {
			if core.ElementShown(d.reach, known) {
				values = append(values, fmt.Sprintf("('%s',%d)", table, id))
			}
		}
		for start := 0; start < len(values); start += 500 {
			if _, err := c.ExecContext(ctx, "INSERT INTO temp."+reachElementTable+" (table_nom, id) VALUES "+
				strings.Join(values[start:min(start+500, len(values))], ",")); err != nil {
				return fmt.Errorf("cut the elements to the reach: %w", err)
			}
		}
	}
	return nil
}

// hiddenElementsSQL reads whether some element of one person is left out of what the call is shown: each arm takes
// the person once, the relation twice.
func hiddenElementsSQL() string {
	arm := func(table, key, where string) string {
		return "SELECT 1 FROM main." + table + " t WHERE " + where + " AND t." + key + " NOT IN " + shownElementIDs(table)
	}
	return "SELECT COUNT(*) FROM (" + strings.Join([]string{
		arm(elementFact, "id", "t.personne_id=?"),
		arm(elementTrust, "id", "t.personne_id=?"),
		arm(elementTopic, "id", "t.personne_id=?"),
		arm(elementAlias, "id", "t.personne_id=?"),
		arm(elementIdentity, "id", "t.personne_id=?"),
		arm(elementNote, "id", "t.objet_table='personne' AND t.objet_id=?"),
		arm(elementRelation, "id", "(t.de_personne_id=? OR t.vers_personne_id=?)"),
		arm(elementCardTypes, "id", "t.id=? AND (t.categorie IS NOT NULL OR t.nature<>'humain')"),
	}, " UNION ALL ") + " LIMIT 1)"
}

// hiddenElementsOnConn says whether the card of a person holds more than the call is shown, without saying what.
func (d *DB) hiddenElementsOnConn(ctx context.Context, c *sql.Conn, personID int64) (bool, error) {
	if d.reach == nil {
		return false, nil
	}
	args := make([]any, 9)
	for i := range args {
		args[i] = personID
	}
	var found int
	if err := c.QueryRowContext(ctx, hiddenElementsSQL(), args...).Scan(&found); err != nil {
		return false, fmt.Errorf("read whether the card holds more: %w", err)
	}
	return found > 0, nil
}

// cutCardOnConn leaves the category and nature out of a card the call is not shown them on, and says whether
// anything of the card is left out.
func (d *DB) cutCardOnConn(ctx context.Context, c *sql.Conn, profile *PersonProfile) error {
	if d.reach == nil {
		return nil
	}
	shown, err := oneRow(ctx, c, "SELECT id FROM main.personne WHERE id=? AND "+
		d.shownElement(elementCardTypes, "id"), profile.ID)
	if err != nil {
		return err
	}
	if shown == nil {
		profile.Category, profile.Nature = nil, ""
	}
	profile.Partial, err = d.hiddenElementsOnConn(ctx, c, profile.ID)
	return err
}
