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

type Connector struct {
	settings     settings
	client       *connectors.Client
	tr           *core.Translator
	owner        *ownerPhones
	historyChats map[string]map[string]any
}

// String redacts every connector field so logs never expose the URL, the phone or the token.
func (Connector) String() string { return "gmessages.Connector(source=" + Name + ")" }

func (c Connector) GoString() string { return c.String() }

func (c Connector) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, c.String()) }

func (c Connector) MarshalText() ([]byte, error) { return []byte(c.String()), nil }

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

func Register(registry *connectors.Registry, tr *core.Translator) error {
	return registry.RegisterWithCapabilities(Name, Open, (&Connector{}).Capabilities(), tr)
}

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

func (c *Connector) Rights(context.Context) (core.ConnectorRights, error) {
	return c.settings.rights(), nil
}

func (c *Connector) Owner(context.Context) (core.SourceAccount, error) {
	return c.ownerAccount(), nil
}

func (c *Connector) DraftOnly(context.Context) (bool, error) {
	return !c.settings.directSend, nil
}

func (c *Connector) phones() phoneReader {
	return phoneReader{defaultCountryCode: c.settings.defaultCountryCode}
}

// The route joins the configured URL: the token never goes to another host.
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

func (c *Connector) paginate(
	ctx context.Context, apiPath string, base url.Values, maxPages int, stop func(listPage) bool,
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
		if len(page.items) == 0 || (stop != nil && stop(page)) || !page.hasMore || page.nextCursor == "" || seen[page.nextCursor] {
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
	return c.listChatsUntil(ctx, folder, maxPages, nil)
}

func (c *Connector) listChatsUntil(
	ctx context.Context, folder string, maxPages int, stop func(listPage) bool,
) ([]map[string]any, bool, error) {
	return c.paginate(ctx, "/chats", url.Values{"folder": {folder}, "limit": {strconv.Itoa(pageSize)}}, maxPages, stop)
}

func (c *Connector) listMessages(
	ctx context.Context, convID string, maxPages, limit int, since, stopBefore string,
) ([]map[string]any, bool, error) {
	limit = min(max(limit, 1), maxPageSize)
	base := url.Values{"limit": {strconv.Itoa(limit)}}
	if since != "" {
		base.Set("since", since)
	}
	return c.paginate(ctx, "/chats/"+wire.QuotePath(convID)+"/messages", base, maxPages, func(page listPage) bool {
		return pagePassedCutoff(page.items, stopBefore)
	})
}

// Best effort: a token or limit failure is still the caller's.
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

// An external failure, or a phone that does not answer, only leaves a best-effort part unread.
// Any other failure stays fatal.
func isPlainFailure(err error) bool {
	ce, ok := err.(*core.ConnectorError) //nolint:errorlint // the adapter only returns this type
	return ok && (ce.Code == core.CodeExternal || core.IsPhoneCode(ce.Code))
}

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
