// The Google Messages connector: its capabilities, the GET helper that carries the Bearer token, and the bounded cursor
// pagination of the chat and message lists. A list that cannot be read is an error, never an empty list.

package gmessages

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const (
	maxChatPages        = 5
	maxMessagePages     = 3
	maxLookupChatPages  = 2
	pageSize            = 50
	maxPageSize         = 200
	defaultReadChatSize = 20
	maxSeenPerChat      = 200
)

// Connector is the Google Messages adapter implementing the core connector ports.
type Connector struct {
	settings settings
	client   *connectors.Client
	tr       *core.Translator
	owner    *ownerPhones
	// historyChats is the metadata of the conversations the backfill listed, kept for the pages that follow.
	historyChats map[string]map[string]any
}

// String redacts every connector field so logs never expose the URL, the phone or the token.
func (Connector) String() string { return "gmessages.Connector(source=" + Name + ")" }

// GoString redacts every connector field under %#v formatting.
func (c Connector) GoString() string { return c.String() }

// Format redacts every connector field under all fmt verbs, including %+v and %#v.
func (c Connector) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, c.String()) }

// MarshalText redacts every connector field in structured encoding.
func (c Connector) MarshalText() ([]byte, error) { return []byte(c.String()), nil }

// Open constructs a Google Messages connector from the injected environment without making any network call.
func Open(env connectors.Environment) (core.ConnectorRead, error) {
	loaded, err := loadSettings(env)
	if err != nil {
		return nil, err
	}
	client, err := env.NewClient(connectors.ClientOptions{})
	if err != nil {
		return nil, err
	}
	return &Connector{settings: loaded, client: client, tr: env.Translator, owner: &ownerPhones{}}, nil
}

// Register adds the Google Messages connector to registry under Name.
func Register(registry *connectors.Registry, tr *core.Translator) error {
	return registry.RegisterWithCapabilities(Name, Open, (&Connector{}).Capabilities(), tr)
}

// Capabilities declares what the Google Messages adapter supports.
func (*Connector) Capabilities() core.ConnectorCapabilities {
	return core.ConnectorCapabilities{
		Source:            Name,
		Label:             Label,
		CanRead:           true,
		CanWrite:          true,
		CanSend:           true,
		SupportsPreflight: true,
		Chats:             true,
		RoutesByChannel:   true,
		PlainTextOnly:     true,
		MaxTextRunes:      MaxTextRunes,
		RefPrefix:         RefPrefix,
	}
}

// Rights reports the connection rights derived from settings, without any secret.
func (c *Connector) Rights(context.Context) (core.ConnectorRights, error) {
	return c.settings.rights(), nil
}

// Owner returns the numbers of the owner: the one of the settings and the SIM numbers the bridge told.
func (c *Connector) Owner(context.Context) (core.SourceAccount, error) {
	return c.ownerAccount(), nil
}

// DraftOnly reports whether direct sending is closed (`ENVOI != direct`).
func (c *Connector) DraftOnly(context.Context) (bool, error) {
	return !c.settings.directSend, nil
}

func (c *Connector) phones() phoneReader {
	return phoneReader{defaultCountryCode: c.settings.defaultCountryCode}
}

// get sends one GET to a route of the bridge. The route is joined to the configured URL, so the token never leaves for
// another host. Every reference in apiPath is already quoted by the caller.
func (c *Connector) get(
	ctx context.Context, apiPath string, params url.Values, maxBytes int64, accept string,
) (connectors.Request, *connectors.Response, error) {
	target := c.settings.baseURLText + "/" + strings.TrimLeft(apiPath, "/")
	if len(params) > 0 {
		target += "?" + params.Encode()
	}
	headers := http.Header{}
	if accept != "" {
		headers.Set("Accept", accept)
	}
	req := connectors.Request{
		Method:     http.MethodGet,
		URL:        target,
		Header:     headers,
		Credential: c.settings.credential,
		MaxBytes:   maxBytes,
	}
	resp, err := c.client.Do(ctx, req)
	return req, resp, phoneFailure(err, resp)
}

// getPage reads one page of a list. An answer that is not a list is unreadable, whatever its status.
func (c *Connector) getPage(ctx context.Context, apiPath string, params url.Values) (listPage, error) {
	req, resp, err := c.get(ctx, apiPath, params, 0, "application/json")
	if err != nil {
		return listPage{}, err
	}
	page, ok := parseList(resp.Body)
	if !ok {
		return listPage{}, c.client.UnreadableReply(req, resp.Status)
	}
	return page, nil
}

// getObject reads the `results` object of an answer; unreadable when it has none.
func (c *Connector) getObject(ctx context.Context, apiPath string) (map[string]any, error) {
	req, resp, err := c.get(ctx, apiPath, nil, 0, "application/json")
	if err != nil {
		return nil, err
	}
	obj, ok := parseObject(resp.Body)
	if !ok {
		return nil, c.client.UnreadableReply(req, resp.Status)
	}
	return obj, nil
}

// paginate follows the cursors of a list for at most maxPages pages (stopping early once a page passes stopBefore)
// and tells whether more was left. A page that fails, the second one included, fails the whole read.
func (c *Connector) paginate(
	ctx context.Context, apiPath string, base url.Values, maxPages int, stopBefore string,
) (items []map[string]any, truncated bool, err error) {
	seen := map[string]bool{}
	cursor := ""
	for pageNo := 0; pageNo < maxPages; pageNo++ {
		params := url.Values{}
		for key, values := range base {
			params[key] = append([]string(nil), values...)
		}
		if cursor != "" {
			params.Set("cursor", cursor)
		}
		page, pageErr := c.getPage(ctx, apiPath, params)
		if pageErr != nil {
			return nil, false, pageErr
		}
		items = append(items, page.items...)
		if len(page.items) == 0 || pagePassedCutoff(page.items, stopBefore) || !page.hasMore || page.nextCursor == "" || seen[page.nextCursor] {
			return items, false, nil
		}
		if pageNo+1 >= maxPages {
			return items, true, nil
		}
		seen[page.nextCursor] = true
		cursor = page.nextCursor
	}
	return items, false, nil
}

func pagePassedCutoff(items []map[string]any, stopBefore string) bool {
	if stopBefore == "" {
		return false
	}
	oldest := oldestInstant(items)
	return oldest != "" && oldest < stopBefore
}

func (c *Connector) listChats(ctx context.Context, folder string, maxPages int) ([]map[string]any, bool, error) {
	return c.paginate(ctx, "/chats", url.Values{"folder": {folder}, "limit": {strconv.Itoa(pageSize)}}, maxPages, "")
}

func (c *Connector) listMessages(
	ctx context.Context, convID string, maxPages, limit int, since, stopBefore string,
) ([]map[string]any, bool, error) {
	limit = min(max(limit, 1), maxPageSize)
	base := url.Values{"limit": {strconv.Itoa(limit)}}
	if since != "" {
		base.Set("since", since)
	}
	return c.paginate(ctx, "/chats/"+wire.QuotePath(convID)+"/messages", base, maxPages, stopBefore)
}

// chatMeta reads the chat of a conversation to give its messages their context. It is best effort: a failure that only
// tells that the chat could not be read leaves the messages without it, any other one (token, limit) is the caller's.
func (c *Connector) chatMeta(ctx context.Context, convID string) (map[string]any, error) {
	meta, err := c.getObject(ctx, "/chats/"+wire.QuotePath(convID))
	if err != nil {
		if isPlainFailure(err) {
			return nil, nil //nolint:nilnil // no chat context is a valid answer
		}
		return nil, err
	}
	return meta, nil
}

// isPlainFailure says that a failed read only tells that a best-effort part could not be read: an external failure, or
// a paired phone that does not answer, which leaves the same part unread. Any other failure stays fatal.
func isPlainFailure(err error) bool {
	ce, ok := err.(*core.ConnectorError) //nolint:errorlint // the adapter only returns this type
	return ok && (ce.Code == core.CodeExternal || core.IsPhoneCode(ce.Code))
}

// conversationID is the bare id of a conversation from `gm:<id>` or `<id>`; a phone number is no conversation, and no
// reference that cannot go in a path is accepted.
func conversationID(ref string) (string, bool) {
	id := withoutPrefix(ref)
	if id == "" || strings.HasPrefix(id, "+") || wire.HasUnsafeRefChars(id) {
		return "", false
	}
	return id, true
}

func (c *Connector) unsupported() error {
	return &core.ConnectorError{Code: core.CodeExternal, Reason: c.tr.T("msg.gmessages.unsupported")}
}

func (c *Connector) invalidTarget(target string) error {
	return &core.ConnectorError{
		Code:   core.CodeExternal,
		Reason: c.tr.T("msg.gmessages.invalid_target", core.StringParam("cible", wire.TruncateRunes(target, 80))), //nolint:misspell // locale parameter name shared with Python
	}
}

func (c *Connector) attachmentNotFound(id string) error {
	return &core.ConnectorError{
		Code:   core.CodeExternal,
		Status: http.StatusNotFound,
		Reason: c.tr.T("msg.gmessages.attachment_not_found", core.StringParam("id", wire.TruncateRunes(id, 80))),
	}
}

var (
	_ core.ConnectorRead         = (*Connector)(nil)
	_ core.ConnectorWrite        = (*Connector)(nil)
	_ core.ConnectorChatOpener   = (*Connector)(nil)
	_ core.ConnectorSendMode     = (*Connector)(nil)
	_ core.ConnectorHistoryChats = (*Connector)(nil)
	_ core.ConnectorHistoryBound = (*Connector)(nil)
)
