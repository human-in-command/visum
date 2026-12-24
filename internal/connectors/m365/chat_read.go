package m365

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const (
	defaultChatLimit = 20
	maxChatLimit     = 50
	maxChatPages     = 5
	maxMemberPages   = 5
)

type chatRun struct {
	messages []graphChatMessage
	cut      string
	warning  string
}

// Graph counts fractions of a second: a message may come again at the stored instant.
func (c *Connector) ReadChat(ctx context.Context, query core.ChatQuery) ([]core.SourceMessage, error) {
	owner, err := c.Owner(ctx)
	if err != nil {
		return nil, err
	}
	run, err := c.chatMessages(ctx, query.Ref, query.After, cmp.Or(query.Limit, defaultChatLimit))
	if err != nil {
		return nil, err
	}
	return normalized(run.messages, owner, query.Ref), nil
}

// ChatMembers reads who is in a chat, at each call: a write relies on it.
func (c *Connector) ChatMembers(ctx context.Context, chatRef string) ([]core.SourcePerson, error) {
	if isBlankID(chatRef) {
		return nil, blankChat()
	}
	owner, err := c.Owner(ctx)
	if err != nil {
		return nil, err
	}
	members, _, err := getPages[graphMember](ctx, c.graph, "/chats/"+escapeID(chatRef)+"/members", maxMemberPages, nil)
	if err != nil {
		return nil, err
	}
	return people(members, owner), nil
}

func normalized(messages []graphChatMessage, owner core.SourceAccount, channelRef string) []core.SourceMessage {
	out := []core.SourceMessage{}
	for _, message := range messages {
		if message.written() {
			out = append(out, message.message(owner, channelRef, ""))
		}
	}
	return out
}

// A blank id, or the folder above in a path: it must not reach the URL.
func isBlankID(id string) bool { return strings.Trim(id, ". ") == "" }

func blankChat() error {
	return &core.ConnectorError{Code: core.CodeExternal, Reason: "no chat is named: nothing was asked"}
}

// A page shorter than asked is the last: Graph sometimes gives a next address that fails.
func (c *Connector) chatMessages(ctx context.Context, ref, after string, limit int) (chatRun, error) {
	if isBlankID(ref) {
		return chatRun{}, blankChat()
	}
	limit = min(max(limit, 1), maxChatLimit)
	read, next, err := c.firstChatPage(ctx, fmt.Sprintf("/me/chats/%s/messages?$top=%d&$orderby=createdDateTime%%20desc",
		escapeID(ref), limit))
	if err != nil {
		return chatRun{}, err
	}
	run, tr, short := chatRun{messages: read}, c.environment.Translator, core.StringParam("chat", shortRef(ref))
	for pages := 1; after != "" && next != "" && len(read) >= limit; pages++ {
		oldest := read[len(read)-1].CreatedAt
		if !instant(oldest).After(instant(after)) {
			break
		}
		count := core.IntParam("n", int64(len(run.messages)))
		if pages >= maxChatPages {
			run.cut, run.warning = oldest, tr.T("msg.m365_connecteur.chat_too_many", short, count) //nolint:misspell // catalogue key shared with Python
			break
		}
		read, next, err = getPage[graphChatMessage](ctx, c.graph, next, nil)
		if err != nil {
			if endsPass(ctx, err) || !isServerError(err) {
				return chatRun{}, err
			}
			run.cut = oldest
			run.warning = tr.T("msg.m365_connecteur.chat_page_unreadable", short, count, //nolint:misspell // catalogue key shared with Python
				core.IntParam("page", int64(pages+1)), core.StringParam("error", err.Error()))
			break
		}
		run.messages = append(run.messages, read...)
	}
	run.messages = since(run.messages, after, lastActivity)
	return run, nil
}

// Some chats refuse or fail on the choice of fields: they are read whole.
func (c *Connector) firstChatPage(ctx context.Context, address string) ([]graphChatMessage, string, error) {
	messages, next, err := getPage[graphChatMessage](ctx, c.graph, address+"&$select="+chatFields, nil)
	if hasStatus(err, http.StatusBadRequest, http.StatusInternalServerError) {
		return getPage[graphChatMessage](ctx, c.graph, address, nil)
	}
	return messages, next, err
}

func since(messages []graphChatMessage, after string, at func(graphChatMessage) string) []graphChatMessage {
	kept := []graphChatMessage{}
	for _, message := range messages {
		if after == "" || instant(at(message)).After(instant(after)) {
			kept = append(kept, message)
		}
	}
	slices.SortStableFunc(kept, func(a, b graphChatMessage) int {
		return instant(a.CreatedAt).Compare(instant(b.CreatedAt))
	})
	return kept
}

func isServerError(err error) bool {
	failure := asFailure(err)
	return failure != nil && failure.Status >= http.StatusInternalServerError
}

// The health of the collection recognizes a chat by it.
func shortRef(ref string) string { return wire.TruncateRunes(ref, 14) }
