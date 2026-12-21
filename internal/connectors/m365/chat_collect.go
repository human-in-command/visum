// The chats of a pass (ported from `_collecter_chats` of `assistant/connecteurs/m365/connecteur.py`). One list gives the
// last message of every chat: only those that moved are read, then the ones the owner is talking in, then what previous
// passes left.

package m365

import (
	"context"
	"net/http"

	"github.com/human-in-command/visum/internal/core"
)

const (
	maxChatListPages = 30
	maxBacklogPages  = 20 // by pass, all chats together
	cursorChats      = "chats"
)

// chatPass reads the chats of one pass.
type chatPass struct {
	part
	initial    bool
	stored     orderedMap[chatCursor] // where the previous pass stopped
	next       orderedMap[chatCursor] // where this one does
	listed     map[string]graphChat
	given      map[string]bool // the chats whose channel was given
	unreadable map[string]bool // refused: told once by pass, and no concern of the health
}

// collectChats is the section of the chats.
func collectChats(ctx context.Context, p *pass, found *core.Collection) (bool, error) {
	chats, truncated, err := getPages[graphChat](ctx, p.graph, "/me/chats?$expand=lastMessagePreview,members&$top=50", maxChatListPages, nil)
	if err != nil {
		return false, err
	}
	stored, known := cursor[orderedMap[chatCursor]](p.request.Cursors, cursorChats)
	c := &chatPass{part: part{p, found}, initial: !known, stored: stored, next: stored.clone(),
		listed: map[string]graphChat{}, given: map[string]bool{}, unreadable: map[string]bool{}}
	if truncated {
		c.warn("msg.m365_connecteur.chats_truncated", core.IntParam("pages", maxChatListPages)) //nolint:misspell // catalogue key shared with Python
	}
	for _, chat := range chats {
		c.listed[chat.ID] = chat
	}
	for _, chat := range chats {
		if err := c.readMoved(ctx, chat); err != nil {
			return false, err
		}
	}
	for _, read := range []func(context.Context) error{c.readHot, c.readBacklogs, c.readReactions} {
		if err := read(ctx); err != nil {
			return false, err
		}
	}
	if len(c.unreadable) > 0 {
		c.warn("msg.m365_connecteur.chats_unreadable_403", core.IntParam("n", int64(len(c.unreadable)))) //nolint:misspell // catalogue key shared with Python
	}
	return c.initial, setCursor(found.Cursors, cursorChats, &c.next)
}

// readMoved reads a chat whose last message is not the one the cursor saw. On a first pass, that message alone is given,
// unless whole chats are asked for. A chat that is refused gives it too; one that fails keeps its cursor.
func (c *chatPass) readMoved(ctx context.Context, chat graphChat) error {
	last := chat.Last
	if chat.ID == "" || last == nil || last.CreatedAt == "" {
		return nil
	}
	seen, known := c.stored.get(chat.ID)
	if known && !instant(lastActivity(*last)).After(instant(seen.at)) {
		return nil
	}
	messages, cut, failed := []graphChatMessage{*last}, "", false
	if !c.initial || c.request.WholeChats {
		if !c.initial && !known {
			seen, known = chatCursor{at: startOfUnknownChat(&c.stored, last.CreatedAt, c.request.Now)}, true
		}
		run, err := c.chatMessages(ctx, chat.ID, seen.at, defaultChatLimit)
		switch {
		case endsPass(ctx, err):
			return err
		case err == nil:
			messages, cut = run.messages, run.cut
			c.tell(run.warning)
		case hasStatus(err, http.StatusForbidden):
			c.unreadable[chat.ID] = true
		default:
			failed = true
			key := "msg.m365_connecteur.chat_reread_failed_next_pass" //nolint:misspell // catalogue key shared with Python
			if c.initial {
				key = "msg.m365_connecteur.chat_reread_failed" //nolint:misspell // catalogue key shared with Python
			}
			c.warnUnreadable(key, "chat", shortRef(chat.ID), err)
		}
	}
	c.give(chat.ID, messages)
	c.found.Channels = append(c.found.Channels, chat.channel(c.owner))
	c.given[chat.ID] = true
	switch {
	case !failed:
		// The cursor holds the last activity too: an edit of the last message is what moved the chat, and leaving it
		// behind would read that chat again on every pass.
		c.next.set(chat.ID, seen.next(lastActivity(*last), last.ID, cut))
	case known:
		c.next.set(chat.ID, seen)
	}
	return nil
}

// readHot reads the chats the owner is talking in, even when the list shows nothing new.
func (c *chatPass) readHot(ctx context.Context) error {
	for _, ref := range c.request.HotChats {
		if c.given[ref] {
			continue
		}
		seen, _ := c.next.get(ref)
		run, err := c.chatMessages(ctx, ref, seen.at, defaultChatLimit)
		if endsPass(ctx, err) {
			return err
		}
		if err != nil {
			if hasStatus(err, http.StatusForbidden) {
				c.unreadable[ref] = true
			} else {
				c.warnUnreadable("msg.m365_connecteur.hot_chat_unreadable", "chat", shortRef(ref), err) //nolint:misspell // catalogue key shared with Python
			}
			continue
		}
		c.tell(run.warning)
		if len(run.messages) == 0 {
			continue
		}
		last := run.messages[len(run.messages)-1]
		c.give(ref, run.messages)
		c.next.set(ref, seen.next(lastActivity(last), last.ID, run.cut))
		if err := c.giveChannel(ctx, ref); err != nil {
			return err
		}
	}
	return nil
}

// readBacklogs reads what previous passes left. A gap opened by this pass waits for the next one.
func (c *chatPass) readBacklogs(ctx context.Context) error {
	left := []string{}
	for _, ref := range c.next.refs {
		before, now := c.stored.values[ref].gap, c.next.values[ref].gap
		if before != nil && now != nil && *before == *now {
			left = append(left, ref)
		}
	}
	budget := maxBacklogPages
	for _, ref := range left {
		if budget <= 0 || c.graph.throttle.limited() {
			break
		}
		caught, err := c.catchUp(ctx, ref, c.next.values[ref], min(budget, maxChatPages))
		if err != nil {
			return err
		}
		c.next.remove(ref) // set again as the last one: the others come first on the next pass
		c.next.set(ref, caught.cursor)
		budget -= caught.pages
		if caught.read && !c.given[ref] {
			if err := c.giveChannel(ctx, ref); err != nil {
				return err
			}
		}
	}
	return nil
}

// giveChannel gives the chat of a reference, read apart when the list did not hold it.
func (c *chatPass) giveChannel(ctx context.Context, ref string) error {
	chat, listed := c.listed[ref]
	if !listed {
		err := c.graph.get(ctx, "/me/chats/"+escapeID(ref)+"?$expand=members", nil, &chat)
		if endsPass(ctx, err) {
			return err
		}
		if err != nil {
			chat = graphChat{}
		}
		chat.ID = ref
	}
	c.found.Channels = append(c.found.Channels, chat.channel(c.owner))
	c.given[ref] = true
	return nil
}

// give adds the messages somebody wrote in a chat.
func (p part) give(ref string, messages []graphChatMessage) {
	p.found.Messages = append(p.found.Messages, normalized(messages, p.owner, ref)...)
}

// tell adds a warning that is already written, if there is one.
func (p part) tell(warning string) {
	if warning != "" {
		p.found.Warnings = append(p.found.Warnings, warning)
	}
}

// warnUnreadable warns with the mark the health of the collection counts, pass after pass.
func (p part) warnUnreadable(key, name, short string, err error) {
	p.warn(key, core.StringParam("mark", core.UnreadableChatMark), core.StringParam(name, short),
		core.StringParam("error", err.Error()))
}
