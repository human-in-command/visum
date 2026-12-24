package m365

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/human-in-command/visum/internal/core"
)

const (
	reactionMessages  = 10
	reactionLimitMark = "m365_reactions_403:"
	cursorNotes       = "notes"
	cursorLimits      = "limites_signalees" //nolint:misspell // stored name, shared with Python
)

type caughtUp struct {
	cursor chatCursor
	pages  int
	read   bool
}

func (p part) catchUp(ctx context.Context, ref string, seen chatCursor, maxPages int) (caughtUp, error) {
	gap := *seen.gap
	messages, pages, complete, err := p.readGap(ctx, ref, gap, maxPages)
	if endsPass(ctx, err) {
		return caughtUp{}, err
	}
	p.give(ref, messages)
	caught := caughtUp{cursor: chatCursor{at: seen.at, id: seen.id, gap: gap.after(messages, complete)}, pages: pages, read: len(messages) > 0}
	switch {
	case err == nil:
	case len(messages) == 0 && hasStatus(err, http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound):
		p.warn("msg.m365_connecteur.chat_backlog_dropped", core.StringParam("chat", shortRef(ref)), //nolint:misspell // catalogue key shared with Python
			core.StringParam("since", gap.Since), core.StringParam("before", gap.Before), core.StringParam("error", err.Error()))
		caught.cursor.gap = nil
	default:
		p.warnUnreadable("msg.m365_connecteur.chat_reread_failed_next_pass", "chat", shortRef(ref), err) //nolint:misspell // catalogue key shared with Python
	}
	return caught, nil
}

// Graph's `lt` filter is the only one on an instant: the bound is a millisecond later, so no message of that instant is missed.
func (p part) readGap(ctx context.Context, ref string, gap chatGap, maxPages int) (messages []graphChatMessage, pages int, complete bool, err error) {
	address := fmt.Sprintf("/me/chats/%s/messages?$top=%d&$orderby=createdDateTime%%20desc&$filter=createdDateTime%%20lt%%20%s",
		escapeID(ref), maxChatLimit, shiftMilliseconds(gap.Before, 1))
	read := p.firstChatPage
	for pages < maxPages {
		pages++
		page, next, err := read(ctx, address)
		if err != nil {
			return messages, pages, false, err
		}
		messages = append(messages, since(page, gap.Since, lastActivity)...)
		if next == "" || len(page) < maxChatLimit || !instant(page[len(page)-1].CreatedAt).After(instant(gap.Since)) {
			return messages, pages, true, nil
		}
		address, read = next, func(ctx context.Context, address string) ([]graphChatMessage, string, error) {
			return getPage[graphChatMessage](ctx, p.graph, address, nil)
		}
	}
	return messages, pages, false, nil
}

func (c *chatPass) readReactions(ctx context.Context) error {
	limits, _ := cursor[[]string](c.request.Cursors, cursorLimits)
	for _, ref := range c.request.ReactionChats {
		if c.graph.throttle.limited() {
			break
		}
		if slices.Contains(limits, reactionLimitMark+ref) {
			continue
		}
		run, err := c.chatMessages(ctx, ref, "", reactionMessages)
		if endsPass(ctx, err) {
			return err
		}
		if hasStatus(err, http.StatusNotFound) {
			c.unreadable[ref] = true
			c.found.IgnoredReactionChats = append(c.found.IgnoredReactionChats, ref)
			continue
		}
		if err != nil {
			c.warn("msg.m365_connecteur.reactions_not_reread", core.StringParam("chat", shortRef(ref)), //nolint:misspell // catalogue key shared with Python
				core.StringParam("error", err.Error()))
			if !hasStatus(err, http.StatusForbidden) {
				break
			}
			limits = append(limits, reactionLimitMark+ref)
			continue
		}
		c.giveReactions(ref, run.messages)
	}
	if len(limits) == 0 {
		return nil
	}
	return setCursor(c.found.Cursors, cursorLimits, limits)
}

// A chat with no message is still given: it was read.
func (c *chatPass) giveReactions(ref string, messages []graphChatMessage) {
	if len(messages) == 0 {
		c.found.Reactions = append(c.found.Reactions, core.SourceReactions{ChannelRef: ref, Reactions: []core.SourceReaction{}})
	}
	for _, message := range messages {
		if message.ID != "" {
			c.found.Reactions = append(c.found.Reactions,
				core.SourceReactions{ChannelRef: ref, MessageRef: message.ID, Reactions: message.reactions(c.owner)})
		}
	}
}

func collectNotes(ctx context.Context, p *pass, found *core.Collection) (bool, error) {
	if len(p.request.NoteChats) == 0 {
		return false, nil
	}
	n := part{p, found}
	seen, known := cursor[orderedMap[chatCursor]](p.request.Cursors, cursorNotes)
	for _, ref := range p.request.NoteChats {
		stand, wasRead := seen.get(ref)
		run, err := p.chatMessages(ctx, ref, stand.at, defaultChatLimit)
		if endsPass(ctx, err) {
			return false, err
		}
		if err != nil {
			return false, unreadableNotes(ref, err)
		}
		n.tell(run.warning)
		n.give(ref, run.messages)
		found.Channels = append(found.Channels, notesChannel(ref))
		if len(run.messages) > 0 {
			last := run.messages[len(run.messages)-1]
			stand, wasRead = stand.next(last.CreatedAt, last.ID, run.cut), true
		}
		if stand.gap != nil && run.cut == "" {
			caught, err := n.catchUp(ctx, ref, stand, maxChatPages)
			if err != nil {
				return false, err
			}
			stand = caught.cursor
		}
		if wasRead {
			seen.set(ref, stand)
		}
	}
	return !known, setCursor(found.Cursors, cursorNotes, &seen)
}

// The mark is what the health of the collection counts.
func unreadableNotes(ref string, err error) error {
	var failure *core.ConnectorError
	if !errors.As(err, &failure) {
		return err
	}
	named := *failure
	named.Reason = core.UnreadableChatMark + " " + shortRef(ref) + " : " + failure.Reason
	return &named
}
