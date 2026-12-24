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
	Type    string
	ID      int64
	AtLocal *string
	Excerpt string
	State   *string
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
	automatedIDs, _, err := d.SearchAutomatedIDs(ctx)
	if err != nil {
		return AboutResult{}, err
	}
	states, err := d.aboutStates(ctx, opts)
	if err != nil {
		return AboutResult{}, err
	}
	run := &aboutRun{
		db: d, opts: opts, subject: subject, said: said, scope: scope, answer: answer,
		automatedIDs: automatedIDs, states: states,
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
		// a key with a reach is not told the title of a sealed conversation
		query := "SELECT id, titre, type, espace_id FROM canal"
		if d.reach != nil {
			query += " WHERE " + unsealedChannelCondition("canal")
		}
		rows, qerr := rowMap(ctx, c, query)
		if qerr != nil {
			return qerr
		}
		for _, row := range rows {
			channel := aboutChannel{ID: mustInt(row, "id"), Title: textPtr(row, "titre"),
				Type: rowString(row, "type"), SpaceID: intPtr(row, "espace_id")}
			scope.channels[channel.ID] = channel
			if channel.Type != "agenda" && (opts.SpaceID == nil || (channel.SpaceID != nil && *channel.SpaceID == *opts.SpaceID)) {
				scope.visible[channel.ID] = true
			}
		}
		messages, qerr := rowMap(ctx, c, "SELECT id, canal_id FROM message")
		if qerr != nil {
			return qerr
		}
		for _, row := range messages {
			if !scope.visible[mustInt(row, "canal_id")] {
				scope.elsewhere[core.SearchKey{Table: "message", ID: mustInt(row, "id")}] = true
			}
		}
		return nil
	})
	return scope, err
}

func (d *DB) aboutStates(ctx context.Context, opts AboutOptions) (map[int64]string, error) {
	pairs, err := d.TriageList(ctx, TriageOptions{})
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
	states       map[int64]string
	personID     int64
}

func (r *aboutRun) sortedVisibleDesc() []int64 {
	ids := make([]int64, 0, len(r.scope.visible))
	for id := range r.scope.visible {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] > ids[j] })
	return ids
}
