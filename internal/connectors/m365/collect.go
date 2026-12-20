// One pass of collection (ported from `collecter` of `assistant/connecteurs/m365/connecteur.py`): the sections run one
// after the other, and one that fails gives nothing, keeps its cursor and does not stop the others.

package m365

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const sectionMails = "mails"

// pass is what the sections of one collection share.
type pass struct {
	*Connector
	request core.CollectRequest
	owner   core.SourceAccount
}

// section reads one part of the account into found, and says whether it was never read before. Its cursors are put in
// found too: they are kept only when it succeeds.
type section struct {
	name string
	read func(ctx context.Context, p *pass, found *core.Collection) (initial bool, err error)
}

// sections are those of a scope. The calendar, the chats, the team channels and the notes come with their own reads.
func sections(scope core.CollectScope) []section {
	if scope == core.CollectAll || scope == core.CollectWithoutTeams {
		return []section{{sectionMails, collectMails}}
	}
	return nil
}

// Collect runs one pass.
func (c *Connector) Collect(ctx context.Context, request core.CollectRequest) (core.Collection, error) {
	c.graph.throttled.Store(false) // a connector may serve several passes: the 429 of one says nothing of the next
	owner, err := c.Owner(ctx)
	if err != nil {
		return core.Collection{}, err
	}
	out := emptyCollection()
	out.Cursors = wire.CloneCursors(request.Cursors)
	dropNullCursors(out.Cursors)
	out.Cursors["v"] = json.RawMessage("1")
	current := &pass{Connector: c, request: request, owner: owner}
	run := sections(request.Scope)
	var first error
	for _, one := range run {
		found := emptyCollection()
		initial, err := one.read(ctx, current, &found)
		out.Warnings = append(out.Warnings, found.Warnings...)
		if endsPass(ctx, err) {
			return core.Collection{}, err
		}
		if err != nil {
			if first == nil {
				first = err
			}
			out.FailedSections = append(out.FailedSections, one.name)
			out.Warnings = append(out.Warnings, one.name+" : "+err.Error())
			continue
		}
		if initial {
			out.InitialSections = append(out.InitialSections, one.name)
		}
		merge(&out, found)
	}
	if first != nil && len(out.FailedSections) == len(run) {
		return core.Collection{}, first
	}
	out.Channels = uniqueChannels(out.Channels)
	slices.SortStableFunc(out.Messages, byReceivedAt)
	out.FirstPass = len(request.Cursors) == 0 || len(out.InitialSections) > 0
	return out, nil
}

func emptyCollection() core.Collection {
	return core.Collection{Channels: []core.SourceChannel{}, Messages: []core.SourceMessage{}, Events: []core.SourceEvent{},
		Reactions: []core.SourceReactions{}, ReadStates: []core.SourceReadState{}, Cursors: core.ConnectorCursors{},
		InitialSections: []string{}, FailedSections: []string{}, Warnings: []string{}}
}

// merge adds what a section found. A null cursor takes the stored one away.
func merge(out *core.Collection, found core.Collection) {
	out.Channels = append(out.Channels, found.Channels...)
	out.Messages = append(out.Messages, found.Messages...)
	for name, cursor := range found.Cursors {
		out.Cursors[name] = cursor
	}
	dropNullCursors(out.Cursors)
}

func dropNullCursors(cursors core.ConnectorCursors) {
	for name, cursor := range cursors {
		if len(cursor) == 0 || string(cursor) == "null" {
			delete(cursors, name)
		}
	}
}

// uniqueChannels keeps the first mention of each channel.
func uniqueChannels(channels []core.SourceChannel) []core.SourceChannel {
	seen := map[string]bool{}
	return slices.DeleteFunc(channels, func(channel core.SourceChannel) bool {
		known := seen[channel.Ref]
		seen[channel.Ref] = true
		return known
	})
}

// endsPass says that nothing more can be read: the caller gave up, or the owner has to sign in again.
func endsPass(ctx context.Context, err error) bool {
	if err == nil {
		return false
	}
	var failure *core.ConnectorError
	return ctx.Err() != nil || errors.As(err, &failure) && failure.Code == core.CodeAuthRequired
}

// cursor decodes one stored cursor. One that cannot be read is an absent one: its section starts again.
func cursor[T any](cursors core.ConnectorCursors, name string) (value T, stored bool) {
	raw := cursors[name]
	if len(raw) == 0 || string(raw) == "null" {
		return value, false
	}
	var read T
	if json.Unmarshal(raw, &read) != nil {
		return value, false
	}
	return read, true
}

// setCursor encodes a cursor, as the store keeps it.
func setCursor(cursors core.ConnectorCursors, name string, value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return &core.ConnectorError{Code: core.CodeExternal, Reason: "the cursor “" + name + "” could not be encoded"}
	}
	cursors[name] = encoded
	return nil
}
