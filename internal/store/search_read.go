// Read-only search queries (ported from the reading half of `assistant/services_recherche.py`): the FTS5
// lexical candidates by bm25, the word counts they weigh by, the stored embedding rows, the admitted sets
// of the date and person filters, and the automated senders a search demotes. Every query runs on a read
// connection and writes nothing: no vector is made on the fly and kept here, the next indexing pass makes
// them, so a search leaves the history journal exactly as it found it.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

var (
	// ErrEmptySearchQuery refuses a search whose text cleans to nothing.
	ErrEmptySearchQuery = errors.New("empty search query")
	// ErrNoValidSearchType refuses a search with no known object type.
	ErrNoValidSearchType = errors.New("no valid search type")
)

// SearchOptions is one search (`chercher` of the reference, read-only): the query text, the object types
// asked for (internal table names, core.SearchQueryTypes; empty asks for all), the result limit, an
// optional since bound and person restriction, the automated senders kept in place when WithAutomated
// holds, the embedder and model of the semantic side (nil or an empty index degrades to the lexical
// answer, marked as such), the location dates render in, and the objects excluded outright.
type SearchOptions struct {
	Query         string
	Types         []string
	Limit         int
	Since         *string
	PersonID      *int64
	WithAutomated bool
	// Mixed keeps the records (the non-message types) and the automated messages in the ranked results,
	// with the messages, instead of apart (`separer` False of the reference). The automated ones are
	// still demoted by their factor.
	Mixed    bool
	Embedder core.Embedder
	Model    string
	Location *time.Location
	Exclude  map[core.SearchKey]bool
}

// SearchResultItem is one result of a search, with the English JSON keys of the public surface (aligned
// on `locales/names.json`): type, id, score, lexical and the metadata of its object.
type SearchResultItem struct {
	Type       string   `json:"type"`
	ID         int64    `json:"id"`
	Score      *float64 `json:"score,omitempty"`
	Lexical    bool     `json:"lexical"`
	Automated  bool     `json:"automated,omitempty"`
	Date       *string  `json:"date,omitempty"`
	Person     *string  `json:"person,omitempty"`
	PersonID   *int64   `json:"person_id,omitempty"`
	Channel    *string  `json:"channel,omitempty"`
	Sender     *string  `json:"sender,omitempty"`
	Agent      bool     `json:"agent,omitempty"`
	State      *string  `json:"state,omitempty"`
	Answer     *string  `json:"answer,omitempty"`
	Attachment *string  `json:"attachment,omitempty"`
	MessageID  *int64   `json:"message_id,omitempty"`
	Author     *string  `json:"author,omitempty"`
	Excerpt    *string  `json:"excerpt,omitempty"`
	Link       *string  `json:"link,omitempty"`
}

// SearchPersonSummary tallies the people the results speak of.
type SearchPersonSummary struct {
	PersonID  int64   `json:"person_id"`
	Name      *string `json:"name,omitempty"`
	Messages  int     `json:"messages"`
	BestScore float64 `json:"best_score"`
	Card      bool    `json:"card,omitempty"`
}

// SearchMeasures is what a search can say of itself without a clock: how many candidates were ranked and
// how many automated senders were demoted.
type SearchMeasures struct {
	RankedCandidates        int `json:"ranked_candidates"`
	DemotedAutomatedSenders int `json:"demoted_automated_senders"`
}

// SearchAnswer is the answer of a search (`chercher`): the ranked results, the records apart when
// messages were asked for, the automated messages apart, the people tally, the measures, and the semantic
// mark: available, or unavailable with its reason when the lexical answer stood alone. It is indicative
// only: a search decides nothing.
type SearchAnswer struct {
	QueryChars     int                   `json:"query_chars"`
	Types          []string              `json:"types"`
	Results        []SearchResultItem    `json:"results"`
	Records        []SearchResultItem    `json:"records,omitempty"`
	Automated      []SearchResultItem    `json:"automated,omitempty"`
	People         []SearchPersonSummary `json:"people"`
	Measures       SearchMeasures        `json:"measures"`
	Indicative     bool                  `json:"indicative"`
	Semantic       string                `json:"semantic"`
	SemanticReason *string               `json:"semantic_reason,omitempty"`
}

// searchTextPrefix is the first n code points of a text.
func searchTextPrefix(text string, n int) string {
	if n <= 0 {
		return ""
	}
	count := 0
	for index := range text {
		if count == n {
			return text[:index]
		}
		count++
	}
	return text
}

// SearchMessageTotal is the number of stored messages, the total the word weights weigh against.
func (d *DB) SearchMessageTotal(ctx context.Context) (int64, error) {
	var total int64
	err := d.readConn(ctx, func(c *sql.Conn) error {
		return c.QueryRowContext(ctx, "SELECT COUNT(*) AS n FROM message").Scan(&total)
	})
	if err != nil {
		return 0, fmt.Errorf("count the messages: %w", err)
	}
	return total, nil
}

// CountSearchWord is how many messages hold a word, by the FTS5 table (`_compte_mot`): 0 when the table
// refuses the query, as the reference answers.
func (d *DB) CountSearchWord(ctx context.Context, word string) (int64, error) {
	var count int64
	err := d.readConn(ctx, func(c *sql.Conn) error {
		if scanErr := c.QueryRowContext(ctx,
			"SELECT COUNT(*) FROM "+d.messageFTS()+" WHERE message_fts MATCH ?",
			core.LexicalQuery([]string{word})).Scan(&count); scanErr != nil {
			count = 0
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("count the word %q: %w", word, err)
	}
	return count, nil
}

// SearchLexical is the messages that hold words of the query, the best first by bm25 (`_lexical`): the
// candidates of the lexical side, at most limit of them. A query the FTS5 table refuses answers empty.
func (d *DB) SearchLexical(ctx context.Context, query string, limit int) ([]core.SearchKey, error) {
	words := core.UsefulWords(query)
	if len(words) == 0 {
		return []core.SearchKey{}, nil
	}
	if limit <= 0 {
		limit = 600
	}
	out := []core.SearchKey{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, qerr := c.QueryContext(ctx,
			"SELECT message_fts.rowid FROM "+d.messageFTS()+" WHERE message_fts MATCH ? "+
				"ORDER BY bm25(message_fts) LIMIT ?",
			core.LexicalQuery(words), limit)
		if qerr == nil {
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var id int64
				if serr := rows.Scan(&id); serr != nil {
					return fmt.Errorf("read a lexical candidate: %w", serr)
				}
				out = append(out, core.SearchKey{Table: "message", ID: id})
			}
			return rows.Err()
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("search the messages by words: %w", err)
	}
	return out, nil
}

// SearchEmbeddingCount is how many head vectors the model holds: 0 is an empty index, which the semantic
// side answers as unavailable before any engine starts, as the reference does.
func (d *DB) SearchEmbeddingCount(ctx context.Context, model string) (int64, error) {
	var count int64
	err := d.readConn(ctx, func(c *sql.Conn) error {
		return c.QueryRowContext(ctx,
			"SELECT COUNT(*) AS n FROM embedding WHERE modele=?", model).Scan(&count)
	})
	if err != nil {
		return 0, fmt.Errorf("count the embeddings: %w", err)
	}
	return count, nil
}

// SearchEmbeddingRows is every stored vector of the model for the tables: the heads of `embedding` at
// SearchHeadRank and the passages of `embedding_passage` at their rank, BLOB bytes as stored.
func (d *DB) SearchEmbeddingRows(ctx context.Context, model string, tables []string) ([]core.VectorRow, error) {
	if len(tables) == 0 {
		return []core.VectorRow{}, nil
	}
	args := make([]any, 0, len(tables)+1)
	args = append(args, model)
	for _, table := range tables {
		args = append(args, table)
	}
	query := "SELECT objet_table, objet_id, %s AS rang, vecteur FROM %s WHERE modele=? AND objet_table IN (%s)" +
		searchEmbeddingSealedExclusionSQL(tables) + d.reachEmbeddingExclusionSQL(tables)
	out := []core.VectorRow{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		for _, spec := range []struct{ rang, table string }{
			{"NULL", "embedding"},
			{"rang", "embedding_passage"},
		} {
			var qerr error
			out, qerr = appendVectorRows(ctx, c, out,
				fmt.Sprintf(query, spec.rang, spec.table, placeHolders(len(tables))), args...)
			if qerr != nil {
				return qerr
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read the embedding vectors: %w", err)
	}
	return out, nil
}

// appendVectorRows reads vectors straight into their rows: there is one per passage of the whole index.
func appendVectorRows(ctx context.Context, c *sql.Conn, out []core.VectorRow, query string,
	args ...any) (_ []core.VectorRow, err error) {
	rows, err := c.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", firstLine(query), err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var row core.VectorRow
		var rank sql.NullInt64
		if err := rows.Scan(&row.Key.Table, &row.Key.ID, &rank, &row.Vector); err != nil {
			return nil, fmt.Errorf("read a vector: %w", err)
		}
		row.Rank = core.SearchHeadRank
		if rank.Valid {
			row.Rank = int(rank.Int64)
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// searchEmbeddingSealedExclusionSQL is the condition appended to the embedding reads of a search so the
// stored vectors of sealed messages and of sealed notes, log entries, proposals and sealed-only cases never
// enter the ranking (#695): without it, sealed message vectors would crowd the semantic candidate cap. An
// asked type that never carries sealed text (person, topic, rule, event) adds no branch. Pure SQL text.
func searchEmbeddingSealedExclusionSQL(tables []string) string {
	branches := []string{}
	for _, table := range tables {
		switch table {
		case "message":
			branches = append(branches, "(objet_table='message' AND objet_id IN "+
				"(SELECT id FROM message sdm WHERE "+sealedMessageCondition("sdm")+"))")
		case "note":
			branches = append(branches, "(objet_table='note' AND objet_id IN "+
				"(SELECT id FROM note sdn WHERE "+sealedNoteCondition("sdn")+"))")
		case "journal":
			branches = append(branches, "(objet_table='journal' AND objet_id IN "+
				"(SELECT id FROM journal sdj WHERE "+sealedJournalCondition("sdj")+"))")
		case "proposition":
			branches = append(branches, "(objet_table='proposition' AND objet_id IN "+
				"(SELECT id FROM proposition sdp WHERE "+sealedProposalCondition("sdp")+"))")
		case "dossier":
			branches = append(branches, "(objet_table='dossier' AND objet_id IN "+
				"(SELECT id FROM main.dossier sdd WHERE "+sealedCaseCondition("sdd")+"))")
		}
	}
	if len(branches) == 0 {
		return ""
	}
	return " AND NOT (" + strings.Join(branches, " OR ") + ")"
}

// searchIDSet reads a one-column id query into a set.
func searchIDSet(ctx context.Context, c *sql.Conn, query string, args ...any) (map[int64]bool, error) {
	rows, err := rowMap(ctx, c, query, args...)
	if err != nil {
		return nil, err
	}
	set := map[int64]bool{}
	for _, row := range rows {
		if id, ok := mapInt(row, "id"); ok {
			set[id] = true
		}
	}
	return set, nil
}

// searchFilterSets is the admitted ids per table when a since bound or a person restricts the search
// (`_ensemble_filtre`): an empty map when neither filter stands. A table absent from the map admits
// nobody while the map stands.
func (d *DB) searchFilterSets(ctx context.Context, c *sql.Conn, types []string, since *string, personID *int64) (map[string]map[int64]bool, error) {
	if since == nil && personID == nil {
		return map[string]map[int64]bool{}, nil
	}
	ok := map[string]map[int64]bool{}
	inTypes := func(table string) bool { return containsString(types, table) }
	if inTypes("message") {
		conditions := []string{}
		params := []any{}
		if since != nil {
			conditions = append(conditions, "m.recu_le>=?")
			params = append(params, *since)
		}
		if personID != nil {
			conditions = append(conditions,
				"(m.auteur_personne_id=? OR m.id IN (SELECT message_id FROM message_destinataire WHERE "+addressedRoles+" AND personne_id=?) "+
					"OR m.canal_id IN (SELECT canal_id FROM canal_membre WHERE personne_id=?))")
			params = append(params, *personID, *personID, *personID)
		}
		conditions = append(conditions, unsealedMessageCondition("m"))
		set, err := searchIDSet(ctx, c,
			"SELECT m.id FROM message m WHERE "+strings.Join(conditions, " AND "), params...)
		if err != nil {
			return nil, err
		}
		ok["message"] = set
	}
	if personID != nil {
		pid := *personID
		queries := searchFilterPersonQueries()
		for table, query := range queries {
			if !inTypes(table) {
				continue
			}
			var params []any
			if table == "note" {
				params = []any{pid, pid}
			} else {
				params = []any{pid}
			}
			set, err := searchIDSet(ctx, c, query, params...)
			if err != nil {
				return nil, err
			}
			ok[table] = set
		}
	}
	type datedTable struct {
		table, dateColumn, who string
	}
	for _, dated := range []datedTable{
		{"journal", "le", "personne_id=? OR id IN (SELECT journal_id FROM journal_personne WHERE personne_id=?)"},
		{"proposition", "cree_le", "message_id IN (SELECT id FROM message WHERE auteur_personne_id=?) OR canal_id IN (SELECT canal_id FROM canal_membre WHERE personne_id=?)"},
	} {
		if !inTypes(dated.table) {
			continue
		}
		conditions := []string{}
		params := []any{}
		if since != nil {
			conditions = append(conditions, dated.dateColumn+">=?")
			params = append(params, *since)
		}
		if personID != nil {
			conditions = append(conditions, "("+dated.who+")")
			params = append(params, *personID, *personID)
		}
		if sealed := searchDatedFilterSealedCondition(dated.table); sealed != "" {
			conditions = append(conditions, sealed)
		}
		set, err := searchIDSet(ctx, c,
			"SELECT id FROM "+dated.table+" WHERE "+strings.Join(conditions, " AND "), params...)
		if err != nil {
			return nil, err
		}
		ok[dated.table] = set
	}
	for _, table := range types {
		if _, done := ok[table]; done {
			continue
		}
		if table == "message" || table == "journal" || table == "proposition" {
			continue
		}
		// An undated table (person, topic) admits nobody under a date bound; every other table the
		// person filter did not write admits nobody either.
		ok[table] = map[int64]bool{}
	}
	return ok, nil
}

// searchFilterPersonQueries is the per-table id query of the person filter of `searchFilterSets`
// (`_ensemble_filtre`): the notes and cases the filter admits hide sealed ones (#695) — a note on a sealed
// person, sealed conversation, sealed-only case or missing/sealed message or attachment stays out of the
// set, and so does a sealed-only case. The `note` query takes its person parameter twice. Pure SQL text.
func searchFilterPersonQueries() map[string]string {
	return map[string]string{
		"personne": "SELECT id FROM personne WHERE id=?",
		"note": "SELECT n.id FROM note n WHERE ((n.objet_table='personne' AND n.objet_id=?) OR " +
			"(n.objet_table='piece' AND n.objet_id IN (SELECT p.id FROM piece p JOIN message m " +
			"ON m.id=p.message_id WHERE m.auteur_personne_id=?))) AND " + unsealedNoteCondition("n"),
		"rule": "SELECT rule_id FROM rule_target WHERE personne_id=?",
		"dossier": "SELECT dp.dossier_id FROM dossier_personne dp JOIN dossier d ON d.id=dp.dossier_id " +
			"WHERE dp.personne_id=? AND " + unsealedCaseCondition("d"),
		"sujet": "SELECT sujet_id FROM personne_sujet WHERE personne_id=? AND valide_au IS NULL",
	}
}

// searchDatedFilterSealedCondition is the sealed hiding of a dated filter table of `searchFilterSets`
// (#695), "" for a table that never hides. Pure SQL text.
func searchDatedFilterSealedCondition(table string) string {
	switch table {
	case "journal":
		return unsealedJournalCondition("journal")
	case "proposition":
		return unsealedProposalCondition("proposition")
	}
	return ""
}

// SearchAutomatedIDs is what a machine sent (`ids_automates` and `ids_personnes_automates`): the message
// ids of machine or list authors, of recognized automated senders, and of promotions (an unknown sender
// the source itself classifies as "other"), plus the person ids of machine or list people.
func (d *DB) SearchAutomatedIDs(ctx context.Context) (map[int64]bool, map[int64]bool, error) {
	messages := map[int64]bool{}
	people := map[int64]bool{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		personRows, qerr := rowMap(ctx, c, "SELECT id FROM personne WHERE nature IN ('machine','liste')")
		if qerr != nil {
			return qerr
		}
		for _, row := range personRows {
			if id, ok := mapInt(row, "id"); ok {
				people[id] = true
			}
		}
		known, qerr := searchKnownPersonIDs(ctx, c)
		if qerr != nil {
			return qerr
		}
		natures := make([]any, len(core.AutomatedPersonNatures))
		for i, nature := range core.AutomatedPersonNatures {
			natures[i] = nature
		}
		// only a message that may be demoted is read: the rule below decides
		rows, qerr := rowMap(ctx, c,
			"SELECT m.id, m.auteur_personne_id, m.source_class, m.de_titulaire, pe.nature "+
				"FROM message m LEFT JOIN personne pe ON pe.id=m.auteur_personne_id WHERE "+
				"((m.source_class='other' AND m.de_titulaire=0) OR pe.nature IN ("+placeHolders(len(natures))+")) AND "+
				unsealedMessageCondition("m"), natures...)
		if qerr != nil {
			return qerr
		}
		for _, row := range rows {
			id, _ := mapInt(row, "id")
			authorID, _ := mapInt(row, "auteur_personne_id")
			promotion := rowTextValue(row, "source_class") == "other" &&
				rowIntValue(row, "de_titulaire") == 0 &&
				!known[authorID]
			nature := rowTextValue(row, "nature")
			if promotion || containsString(core.AutomatedPersonNatures, nature) { // visum#687: declared nature only
				messages[id] = true
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("read the automated senders: %w", err)
	}
	return messages, people, nil
}

// searchKnownPersonIDs is the validated known-people definition (visum#24): the owner or the agent wrote
// to them at least once — a reply in a one-to-one chat with them, an owner mail with them in to/cc, or a
// reply in a conversation after one of their messages.
func searchKnownPersonIDs(ctx context.Context, c *sql.Conn) (map[int64]bool, error) {
	replied := "(%s.emetteur IN ('titulaire','assistant','assistant_presume') OR (%s.emetteur IS NULL AND %s.de_titulaire=1))" //nolint:misspell // stored sender values, shared with Python
	query := "WITH rep AS (SELECT canal_id, MAX(recu_le) AS der FROM message r WHERE " +
		fmt.Sprintf(replied, "r", "r", "r") + " GROUP BY canal_id) " +
		"SELECT DISTINCT a.auteur_personne_id AS id FROM message a JOIN rep ON rep.canal_id=a.canal_id " +
		"JOIN canal c ON c.id=a.canal_id WHERE a.auteur_personne_id IS NOT NULL AND (c.type='chat_1a1' OR a.recu_le < rep.der) " +
		"UNION SELECT md.personne_id AS id FROM message_destinataire md JOIN message r ON r.id=md.message_id " +
		"WHERE md.personne_id IS NOT NULL AND md." + addressedRoles + " AND " + fmt.Sprintf(replied, "r", "r", "r")
	return searchIDSet(ctx, c, query)
}
