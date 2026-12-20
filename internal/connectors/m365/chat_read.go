// The reads of one chat (ported from `_lire_brut`, `lire_chat` and `membres_chat` of
// `assistant/connecteurs/m365/connecteur.py`): its last messages, or those after an instant.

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
	maxChatLimit     = 50 // the largest page Graph gives
	maxChatPages     = 5  // for one chat, by pass
	maxMemberPages   = 5
)

// chatRun is what a read of a chat gave, the oldest first. cut is the instant of the oldest one read when the read
// stopped before where it had to go, and warning says why.
type chatRun struct {
	messages []graphChatMessage
	cut      string
	warning  string
}

// ReadChat reads the last messages of a chat, or those strictly after an instant. Graph counts fractions of a second: a
// message may come again when the instant is the one that was stored.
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

// normalized are the messages somebody wrote.
func normalized(messages []graphChatMessage, owner core.SourceAccount, channelRef string) []core.SourceMessage {
	out := []core.SourceMessage{}
	for _, message := range messages {
		if message.written() {
			out = append(out, message.message(owner, channelRef, ""))
		}
	}
	return out
}

// isBlankID says that an identifier names nothing, or the folder above in a path.
func isBlankID(id string) bool { return strings.Trim(id, ". ") == "" }

func blankChat() error {
	return &core.ConnectorError{Code: core.CodeExternal, Reason: "no chat is named: nothing was asked"}
}

// chatMessages reads the last messages of a chat. With after, it follows the pages while they hold new ones alone. A
// page shorter than asked is the last one: Graph sometimes gives the address of a next one that fails. A later page that
// meets a server error ends the read on what it has.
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
	run.messages = since(run.messages, after, createdAt)
	return run, nil
}

// firstChatPage asks for the fields it needs. Some chats refuse the choice of the fields, or fail on it: they are then
// read whole.
func (c *Connector) firstChatPage(ctx context.Context, address string) ([]graphChatMessage, string, error) {
	messages, next, err := getPage[graphChatMessage](ctx, c.graph, address+"&$select="+chatFields, nil)
	if hasStatus(err, http.StatusBadRequest, http.StatusInternalServerError) {
		return getPage[graphChatMessage](ctx, c.graph, address, nil)
	}
	return messages, next, err
}

func createdAt(message graphChatMessage) string { return message.CreatedAt }

// since keeps the messages whose instant is strictly after a bound, all of them without one, the oldest first.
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

// shortRef is what a warning quotes of a reference. The health of the collection recognizes a chat by it.
func shortRef(ref string) string { return wire.TruncateRunes(ref, 14) }
