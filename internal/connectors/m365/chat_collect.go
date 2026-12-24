package m365

import (
	"context"
	"net/http"

	"github.com/human-in-command/visum/internal/core"
)

const (
	maxChatListPages = 30
	maxBacklogPages  = 20
	cursorChats      = "chats"
)

type chatPass struct {
	part
	initial    bool
	stored     orderedMap[chatCursor]
	next       orderedMap[chatCursor]
	listed     map[string]graphChat
	given      map[string]bool
	unreadable map[string]bool // told once per pass; not counted in the health
}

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
		// The cursor keeps the last activity: an edit moved the chat, and leaving it behind would re-read it on every pass.
		c.next.set(chat.ID, seen.next(lastActivity(*last), last.ID, cut))
	case known:
		c.next.set(chat.ID, seen)
	}
	return nil
}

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

func (p part) give(ref string, messages []graphChatMessage) {
	p.found.Messages = append(p.found.Messages, normalized(messages, p.owner, ref)...)
}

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
