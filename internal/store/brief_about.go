// What decides is whether a text says the subject, never how close in meaning it is: the search only chooses which
// conversations to show when there are too many.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

var ErrAboutNothingToSay = errors.New("brief --about: no useful word in the subject")

type AboutOptions struct {
	NowISO     string
	Location   *time.Location
	Translator *core.Translator
	SpaceID    *int64
	Embedder   core.Embedder
	Model      string
}

type AboutMessage struct {
	ID      int64
	Author  string
	AtLocal string
	Excerpt string
}

type AboutCard struct {
	ID           int64
	Name         string
	Function     string
	Organization string
	SaidByOwner  string
}

type AboutPersonRef struct {
	ID   int64
	Name string
}

type AboutDiscussion struct {
	Conversation int64
	Title        *string
	Space        string
	State        string
	Uncertain    bool
	LastWord     string
	Messages     []AboutMessage
	ToDo         *string
	Ticket       *string
	Passage      *AboutMessage
}

type AboutAutomated struct {
	Author   string
	Messages int
	Last     int64
}

type AboutDecision struct {
	Decision string
	Label    string
	Source   string
	Reason   *string
}

type AboutMeeting struct {
	ID         int64
	Subject    *string
	StartLocal *string
	Cancelled  bool
	Decision   *AboutDecision
}

type AboutTrace struct {
	Type       string
	ID         int64
	AtLocal    *string
	Excerpt    string
	State      *string
	NoteAuthor *string
}

type AboutNearby struct {
	AboutMessage
	Title        *string
	Conversation int64
}

type AboutResult struct {
	Subject         string
	Person          *AboutCard
	People          []AboutPersonRef
	Discussions     []AboutDiscussion
	MoreDiscussions *string
	Automated       []AboutAutomated
	MoreAutomated   *string
	Meetings        []AboutMeeting
	MoreMeetings    *string
	Traces          []AboutTrace
	MoreTraces      *string
	Rules           []BriefRuleLine
	MoreRules       *string
	Found           bool
	CloseNames      []string
	Nearby          []AboutNearby
	SemanticOff     bool
	SemanticReason  *string
}

type aboutChannel struct {
	ID      int64
	Title   *string
	Type    string
	SpaceID *int64
}

type aboutScope struct {
	channels  map[int64]aboutChannel
	visible   map[int64]bool
	elsewhere map[core.SearchKey]bool
	total     int64
	counts    map[string]int64
}

func (d *DB) BriefAbout(ctx context.Context, text string, opts AboutOptions) (AboutResult, error) {
	subject := core.CleanSearchText(text)
	words := core.UsefulWords(subject)
	if len(words) == 0 {
		return AboutResult{}, ErrAboutNothingToSay
	}
	scope, err := d.aboutScope(ctx, words, opts)
	if err != nil {
		return AboutResult{}, err
	}
	said := core.AboutSaid(core.NewWeightedWordsOrdered(words, core.WordWeights(scope.counts, scope.total), true),
		core.CompositeNamePatterns(subject))
	answer, err := d.Search(ctx, SearchOptions{
		Query: subject, Types: []string{"message"}, Limit: core.AboutSearched, WithAutomated: true,
		Embedder: opts.Embedder, Model: opts.Model, Location: opts.Location, Exclude: scope.elsewhere,
	})
	if err != nil {
		return AboutResult{}, err
	}
	var people knownPeople
	automatedIDs, _, err := d.searchAutomatedIDs(ctx, &people)
	if err != nil {
		return AboutResult{}, err
	}
	states, err := d.aboutStates(ctx, opts, &people)
	if err != nil {
		return AboutResult{}, err
	}
	run := &aboutRun{
		db: d, opts: opts, subject: subject, said: said, scope: scope, answer: answer,
		automatedIDs: automatedIDs, states: states, known: people.ids,
	}
	var result AboutResult
	err = d.readConn(ctx, func(c *sql.Conn) error {
		run.ctx, run.c = ctx, c
		var rerr error
		result, rerr = run.read()
		return rerr
	})
	if err != nil {
		return AboutResult{}, err
	}
	if answer.Semantic == "unavailable" {
		result.SemanticOff, result.SemanticReason = true, answer.SemanticReason
	}
	return result, nil
}

func (d *DB) aboutScope(ctx context.Context, words []string, opts AboutOptions) (aboutScope, error) {
	scope := aboutScope{
		channels: map[int64]aboutChannel{}, visible: map[int64]bool{}, elsewhere: map[core.SearchKey]bool{},
		counts: map[string]int64{},
	}
	total, err := d.SearchMessageTotal(ctx)
	if err != nil {
		return scope, err
	}
	scope.total = total
	for _, word := range words {
		n, cerr := d.CountSearchWord(ctx, word)
		if cerr != nil {
			return scope, cerr
		}
		scope.counts[word] = n
	}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		hidden, qerr := aboutScopeChannels(ctx, c, opts.SpaceID, &scope)
		if qerr != nil {
			return qerr
		}
		return loadElsewhereMessages(ctx, c, hidden, scope.elsewhere)
	})
	return scope, err
}

func aboutScopeChannels(ctx context.Context, c *sql.Conn, spaceID *int64, scope *aboutScope) ([]int64, error) {
	rows, err := rowMap(ctx, c, "SELECT id, titre, type, espace_id, CASE WHEN "+
		unsealedChannelCondition("canal")+" THEN 1 ELSE 0 END AS unsealed FROM canal")
	if err != nil {
		return nil, err
	}
	hidden := []int64{}
	for _, row := range rows {
		id := mustInt(row, "id")
		if mustInt(row, "unsealed") == 0 {
			hidden = append(hidden, id)
			continue
		}
		channel := aboutChannel{ID: id, Title: textPtr(row, "titre"),
			Type: rowString(row, "type"), SpaceID: intPtr(row, "espace_id")}
		scope.channels[channel.ID] = channel
		if channel.Type != "agenda" && (spaceID == nil || (channel.SpaceID != nil && *channel.SpaceID == *spaceID)) {
			scope.visible[channel.ID] = true
		} else {
			hidden = append(hidden, id)
		}
	}
	return hidden, nil
}

func loadElsewhereMessages(ctx context.Context, c *sql.Conn, channels []int64,
	elsewhere map[core.SearchKey]bool) error {
	for _, chunk := range core.ChunkSlice(channels, 500) {
		if err := collectElsewhereChunk(ctx, c, chunk, elsewhere); err != nil {
			return err
		}
	}
	return nil
}

func collectElsewhereChunk(ctx context.Context, c *sql.Conn, chunk []int64,
	elsewhere map[core.SearchKey]bool) (err error) {
	rows, err := c.QueryContext(ctx,
		"SELECT id FROM message WHERE canal_id IN ("+placeHolders(len(chunk))+")", intArgs(chunk)...)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			err = errors.Join(err, cerr)
		}
	}()
	for rows.Next() {
		var id int64
		if scanErr := rows.Scan(&id); scanErr != nil {
			return scanErr
		}
		elsewhere[core.SearchKey{Table: "message", ID: id}] = true
	}
	return rows.Err()
}

func (d *DB) aboutStates(ctx context.Context, opts AboutOptions, people *knownPeople) (map[int64]string, error) {
	pairs, err := d.triageList(ctx, TriageOptions{}, people)
	if err != nil {
		return nil, err
	}
	view, err := d.conversationsView(ctx, pairs, ToHandleOptions{
		NowISO: opts.NowISO, Location: opts.Location, Translator: opts.Translator, Limit: len(pairs),
	}, false)
	if err != nil {
		return nil, err
	}
	states := map[int64]string{}
	for _, name := range []string{core.ConversationSectionToHandle, core.ConversationSectionFirstContacts,
		core.ConversationSectionToConfirm, core.ConversationSectionToRead} {
		for _, entry := range view.Sections[name] {
			if entry.Conversation != nil {
				states[*entry.Conversation] = entry.State
			}
		}
	}
	return states, nil
}

type aboutRun struct {
	ctx          context.Context
	c            *sql.Conn
	db           *DB
	opts         AboutOptions
	subject      string
	said         func(string) bool
	scope        aboutScope
	answer       SearchAnswer
	automatedIDs map[int64]bool
	known        map[int64]bool
	states       map[int64]string
	personID     int64
	resultRows   map[int64]map[string]any
	peopleLoaded bool
	peopleList   []core.AboutPerson
	peopleNames  map[int64]string
	spacesLoaded bool
	spaceNames   map[int64]string
}

func (r *aboutRun) sortedVisibleDesc() []int64 {
	ids := make([]int64, 0, len(r.scope.visible))
	for id := range r.scope.visible {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] > ids[j] })
	return ids
}
