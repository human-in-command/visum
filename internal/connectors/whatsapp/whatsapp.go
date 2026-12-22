// The WhatsApp (GOWA) connector: its capabilities, the read port, the HTTP helpers that carry the credential and the
// device header, and the bounded pagination of every list.

package whatsapp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const (
	maxChatPages             = 5
	maxMessagePages          = 3
	maxParticipantPages      = 5
	maxAttachmentSearchPages = 2
	defaultPageSize          = 100
	defaultReadChatLimit     = 20
	maxSeenPerChat           = 200
)

// Connector is the WhatsApp (GOWA) adapter implementing the core connector ports.
type Connector struct {
	settings settings
	client   *connectors.Client
	tr       *core.Translator
}

// String redacts every connector field so logs never expose URLs, device IDs, or credentials.
func (Connector) String() string { return "whatsapp.Connector(source=" + Name + ")" }

// GoString redacts every connector field under %#v formatting.
func (c Connector) GoString() string { return c.String() }

// Format redacts every connector field under all fmt verbs, including %+v and %#v.
func (c Connector) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, c.String()) }

// MarshalText redacts every connector field in structured encoding.
func (c Connector) MarshalText() ([]byte, error) { return []byte(c.String()), nil }

// Open constructs a WhatsApp connector from the injected environment without making any network call.
func Open(env connectors.Environment) (core.ConnectorRead, error) {
	loaded, err := loadSettings(env)
	if err != nil {
		return nil, err
	}
	client, err := env.NewClient(connectors.ClientOptions{})
	if err != nil {
		return nil, err
	}
	return &Connector{
		settings: loaded,
		client:   client,
		tr:       env.Translator,
	}, nil
}

// Register adds the WhatsApp connector to registry under Name.
func Register(registry *connectors.Registry, tr *core.Translator) error {
	return registry.RegisterWithCapabilities(Name, Open, (&Connector{}).Capabilities(), tr)
}

// Capabilities declares what the WhatsApp adapter supports.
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

// Rights reports the connection rights derived from settings without exposing any secret.
func (c *Connector) Rights(context.Context) (core.ConnectorRights, error) {
	return c.settings.rights(), nil
}

// Owner returns the owner phone and WhatsApp messaging identity derived from settings.
func (c *Connector) Owner(context.Context) (core.SourceAccount, error) {
	return c.settings.ownerAccount(), nil
}

// DraftOnly reports whether direct sending is closed (`ENVOI != direct`).
func (c *Connector) DraftOnly(context.Context) (bool, error) {
	return !c.settings.directSend, nil
}

// ReadChat returns the messages of one chat, oldest first, optionally filtered strictly after query.After.
func (c *Connector) ReadChat(ctx context.Context, query core.ChatQuery) ([]core.SourceMessage, error) {
	jid, ok := parseJIDFromRef(query.Ref, c.settings.defaultCountryCode)
	if !ok {
		return nil, c.invalidTarget(query.Ref)
	}
	if isIgnoredJID(jid) {
		return []core.SourceMessage{}, nil
	}
	limit := query.Limit
	if limit <= 0 {
		limit = defaultReadChatLimit
	}
	if limit > defaultPageSize {
		limit = defaultPageSize
	}
	rawMsgs, _, err := c.listRawMessages(ctx, jid, maxMessagePages, limit, query.After)
	if err != nil {
		return nil, err
	}
	msgs := normalizeMessages(rawMsgs, jid)
	if query.After != "" {
		if after := parseInstantISO(query.After); after != "" {
			filtered := make([]core.SourceMessage, 0, len(msgs))
			for _, msg := range msgs {
				if msg.ReceivedAt > after {
					filtered = append(filtered, msg)
				}
			}
			msgs = filtered
		}
	}
	if len(msgs) > limit {
		msgs = msgs[len(msgs)-limit:]
	}
	return msgs, nil
}

// ReadMail refuses mail reads because WhatsApp is a chat-only connector.
func (c *Connector) ReadMail(context.Context, string) (core.SourceMessage, error) {
	return core.SourceMessage{}, c.unsupported()
}

// ChatMembers returns the participants of a group chat or the owner and counterpart of a 1:1 chat.
func (c *Connector) ChatMembers(ctx context.Context, chatRef string) ([]core.SourcePerson, error) {
	jid, ok := parseJIDFromRef(chatRef, c.settings.defaultCountryCode)
	if !ok {
		return nil, c.invalidTarget(chatRef)
	}
	if isIgnoredJID(jid) {
		return []core.SourcePerson{}, nil
	}
	owner, hasOwner := c.settings.ownerMember()
	var ownerGroup []core.SourcePerson
	if hasOwner {
		ownerGroup = []core.SourcePerson{owner}
	}
	if chatType(jid) == core.ChannelTypeChat1a1 {
		return wire.MergePeople(ownerGroup, []core.SourcePerson{memberFromJID(jid, "", "")}), nil
	}
	members, err := c.listGroupParticipants(ctx, jid)
	if err != nil {
		return nil, err
	}
	return wire.MergePeople(ownerGroup, members), nil
}

func (c *Connector) doGet(
	ctx context.Context, apiPath string, params url.Values, maxBytes int64,
) (connectors.Request, *connectors.Response, error) {
	return c.doGetWithAccept(ctx, apiPath, params, maxBytes, "")
}

func (c *Connector) doGetJSON(
	ctx context.Context, apiPath string, params url.Values, maxBytes int64,
) (connectors.Request, *connectors.Response, error) {
	return c.doGetWithAccept(ctx, apiPath, params, maxBytes, "application/json")
}

func (c *Connector) doGetWithAccept(
	ctx context.Context, apiPath string, params url.Values, maxBytes int64, accept string,
) (connectors.Request, *connectors.Response, error) {
	targetURL := c.settings.baseURLText + "/" + strings.TrimLeft(apiPath, "/")
	if len(params) > 0 {
		targetURL += "?" + params.Encode()
	}
	return c.doGetAbsoluteWithAccept(ctx, targetURL, maxBytes, accept)
}

func (c *Connector) doGetAbsolute(
	ctx context.Context, targetURL string, maxBytes int64,
) (connectors.Request, *connectors.Response, error) {
	return c.doGetAbsoluteWithAccept(ctx, targetURL, maxBytes, "")
}

func (c *Connector) doGetAbsoluteWithAccept(
	ctx context.Context, targetURL string, maxBytes int64, accept string,
) (connectors.Request, *connectors.Response, error) {
	req := c.getRequest(targetURL, maxBytes, accept)
	resp, err := c.client.Do(ctx, req)
	return req, resp, err
}

// doGetDeviceJSON is doGetJSON for a path that names the device slot, a secret setting: an error tells the host only.
func (c *Connector) doGetDeviceJSON(
	ctx context.Context, apiPath string,
) (connectors.Request, *connectors.Response, error) {
	req := c.getRequest(c.settings.baseURLText+"/"+strings.TrimLeft(apiPath, "/"), 0, "application/json")
	req.HidePath = true
	resp, err := c.client.Do(ctx, req)
	return req, resp, err
}

// getRequest is a GET with the credential and the device header.
func (c *Connector) getRequest(targetURL string, maxBytes int64, accept string) connectors.Request {
	headers := http.Header{}
	if accept != "" {
		headers.Set("Accept", accept)
	}
	if c.settings.deviceID != "" {
		headers.Set("X-Device-Id", c.settings.deviceID)
	}
	return connectors.Request{
		Method:     http.MethodGet,
		URL:        targetURL,
		Header:     headers,
		Credential: c.settings.credential,
		MaxBytes:   maxBytes,
	}
}

func (c *Connector) doPostWrite(
	ctx context.Context, apiPath string, payload any, extraHeaders http.Header,
) (connectors.Request, *connectors.Response, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return connectors.Request{}, nil, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: "encode write payload",
		}
	}
	headers := extraHeaders.Clone()
	if headers == nil {
		headers = http.Header{}
	}
	if headers.Get("Accept") == "" {
		headers.Set("Accept", "application/json")
	}
	if c.settings.deviceID != "" {
		headers.Set("X-Device-Id", c.settings.deviceID)
	}
	req := connectors.Request{
		Method:      http.MethodPost,
		URL:         c.settings.baseURLText + "/" + strings.TrimLeft(apiPath, "/"),
		Header:      headers,
		Credential:  c.settings.credential,
		Body:        encoded,
		ContentType: "application/json",
	}
	resp, err := c.client.Do(ctx, req)
	return req, resp, err
}

func (c *Connector) listRawChats(ctx context.Context, maxPages int) ([]map[string]any, error) {
	items, _, err := c.paginateList(ctx, "/chats", nil, maxPages, defaultPageSize)
	return items, err
}

func (c *Connector) listRawMessages(
	ctx context.Context, chatJID string, maxPages, limit int, startTime string,
) ([]map[string]any, bool, error) {
	base := url.Values{}
	if startTime != "" {
		base.Set("start_time", startTime)
	}
	if limit < 1 {
		limit = 1
	}
	if limit > defaultPageSize {
		limit = defaultPageSize
	}
	return c.paginateList(ctx, "/chat/"+wire.QuotePath(chatJID)+"/messages", base, maxPages, limit)
}

func (c *Connector) listGroupParticipants(ctx context.Context, groupJID string) ([]core.SourcePerson, error) {
	base := url.Values{"group_id": {groupJID}}
	items, _, err := c.paginateList(ctx, "/group/participants", base, maxParticipantPages, defaultPageSize)
	if err != nil {
		return nil, err
	}
	members := make([]core.SourcePerson, 0, len(items))
	for _, item := range items {
		members = append(members, memberFromParticipant(item))
	}
	return members, nil
}

// paginateList reads the pages of a list. cut tells that the page bound stopped the read on a full page: the source
// may hold more. The bridge (GOWA) answers the messages of a chat newest first (`ORDER BY timestamp DESC, id DESC`),
// from start_time included, so what a cut leaves unread is older than what was read.
func (c *Connector) paginateList(
	ctx context.Context, apiPath string, baseParams url.Values, maxPages, pageSize int,
) (all []map[string]any, cut bool, err error) {
	offset := 0
	for range maxPages {
		params := url.Values{}
		maps.Copy(params, baseParams)
		params.Set("limit", strconv.Itoa(pageSize))
		params.Set("offset", strconv.Itoa(offset))
		req, resp, err := c.doGetJSON(ctx, apiPath, params, 0)
		if err != nil {
			return nil, false, err
		}
		if len(bytes.TrimSpace(resp.Body)) > 0 {
			if _, ok := wire.DecodeJSON(resp.Body); !ok {
				return nil, false, c.client.UnreadableReply(req, resp.Status)
			}
		}
		items, pag := extractResults(resp.Body)
		all = append(all, items...)
		if len(items) == 0 {
			return all, false, nil
		}
		offset += len(items)
		if pag != nil && pag.Total != nil && *pag.Total >= 0 && offset >= *pag.Total {
			return all, false, nil
		}
		if len(items) < pageSize {
			return all, false, nil
		}
	}
	return all, true, nil
}

func normalizeMessages(rawMsgs []map[string]any, chatJID string) []core.SourceMessage {
	msgs := make([]core.SourceMessage, 0, len(rawMsgs))
	for _, raw := range rawMsgs {
		if msg, ok := parseMessage(raw, chatJID); ok {
			msgs = append(msgs, msg)
		}
	}
	slices.SortStableFunc(msgs, func(a, b core.SourceMessage) int {
		return strings.Compare(a.ReceivedAt, b.ReceivedAt)
	})
	return msgs
}

func (c *Connector) unsupported() error {
	return &core.ConnectorError{
		Code:   core.CodeExternal,
		Reason: c.tr.T("msg.whatsapp.unsupported"),
	}
}

func (c *Connector) invalidTarget(target string) error {
	truncated := target
	if len(truncated) > 80 {
		truncated = wire.TruncateRunes(truncated, 80)
	}
	return &core.ConnectorError{
		Code:   core.CodeExternal,
		Reason: c.tr.T("msg.whatsapp.invalid_target", core.StringParam("cible", truncated)), //nolint:misspell // locale parameter name shared with Python
	}
}

func (c *Connector) attachmentNotFound(id string) error {
	return &core.ConnectorError{
		Code:   core.CodeExternal,
		Status: http.StatusNotFound,
		Reason: c.tr.T("msg.whatsapp.attachment_not_found", core.StringParam("id", id)),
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
