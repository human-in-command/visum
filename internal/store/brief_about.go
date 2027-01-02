// What decides is whether a text says the subject, never how close in meaning it is: the search only chooses which
// conversations to show when there are too many.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"sort"
	"strings"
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
	channels    map[int64]aboutChannel
	visible     map[int64]bool
	searchScope *SearchScope
	total       int64
	counts      map[string]int64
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
		Embedder: opts.Embedder, Model: opts.Model, Location: opts.Location, Scope: scope.searchScope,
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
		channels: map[int64]aboutChannel{}, visible: map[int64]bool{}, counts: map[string]int64{},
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
		scope.searchScope = newHiddenChannelsScope(hidden, scope.visible)
		return nil
	})
	return scope, err
}

func aboutScopeChannels(ctx context.Context, c *sql.Conn, spaceID *int64, scope *aboutScope) (map[int64]bool, error) {
	rows, err := rowMap(ctx, c, "SELECT id, titre, type, espace_id, CASE WHEN "+
		unsealedChannelCondition("canal")+" THEN 1 ELSE 0 END AS unsealed FROM canal")
	if err != nil {
		return nil, err
	}
	hidden := map[int64]bool{}
	for _, row := range rows {
		id := mustInt(row, "id")
		if mustInt(row, "unsealed") == 0 {
			hidden[id] = true
			continue
		}
		channel := aboutChannel{ID: id, Title: textPtr(row, "titre"),
			Type: rowString(row, "type"), SpaceID: intPtr(row, "espace_id")}
		scope.channels[channel.ID] = channel
		if channel.Type != "agenda" && (spaceID == nil || (channel.SpaceID != nil && *channel.SpaceID == *spaceID)) {
			scope.visible[channel.ID] = true
		} else {
			hidden[id] = true
		}
	}
	return hidden, nil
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

func newHiddenChannelsScope(hidden, visible map[int64]bool) *SearchScope {
	if len(hidden) == 0 {
		return nil
	}
	return &SearchScope{kind: searchScopeHiddenChannels, channels: hidden, visible: visible}
}

func hiddenChannelsSmallExcludeOnConn(ctx context.Context, c *sql.Conn,
	scope *SearchScope) (bool, map[int64]bool, error) {
	if len(scope.channels) == 0 {
		return true, nil, nil
	}
	if len(scope.channels) > len(scope.visible) {
		return false, nil, nil
	}
	ids, err := messagesInChannelsOnConn(ctx, c, sortedMapIDs(scope.channels))
	return true, ids, err
}

func messagesInChannelsOnConn(ctx context.Context, c *sql.Conn, channels []int64) (map[int64]bool, error) {
	out := map[int64]bool{}
	for _, chunk := range core.ChunkSlice(channels, searchScopeSQLFilterLimit) {
		part, err := searchIDSet(ctx, c,
			"SELECT id FROM message WHERE canal_id IN ("+placeHolders(len(chunk))+")", intArgs(chunk)...)
		if err != nil {
			return nil, err
		}
		for id := range part {
			out[id] = true
		}
	}
	return out, nil
}

func scopeChannelPredicateOnConn(ctx context.Context, c *sql.Conn, ids []int64) (string, []any, error) {
	if len(ids) <= searchScopeSQLFilterLimit {
		return placeHolders(len(ids)), intArgs(ids), nil
	}
	if _, err := c.ExecContext(ctx,
		"CREATE TEMP TABLE IF NOT EXISTS visum_scope_channel (id INTEGER PRIMARY KEY)"); err != nil {
		return "", nil, err
	}
	if _, err := c.ExecContext(ctx, "DELETE FROM "+scopeChannelTable); err != nil {
		return "", nil, err
	}
	for _, chunk := range core.ChunkSlice(ids, searchScopeSQLFilterLimit) {
		rows := strings.Repeat("(?),", len(chunk)-1) + "(?)"
		if _, err := c.ExecContext(ctx,
			"INSERT OR IGNORE INTO "+scopeChannelTable+" (id) VALUES "+rows, intArgs(chunk)...); err != nil {
			return "", nil, err
		}
	}
	return "SELECT id FROM " + scopeChannelTable, nil, nil
}

func prepareScopeEmbeddingFilterOnConn(ctx context.Context, c *sql.Conn, scope *SearchScope) (string, []any, error) {
	switch scope.kind {
	case searchScopeBriefSpace:
		return briefSpaceEmbeddingExclusionSQL(), []any{scope.spaceID}, nil
	case searchScopeFilterChannels:
		if len(scope.channels) == 0 {
			return " AND NOT (objet_table='message' AND EXISTS (SELECT 1 FROM message scm WHERE scm.id=objet_id))", nil, nil
		}
		inList, args, err := scopeChannelPredicateOnConn(ctx, c, sortedMapIDs(scope.channels))
		if err != nil {
			return "", nil, err
		}
		return " AND NOT (objet_table='message' AND EXISTS (SELECT 1 FROM message scm WHERE scm.id=objet_id " +
			"AND (scm.canal_id IS NULL OR scm.canal_id NOT IN (" + inList + "))))", args, nil
	case searchScopeHiddenChannels:
		return prepareHiddenEmbeddingFilterOnConn(ctx, c, scope)
	default:
		return "", nil, nil
	}
}

func prepareHiddenEmbeddingFilterOnConn(ctx context.Context, c *sql.Conn,
	scope *SearchScope) (string, []any, error) {
	if len(scope.channels) == 0 {
		return "", nil, nil
	}
	if len(scope.channels) <= len(scope.visible) || len(scope.visible) == 0 {
		inList, args, err := scopeChannelPredicateOnConn(ctx, c, sortedMapIDs(scope.channels))
		if err != nil {
			return "", nil, err
		}
		return " AND NOT (objet_table='message' AND EXISTS (" +
			"SELECT 1 FROM message scm WHERE scm.id=objet_id AND scm.canal_id IN (" + inList + ")))", args, nil
	}
	inList, args, err := scopeChannelPredicateOnConn(ctx, c, sortedMapIDs(scope.visible))
	if err != nil {
		return "", nil, err
	}
	return " AND NOT (objet_table='message' AND EXISTS (SELECT 1 FROM message scm JOIN canal scc ON scc.id=scm.canal_id " +
		"WHERE scm.id=objet_id AND scm.canal_id NOT IN (" + inList + ")))", args, nil
}

func sortedMapIDs(set map[int64]bool) []int64 {
	ids := make([]int64, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func (r *aboutRun) sortedVisibleDesc() []int64 {
	ids := make([]int64, 0, len(r.scope.visible))
	for id := range r.scope.visible {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] > ids[j] })
	return ids
}
