// A search writes nothing: no missing vector is made and kept here (the next indexing pass does it),
// so the history journal stays as it was.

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
	ErrEmptySearchQuery  = errors.New("empty search query")
	ErrNoValidSearchType = errors.New("no valid search type")
)

// Empty types ask for all; a nil embedder or an empty index degrades to the lexical answer, marked as such.
type SearchOptions struct {
	Query         string
	Types         []string
	Limit         int
	Since         *string
	PersonID      *int64
	WithAutomated bool
	Mixed         bool
	Embedder      core.Embedder
	Model         string
	Location      *time.Location
	Exclude       map[core.SearchKey]bool
}

// The JSON keys are those of the public surface, aligned on `locales/names.json`.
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
	Source     *string  `json:"source,omitempty"`
	NoteAuthor *string  `json:"note_author,omitempty"`
	Excerpt    *string  `json:"excerpt,omitempty"`
	Link       *string  `json:"link,omitempty"`
}

type SearchPersonSummary struct {
	PersonID  int64   `json:"person_id"`
	Name      *string `json:"name,omitempty"`
	Messages  int     `json:"messages"`
	BestScore float64 `json:"best_score"`
	Card      bool    `json:"card,omitempty"`
}

type SearchMeasures struct {
	RankedCandidates        int `json:"ranked_candidates"`
	DemotedAutomatedSenders int `json:"demoted_automated_senders"`
}

// Indicative only: a search decides nothing.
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

// n counts code points.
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

// 0 when the FTS5 table refuses the query: the error is swallowed, as the reference does.
func (d *DB) CountSearchWord(ctx context.Context, word string) (int64, error) {
	var count int64
	err := d.readConn(ctx, func(c *sql.Conn) error {
		count = d.countSearchWordOnConn(ctx, c, word)
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("count the word %q: %w", word, err)
	}
	return count, nil
}

// A query the FTS5 table refuses answers empty.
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
		var qerr error
		out, qerr = d.searchLexicalOnConn(ctx, c, words, limit)
		return qerr
	})
	if err != nil {
		return nil, fmt.Errorf("search the messages by words: %w", err)
	}
	return out, nil
}

// 0 is an empty index: the semantic side answers unavailable before any engine starts.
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

// Sealed vectors never enter a search's ranking (#695): sealed message vectors would also crowd
// the semantic candidate cap.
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

// An empty map means neither filter stands; while one stands, a table absent from the map admits nobody.
func (d *DB) searchFilterSets(ctx context.Context, c *sql.Conn, types []string, since *string, personID *int64) (map[string]map[int64]bool, error) {
	if since == nil && personID == nil {
		return map[string]map[int64]bool{}, nil
	}
	ok := map[string]map[int64]bool{}
	if containsString(types, "message") {
		set, err := searchFilterMessageSet(ctx, c, since, personID)
		if err != nil {
			return nil, err
		}
		ok["message"] = set
	}
	if personID != nil {
		if err := searchFilterPersonSets(ctx, c, types, *personID, ok); err != nil {
			return nil, err
		}
	}
	if err := searchFilterDatedSets(ctx, c, types, since, personID, ok); err != nil {
		return nil, err
	}
	searchFilterAdmitNobody(types, ok)
	return ok, nil
}

func searchFilterMessageSet(ctx context.Context, c *sql.Conn, since *string, personID *int64) (map[int64]bool, error) {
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
	return searchIDSet(ctx, c,
		"SELECT m.id FROM message m WHERE "+strings.Join(conditions, " AND "), params...)
}

func searchFilterPersonSets(ctx context.Context, c *sql.Conn, types []string, pid int64,
	ok map[string]map[int64]bool) error {
	queries := searchFilterPersonQueries()
	for table, query := range queries {
		if !containsString(types, table) {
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
			return err
		}
		ok[table] = set
	}
	return nil
}

func searchFilterDatedSets(ctx context.Context, c *sql.Conn, types []string, since *string, personID *int64,
	ok map[string]map[int64]bool) error {
	type datedTable struct {
		table, dateColumn, who string
	}
	for _, dated := range []datedTable{
		{"journal", "le", "personne_id=? OR id IN (SELECT journal_id FROM journal_personne WHERE personne_id=?)"},
		{"proposition", "cree_le", "message_id IN (SELECT id FROM message WHERE auteur_personne_id=?) OR canal_id IN (SELECT canal_id FROM canal_membre WHERE personne_id=?)"},
	} {
		if !containsString(types, dated.table) {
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
			return err
		}
		ok[dated.table] = set
	}
	return nil
}

func searchFilterAdmitNobody(types []string, ok map[string]map[int64]bool) {
	for _, table := range types {
		if _, done := ok[table]; done {
			continue
		}
		if table == "message" || table == "journal" || table == "proposition" {
			continue
		}
		// Admits nobody: an undated table under a date bound, or a table the person filter did not write.
		ok[table] = map[int64]bool{}
	}
}

// The notes and cases admitted hide the sealed ones (#695).
// The `note` query takes its person parameter twice.
func searchFilterPersonQueries() map[string]string {
	return map[string]string{
		"personne": "SELECT id FROM personne WHERE id=?",
		"note": "SELECT n.id FROM note n WHERE ((n.objet_table='personne' AND n.objet_id=?) OR " +
			"(n.objet_table='piece' AND n.objet_id IN (SELECT p.id FROM piece p JOIN message m " +
			"ON m.id=p.message_id WHERE m.auteur_personne_id=?))) AND " + unsealedNoteCondition("n"),
		"rule": "SELECT rule_id AS id FROM rule_target WHERE personne_id=?",
		"dossier": "SELECT dp.dossier_id AS id FROM dossier_personne dp JOIN dossier d ON d.id=dp.dossier_id " +
			"WHERE dp.personne_id=? AND " + unsealedCaseCondition("d"),
		"sujet": "SELECT sujet_id AS id FROM personne_sujet WHERE personne_id=? AND valide_au IS NULL",
	}
}

// Sealed hiding of a dated filter table (#695), "" for a table that never hides.
func searchDatedFilterSealedCondition(table string) string {
	switch table {
	case "journal":
		return unsealedJournalCondition("journal")
	case "proposition":
		return unsealedProposalCondition("proposition")
	}
	return ""
}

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

// Known people (visum#24): the owner or the agent wrote to them at least once.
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
