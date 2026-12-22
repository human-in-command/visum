// The SMS Gateway connector: capabilities, Basic-authenticated GET helper, and bounded offset pagination over
// `GET /inbox`. A 200 answer that cannot be decoded as an inbox list is always an error, never an empty inbox.

package smsgateway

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
	pageSize             = 100
	maxPages             = 10
	maxLookupPages       = 5
	defaultInitialLimit  = 50
	maxInitialLimit      = 500
	defaultReadChatLimit = 20
	maxReadChatLimit     = 500
	defaultAttachMax     = int64(25 << 20)
	inboxChannel         = "inbox" // the channel of a gap: the gateway has one inbox for every number
)

// Connector is the Android SMS Gateway adapter implementing the core connector ports.
type Connector struct {
	settings settings
	client   *connectors.Client
	tr       *core.Translator
	stats    *callStats
}

// String redacts every connector field so logs never expose the URL, user, password or phone.
func (Connector) String() string { return "smsgateway.Connector(source=" + Name + ")" }

// GoString redacts every connector field under %#v formatting.
func (c Connector) GoString() string { return c.String() }

// Format redacts every connector field under all fmt verbs, including %+v and %#v.
func (c Connector) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, c.String()) }

// MarshalText redacts every connector field in structured encoding.
func (c Connector) MarshalText() ([]byte, error) { return []byte(c.String()), nil }

// Open constructs an SMS Gateway connector from the injected environment without making any network call.
func Open(env connectors.Environment) (core.ConnectorRead, error) {
	loaded, err := loadSettings(env)
	if err != nil {
		return nil, err
	}
	client, err := env.NewClient(connectors.ClientOptions{})
	if err != nil {
		return nil, err
	}
	return &Connector{settings: loaded, client: client, tr: env.Translator, stats: &callStats{}}, nil
}

// Register adds the SMS Gateway connector to registry under Name.
func Register(registry *connectors.Registry, tr *core.Translator) error {
	return registry.RegisterWithCapabilities(Name, Open, (&Connector{}).Capabilities(), tr)
}

// Capabilities declares what the SMS Gateway adapter supports.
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

// Owner returns the configured E.164 phone number of the gateway owner.
func (c *Connector) Owner(context.Context) (core.SourceAccount, error) {
	return c.settings.ownerAccount(), nil
}

// DraftOnly reports whether direct sending is closed (`ENVOI != direct`).
func (c *Connector) DraftOnly(context.Context) (bool, error) {
	return !c.settings.directSend, nil
}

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
	c.stats.countRequest()
	resp, err := c.client.Do(ctx, req)
	return req, resp, err
}

func (c *Connector) inboxPage(
	ctx context.Context, limit, offset int, since string,
) ([]map[string]any, int, error) {
	params := url.Values{
		"limit":              {strconv.Itoa(limit)},
		"offset":             {strconv.Itoa(offset)},
		"includeAttachments": {"true"},
	}
	if since != "" {
		params.Set("from", since)
	}
	req, resp, err := c.get(ctx, "/inbox", params, 0, "application/json")
	if err != nil {
		return nil, 0, err
	}
	items, rawCount, ok := parseInboxItems(resp.Body)
	if !ok {
		return nil, 0, c.client.UnreadableReply(req, resp.Status)
	}
	return items, rawCount, nil
}

// listInbox reads bounded `GET /inbox` pages (`bound == 0` reads up to pageLimit * pageSize). cut tells that the page
// bound stopped the read on a full page: the gateway may hold more. The gateway answers newest first (`ORDER BY
// createdAt DESC, id DESC`), from `from` included, so what a cut leaves unread is older than what was read.
func (c *Connector) listInbox(
	ctx context.Context, since string, bound, pageLimit int,
) (all []map[string]any, cut bool, err error) {
	offset := 0
	for page := 0; page < pageLimit; page++ {
		want := pageSize
		if bound > 0 {
			want = min(pageSize, max(bound-len(all), 0))
			if want <= 0 {
				return all, false, nil
			}
		}
		items, rawCount, err := c.inboxPage(ctx, want, offset, since)
		if err != nil {
			return nil, false, err
		}
		all = append(all, items...)
		if rawCount < want {
			return all, false, nil
		}
		offset += rawCount
	}
	return all, true, nil
}

func (c *Connector) phoneNumber(raw string) (string, bool) {
	return core.TryNormalizePhoneNumber(strings.TrimSpace(raw), nil, c.settings.defaultCountryCode)
}

func (c *Connector) phoneTarget(ref string) (string, bool) {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return "", false
	}
	if phone, ok := c.phoneNumber(withoutPrefix(trimmed)); ok {
		return phone, true
	}
	return c.phoneNumber(trimmed)
}

func (c *Connector) unsupported() error {
	return &core.ConnectorError{Code: core.CodeExternal, Reason: c.tr.T("msg.sms_gateway.unsupported")}
}

func (c *Connector) invalidTarget(target string) error {
	return &core.ConnectorError{
		Code:   core.CodeExternal,
		Reason: c.tr.T("msg.sms_gateway.invalid_target", core.StringParam("cible", wire.TruncateRunes(target, 80))), //nolint:misspell // locale parameter name shared with Python
	}
}

func (c *Connector) attachmentNotFound() error {
	return &core.ConnectorError{
		Code:   core.CodeExternal,
		Status: http.StatusNotFound,
		Reason: c.tr.T("msg.sms_gateway.unsupported"),
	}
}

var (
	_ core.ConnectorRead       = (*Connector)(nil)
	_ core.ConnectorWrite      = (*Connector)(nil)
	_ core.ConnectorChatOpener = (*Connector)(nil)
	_ core.ConnectorSendMode   = (*Connector)(nil)
)
