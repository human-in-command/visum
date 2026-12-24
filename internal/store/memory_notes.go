//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type TopicLine struct {
	ID             int64    `json:"id"`
	Slug           string   `json:"slug"`
	Caption        string   `json:"caption"`
	Scope          string   `json:"scope"`
	Repo           *string  `json:"repo"`
	TrackerProject *string  `json:"tracker_project"`
	Keywords       *string  `json:"keywords"`
	Spaces         []string `json:"spaces"` // the slugs of the spaces it is attached to, none for a shared one
}

type TopicListResult struct {
	Topics []TopicLine `json:"topics"`
}

// Without a reach all topics, else only those the reach may name.
func (d *DB) TopicList(ctx context.Context, scope string) (TopicListResult, error) {
	return d.topics(ctx, scope, d.reachTopicCondition("s"))
}

// Only the topics a reach is shown unasked, unlike TopicList.
func (d *DB) ListedTopics(ctx context.Context, scope string) (TopicListResult, error) {
	return d.topics(ctx, scope, d.reachTopicListed("s"))
}

func (d *DB) topics(ctx context.Context, scope, condition string) (TopicListResult, error) {
	result := TopicListResult{Topics: []TopicLine{}}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		query := "SELECT s.*, d.nom AS depot_nom FROM sujet s LEFT JOIN depot d ON d.id=s.depot_id WHERE " + condition
		args := []any{}
		if scope != "" {
			query += " AND s.perimetre=?"
			args = append(args, scope)
		}
		query += " ORDER BY s.slug"
		rows, err := rowMap(ctx, c, query, args...)
		if err != nil {
			return err
		}
		spaces, err := topicSpacesOnConn(ctx, c)
		if err != nil {
			return err
		}
		for _, row := range rows {
			result.Topics = append(result.Topics, TopicLine{
				Spaces: spaces[mustInt(row, "id")],
				ID:     mustInt(row, "id"), Slug: rowString(row, "slug"), Caption: rowString(row, "libelle"),
				Scope: rowString(row, "perimetre"), Repo: textPtr(row, "depot_nom"),
				TrackerProject: textPtr(row, "projet_tracker"), Keywords: textPtr(row, "mots_cles"),
			})
		}
		return nil
	})
	if err != nil {
		return TopicListResult{}, err
	}
	return result, nil
}

type NoteLine struct {
	ID        int64   `json:"id"`
	Object    string  `json:"object"`
	ObjectID  int64   `json:"object_id"`
	Text      string  `json:"text"`
	Author    string  `json:"author"`
	Source    *string `json:"source"`
	ValidFrom *string `json:"valid_from"`
	ValidTo   *string `json:"valid_to"`
}

type NoteListOptions struct {
	On       string // a scope text, "" for every object
	All      bool
	Limit    *int // nil reads 30; 0 lists all
	Location *time.Location
	Warn     func(string)
}

type NoteListResult struct {
	Notes     []NoteLine `json:"notes"`
	Total     int        `json:"total"`
	Truncated bool       `json:"truncated"`
}

func (d *DB) NoteList(ctx context.Context, opts NoteListOptions) (NoteListResult, error) {
	conds, args, err := noteListConds(opts)
	if err != nil {
		return NoteListResult{}, err
	}
	where := strings.Join(conds, " AND ")
	limit := listLimitValue(opts.Limit, 30)
	result := NoteListResult{Notes: []NoteLine{}}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c,
			"SELECT id, objet_table, objet_id, texte, auteur, source, valide_du, valide_au FROM note WHERE "+where+" ORDER BY id DESC LIMIT ?",
			append(args, limit)...)
		if err != nil {
			return err
		}
		for _, row := range rows {
			table := ""
			if value, ok := mapText(row, "objet_table"); ok {
				table = core.ScopeRef(value, mustInt(row, "objet_id"))
				if english, isEnglish := englishScopeTable(value); isEnglish {
					table = english
				}
			}
			result.Notes = append(result.Notes, NoteLine{
				ID: mustInt(row, "id"), Object: table, ObjectID: mustInt(row, "objet_id"),
				Text: core.PreviewText(rowString(row, "texte"), 300), Author: rowString(row, "auteur"),
				Source:    textPtr(row, "source"),
				ValidFrom: localPtr(rowString(row, "valide_du"), opts.Location),
				ValidTo:   localPtr(rowString(row, "valide_au"), opts.Location),
			})
		}
		return nil
	})
	if err != nil {
		return NoteListResult{}, err
	}
	info, err := d.ListCutoff(ctx, len(result.Notes), "note WHERE "+where, args, opts.Warn)
	if err != nil {
		return NoteListResult{}, err
	}
	result.Total = info.Total
	result.Truncated = info.Truncated
	return result, nil
}

// Derived text of sealed persons stays hidden, `--all` included.
func noteListConds(opts NoteListOptions) ([]string, []any, error) {
	conds := []string{"1=1"}
	args := []any{}
	if opts.On != "" {
		table, id, err := core.ParseScopeRef(opts.On)
		if err != nil {
			return nil, nil, fmt.Errorf("%w: %s", ErrInvalidScope, opts.On)
		}
		conds = append(conds, "objet_table=? AND objet_id=?")
		args = append(args, table, id)
	}
	if !opts.All {
		conds = append(conds, "valide_au IS NULL")
	}
	conds = append(conds, unsealedNoteCondition("note"))
	return conds, args, nil
}

func englishScopeTable(table string) (string, bool) {
	for _, stored := range core.ScopeTables {
		if stored == table {
			return scopeEnglishWord(table), true
		}
	}
	return table, false
}

func scopeEnglishWord(table string) string {
	ref := core.ScopeRef(table, 0)
	if i := strings.LastIndex(ref, ":"); i >= 0 {
		return ref[:i]
	}
	return ref
}

type LogEntryLine struct {
	ID       int64   `json:"id"`
	At       *string `json:"at"`
	Type     string  `json:"type"`
	Title    string  `json:"title"`
	Text     *string `json:"text"`
	Ticket   *string `json:"ticket"`
	PersonID *int64  `json:"person_id"`
	CaseID   *int64  `json:"case_id"`
}

type LogListOptions struct {
	PersonRef string // a person reference, "" for every log
	CaseID    *int64
	Type      string
	Limit     *int // nil reads 20; 0 lists all
	Location  *time.Location
	Warn      func(string)
}

type LogListResult struct {
	Entries   []LogEntryLine `json:"entries"`
	Total     int            `json:"total"`
	Truncated bool           `json:"truncated"`
}

// Log entries derived from sealed persons are always excluded.
func journalReadConds(personID, caseID *int64, entryType string) ([]string, []any) {
	conds := []string{unsealedJournalCondition("j")}
	args := []any{}
	if personID != nil {
		conds = append(conds, "(j.personne_id=? OR j.id IN (SELECT journal_id FROM journal_personne WHERE personne_id=?))")
		args = append(args, *personID, *personID)
	}
	if caseID != nil {
		conds = append(conds, "j.dossier_id=?")
		args = append(args, *caseID)
	}
	if entryType != "" {
		conds = append(conds, "j.type=?")
		args = append(args, entryType)
	}
	return conds, args
}

func (d *DB) LogList(ctx context.Context, opts LogListOptions) (LogListResult, string, error) {
	note := ""
	var personID *int64
	if opts.PersonRef != "" {
		person, resolutionNote, err := d.resolvePerson(ctx, opts.PersonRef)
		if err != nil {
			return LogListResult{}, "", err
		}
		note = resolutionNote
		pid := mustInt(person, "id")
		personID = &pid
	}
	conds, args := journalReadConds(personID, opts.CaseID, opts.Type)
	where := "WHERE " + strings.Join(conds, " AND ")
	limit := listLimitValue(opts.Limit, 20)
	result := LogListResult{Entries: []LogEntryLine{}}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c,
			"SELECT j.* FROM journal j "+where+" ORDER BY j.le DESC, j.id DESC LIMIT ?", append(args, limit)...)
		if err != nil {
			return err
		}
		for _, row := range rows {
			result.Entries = append(result.Entries, LogEntryLine{
				ID: mustInt(row, "id"), At: localPtr(rowString(row, "le"), opts.Location),
				Type: rowString(row, "type"), Title: rowString(row, "titre"), Text: textPtr(row, "texte"),
				Ticket: textPtr(row, "ticket"), PersonID: intPtr(row, "personne_id"), CaseID: intPtr(row, "dossier_id"),
			})
		}
		return nil
	})
	if err != nil {
		return LogListResult{}, "", err
	}
	info, err := d.ListCutoff(ctx, len(result.Entries), "journal j "+where, args, opts.Warn)
	if err != nil {
		return LogListResult{}, "", err
	}
	result.Total = info.Total
	result.Truncated = info.Truncated
	return result, note, nil
}
