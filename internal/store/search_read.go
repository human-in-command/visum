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
	Scope         *SearchScope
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

func (d *DB) StreamSearchEmbeddingRows(ctx context.Context, model string, tables []string,
	visit func(key core.SearchKey, rank int, vector []byte) error) error {
	if len(tables) == 0 {
		return nil
	}
	args := make([]any, 0, len(tables)+1)
	args = append(args, model)
	for _, table := range tables {
		args = append(args, table)
	}
	reachClause := d.reachEmbeddingExclusionSQL(tables)
	err := d.readConn(ctx, func(c *sql.Conn) error {
		hasSealed, qerr := hasSealedPersonsOnConn(ctx, c)
		if qerr != nil {
			return qerr
		}
		query := "SELECT objet_table, objet_id, %s AS rang, vecteur FROM %s WHERE modele=? AND objet_table IN (%s)" +
			searchEmbeddingSealedExclusionFor(tables, hasSealed) + reachClause
		for _, spec := range []struct{ rang, table string }{
			{"NULL", "embedding"},
			{"rang", "embedding_passage"},
		} {
			if qerr := streamVectorRows(ctx, c,
				fmt.Sprintf(query, spec.rang, spec.table, placeHolders(len(tables))), args, visit); qerr != nil {
				return qerr
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("read the embedding vectors: %w", err)
	}
	return nil
}

func hasSealedPersonsOnConn(ctx context.Context, c *sql.Conn) (bool, error) {
	sealable, err := canSeal(ctx, c)
	if err != nil || !sealable {
		return false, err
	}
	var hasSealed bool
	if err := c.QueryRowContext(ctx, "SELECT EXISTS ("+sealedPersonIDsSQL+")").Scan(&hasSealed); err != nil {
		return false, fmt.Errorf("check for sealed persons: %w", err)
	}
	return hasSealed, nil
}

func (d *DB) SearchEmbeddingRows(ctx context.Context, model string, tables []string) ([]core.VectorRow, error) {
	out := []core.VectorRow{}
	err := d.StreamSearchEmbeddingRows(ctx, model, tables, func(key core.SearchKey, rank int, vector []byte) error {
		var copied []byte
		if vector != nil {
			copied = make([]byte, len(vector))
			copy(copied, vector)
		}
		out = append(out, core.VectorRow{Key: key, Rank: rank, Vector: copied})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// streamVectorRows streams vector blobs without retaining the whole index in memory.
func streamVectorRows(ctx context.Context, c *sql.Conn, query string, args []any,
	visit func(key core.SearchKey, rank int, vector []byte) error) (err error) {
	rows, err := c.QueryContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("%s: %w", firstLine(query), err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var key core.SearchKey
	var rank sql.NullInt64
	var raw sql.RawBytes
	for rows.Next() {
		if err := rows.Scan(&key.Table, &key.ID, &rank, &raw); err != nil {
			return fmt.Errorf("read a vector: %w", err)
		}
		rowRank := core.SearchHeadRank
		if rank.Valid {
			rowRank = int(rank.Int64)
		}
		if err := visit(key, rowRank, raw); err != nil {
			return err
		}
	}
	return rows.Err()
}

func sealedMessageIDsSQL() string {
	return "SELECT id FROM main.message WHERE auteur_personne_id IN (" + sealedPersonIDsSQL + ") " +
		"UNION SELECT id FROM main.message WHERE canal_id IN (" + sealedChannelsQuery + ") " +
		"UNION SELECT id FROM " + closedEventMessagesTable + " " +
		"UNION SELECT id FROM main.message WHERE ref_message>='evt:' AND ref_message<'evt;' " +
		"AND lower(COALESCE(auteur_mail,'')) IN (" +
		"SELECT lower(valeur) FROM main.identite WHERE type='mail' AND personne_id IN (" + sealedPersonIDsSQL + "))"
}

func searchEmbeddingDanglingNoteSQL() string {
	return " AND NOT (objet_table='note' AND objet_id IN (SELECT id FROM note sdn WHERE " +
		"(sdn.objet_table='message' AND NOT EXISTS (SELECT 1 FROM main.message sdm WHERE sdm.id=sdn.objet_id)) OR " +
		"(sdn.objet_table='piece' AND NOT EXISTS (SELECT 1 FROM main.piece sdpi JOIN main.message sdm ON sdm.id=sdpi.message_id " +
		"WHERE sdpi.id=sdn.objet_id))))"
}

func searchEmbeddingSealedExclusionFor(tables []string, hasSealed bool) string {
	if !hasSealed {
		if containsString(tables, "note") {
			return searchEmbeddingDanglingNoteSQL()
		}
		return ""
	}
	return searchEmbeddingSealedExclusionSQL(tables)
}

// Sealed vectors never enter a search's ranking (#695): sealed message vectors would also crowd
// the semantic candidate cap.
func searchEmbeddingSealedExclusionSQL(tables []string) string {
	branches := []string{}
	for _, table := range tables {
		switch table {
		case "message":
			branches = append(branches, "(objet_table='message' AND objet_id IN ("+sealedMessageIDsSQL()+"))")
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

func searchIDSet(ctx context.Context, c *sql.Conn, query string, args ...any) (set map[int64]bool, err error) {
	rows, err := c.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", firstLine(query), err)
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			err = errors.Join(err, fmt.Errorf("close %q: %w", firstLine(query), cerr))
		}
	}()
	set = map[int64]bool{}
	var id sql.NullInt64
	for rows.Next() {
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("read %q: %w", firstLine(query), err)
		}
		if id.Valid {
			set[id.Int64] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read %q: %w", firstLine(query), err)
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

func searchFilterMessageSQL(hasSince, hasPerson bool) string {
	unsealed := unsealedMessageCondition("m")
	if !hasPerson {
		if hasSince {
			return "SELECT m.id FROM message m WHERE m.recu_le>=? AND " + unsealed
		}
		return "SELECT m.id FROM message m WHERE " + unsealed
	}
	sinceClause := ""
	if hasSince {
		sinceClause = " AND m.recu_le>=?"
	}
	return "SELECT m.id FROM message m WHERE m.auteur_personne_id=?" + sinceClause + " AND " + unsealed +
		" UNION SELECT m.id FROM message_destinataire md JOIN message m ON m.id=md.message_id WHERE md." +
		addressedRoles + " AND md.personne_id=?" + sinceClause + " AND " + unsealed +
		" UNION SELECT m.id FROM message m WHERE m.canal_id IN (SELECT canal_id FROM canal_membre WHERE personne_id=?)" +
		sinceClause + " AND " + unsealed
}

func searchFilterMessageSet(ctx context.Context, c *sql.Conn, since *string, personID *int64) (map[int64]bool, error) {
	params := []any{}
	if personID == nil {
		if since != nil {
			params = append(params, *since)
		}
		return searchIDSet(ctx, c, searchFilterMessageSQL(since != nil, false), params...)
	}
	for range 3 {
		params = append(params, *personID)
		if since != nil {
			params = append(params, *since)
		}
	}
	return searchIDSet(ctx, c, searchFilterMessageSQL(since != nil, true), params...)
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
	return d.searchAutomatedIDs(ctx, nil)
}

type automatedCandidate struct {
	id        int64
	authorID  int64
	hasAuthor bool
}

func searchAutomatedMessagesSQL(hasAutomatedPeople bool, natureCount int) string {
	filter := "m.source_class='other' AND m.de_titulaire=0"
	if hasAutomatedPeople {
		filter += " OR m.auteur_personne_id IN (SELECT id FROM personne WHERE nature IN (" + placeHolders(natureCount) + "))"
	}
	return "SELECT m.id, m.auteur_personne_id FROM message m WHERE (" + filter + ") AND " + unsealedMessageCondition("m")
}

func (d *DB) searchAutomatedIDs(ctx context.Context, peopleKnown *knownPeople) (map[int64]bool, map[int64]bool, error) {
	messages := map[int64]bool{}
	var people map[int64]bool
	natures := make([]any, len(core.AutomatedPersonNatures))
	for i, nature := range core.AutomatedPersonNatures {
		natures[i] = nature
	}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var qerr error
		people, qerr = searchIDSet(ctx, c,
			"SELECT id FROM personne WHERE nature IN ("+placeHolders(len(natures))+")", natures...)
		if qerr != nil {
			return qerr
		}
		var args []any
		if len(people) > 0 {
			args = natures
		}
		candidates, qerr := streamAutomatedCandidates(ctx, c,
			searchAutomatedMessagesSQL(len(people) > 0, len(natures)), args, people, messages)
		if qerr != nil {
			return qerr
		}
		known, qerr := automatedKnownPeople(ctx, c, peopleKnown, candidates)
		if qerr != nil {
			return qerr
		}
		for _, cand := range candidates {
			if !known[cand.authorID] {
				messages[cand.id] = true
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("read the automated senders: %w", err)
	}
	return messages, people, nil
}

func streamAutomatedCandidates(ctx context.Context, c *sql.Conn, query string, args []any,
	people, messages map[int64]bool) (candidates []automatedCandidate, err error) {
	rows, err := c.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", firstLine(query), err)
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			err = errors.Join(err, fmt.Errorf("close %q: %w", firstLine(query), cerr))
		}
	}()
	var id int64
	var authorID sql.NullInt64
	for rows.Next() {
		if err := rows.Scan(&id, &authorID); err != nil {
			return nil, fmt.Errorf("read %q: %w", firstLine(query), err)
		}
		if authorID.Valid && people[authorID.Int64] { // visum#687: declared nature only
			messages[id] = true
			continue
		}
		candidates = append(candidates, automatedCandidate{id: id, authorID: authorID.Int64, hasAuthor: authorID.Valid})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read %q: %w", firstLine(query), err)
	}
	return candidates, nil
}

func automatedKnownPeople(ctx context.Context, c *sql.Conn, peopleKnown *knownPeople,
	candidates []automatedCandidate) (map[int64]bool, error) {
	if peopleKnown != nil {
		return peopleKnown.read(ctx, c)
	}
	authors := automatedOtherAuthors(candidates)
	if len(authors) == 0 {
		return nil, nil
	}
	var local knownPeople
	return local.readFor(ctx, c, authors)
}

func automatedOtherAuthors(candidates []automatedCandidate) []int64 {
	seen := map[int64]bool{}
	out := []int64{}
	for _, cand := range candidates {
		if cand.hasAuthor && !seen[cand.authorID] {
			seen[cand.authorID] = true
			out = append(out, cand.authorID)
		}
	}
	return out
}
