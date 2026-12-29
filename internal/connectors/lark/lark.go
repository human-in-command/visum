// Lark (Feishu) messaging connector: identity, capabilities, registration and shared helpers.
package lark

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const (
	userInfoPath = "/open-apis/authen/v1/user_info"

	maxAnswerBytes = 32 << 20
)

type ownerCache struct {
	mu    sync.Mutex
	owner *core.SourceAccount
}

type chatModeCache struct {
	mu    sync.Mutex
	modes map[string]string
}

func (m *chatModeCache) get(chatID string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	mode, ok := m.modes[chatID]
	return mode, ok
}

func (m *chatModeCache) set(chatID, mode string) {
	if chatID == "" || mode == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.modes == nil {
		m.modes = map[string]string{}
	}
	m.modes[chatID] = mode
}

type Connector struct {
	environment connectors.Environment
	settings    settings
	tokens      *connectors.TokenKeeper
	api         *apiClient
	tr          *core.Translator
	owner       *ownerCache
	chatModes   *chatModeCache
	listen      func(network, address string) (net.Listener, error)
}

func (Connector) String() string { return "lark.Connector(source=" + Name + ")" }

func (c Connector) GoString() string { return c.String() }

func (c Connector) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, c.String()) }

func (c Connector) MarshalText() ([]byte, error) { return []byte(c.String()), nil }

func Register(registry *connectors.Registry, tr *core.Translator) error {
	return registry.RegisterWithCapabilities(Name, Open, (&Connector{}).Capabilities(), tr)
}

func Open(env connectors.Environment) (core.ConnectorRead, error) {
	loaded, err := loadSettings(env)
	if err != nil {
		return nil, err
	}
	client, err := env.NewClient(connectors.ClientOptions{
		MaxBytes: maxAnswerBytes,
		Retry:    connectors.DefaultReadRetry(),
	})
	if err != nil {
		return nil, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: "connector “" + Name + "”: " + err.Error(),
		}
	}
	tokens, err := env.NewTokenKeeper(
		Name,
		env.Translator.M("msg.lark.not_connected"),
		renewer{environment: env, settings: loaded, http: client}.renew,
	)
	if err != nil {
		return nil, err
	}
	return &Connector{
		environment: env,
		settings:    loaded,
		tokens:      tokens,
		api: &apiClient{
			http:     client,
			tokens:   tokens,
			settings: loaded,
			tr:       env.Translator,
		},
		tr:        env.Translator,
		owner:     &ownerCache{},
		chatModes: &chatModeCache{},
	}, nil
}

func (*Connector) Capabilities() core.ConnectorCapabilities {
	return core.ConnectorCapabilities{
		Source:              Name,
		Label:               Label,
		CanRead:             true,
		CanWrite:            true,
		CanSend:             true,
		SupportsPreflight:   true,
		SupportsAttachments: true,
		Chats:               true,
		MentionsOwner:       true,
		RoutesByChannel:     true,
		PlainTextOnly:       true,
		MaxTextRunes:        MaxTextRunes,
		RefPrefix:           RefPrefix,
	}
}

func (c *Connector) Rights(ctx context.Context) (core.ConnectorRights, error) {
	token, err := c.tokens.Token(ctx)
	var failure *core.ConnectorError
	if errors.As(err, &failure) && failure.Code == core.CodeAuthRequired {
		return core.ConnectorRights{Scopes: []string{}, Problem: failure.Reason}, nil
	}
	if err != nil {
		return core.ConnectorRights{}, err
	}
	return tokenRights(token, c.environment), nil
}

func (c *Connector) DraftOnly(context.Context) (bool, error) {
	return !c.settings.directSend, nil
}

func (c *Connector) Owner(ctx context.Context) (core.SourceAccount, error) {
	c.owner.mu.Lock()
	defer c.owner.mu.Unlock()
	if c.owner.owner == nil {
		owner, err := c.readOwner(ctx)
		if err != nil {
			return core.SourceAccount{}, err
		}
		c.owner.owner = &owner
	}
	return cloneOwner(*c.owner.owner), nil
}

func (c *Connector) readOwner(ctx context.Context) (core.SourceAccount, error) {
	var info struct {
		Name            string `json:"name"`
		EnName          string `json:"en_name"`
		OpenID          string `json:"open_id"`
		Email           string `json:"email"`
		EnterpriseEmail string `json:"enterprise_email"`
	}
	if err := c.api.getJSON(ctx, userInfoPath, nil, &info); err != nil {
		return core.SourceAccount{}, err
	}
	openID := strings.TrimSpace(info.OpenID)
	if !isValidID(openID) {
		return core.SourceAccount{}, c.api.unreadableReply(http.MethodGet, userInfoPath, http.StatusOK, false)
	}
	email := strings.ToLower(strings.TrimSpace(info.Email))
	enterprise := strings.ToLower(strings.TrimSpace(info.EnterpriseEmail))
	primary := cmp.Or(email, enterprise)
	addresses := []string{}
	for _, addr := range []string{email, enterprise} {
		if addr != "" && !slices.Contains(addresses, addr) {
			addresses = append(addresses, addr)
		}
	}
	return core.SourceAccount{
		Name:         cmp.Or(strings.TrimSpace(info.Name), strings.TrimSpace(info.EnName)),
		Mail:         primary,
		Addresses:    addresses,
		MessagingIDs: []string{RefPrefix + ":" + openID},
	}, nil
}

func (c *Connector) forgetOwner() {
	c.owner.mu.Lock()
	c.owner.owner = nil
	c.owner.mu.Unlock()
}

func cloneOwner(owner core.SourceAccount) core.SourceAccount {
	owner.Addresses = slices.Clone(owner.Addresses)
	owner.MessagingIDs = slices.Clone(owner.MessagingIDs)
	return owner
}

func ownerOpenIDFromAccount(owner core.SourceAccount) string {
	for _, mid := range owner.MessagingIDs {
		if id, ok := stripRefPrefix(mid); ok {
			return id
		}
	}
	return ""
}

func (c *Connector) ReadMail(context.Context, string) (core.SourceMessage, error) {
	return core.SourceMessage{}, c.unsupported()
}

func (c *Connector) unsupported() error {
	return &core.ConnectorError{
		Code:   core.CodeExternal,
		Reason: c.tr.T("msg.lark.unsupported"),
	}
}

func (c *Connector) invalidTarget(target string) error {
	truncated := wire.TruncateRunes(target, 80)
	return &core.ConnectorError{
		Code:   core.CodeExternal,
		Reason: c.tr.T("msg.lark.invalid_target", core.StringParam("target", truncated)),
	}
}

func (c *Connector) attachmentNotFound(id string) error {
	return &core.ConnectorError{
		Code:   codeNotFound,
		Status: http.StatusNotFound,
		Reason: c.tr.T("msg.lark.attachment_not_found", core.StringParam("id", wire.TruncateRunes(id, 80))),
	}
}

var (
	_ core.ConnectorRead          = (*Connector)(nil)
	_ core.ConnectorWrite         = (*Connector)(nil)
	_ core.ConnectorSendMode      = (*Connector)(nil)
	_ core.ConnectorSignIn        = (*Connector)(nil)
	_ core.ConnectorConversations = (*Connector)(nil)
	_ core.ConnectorHistoryChats  = (*Connector)(nil)
	_ core.ConnectorPlannedCalls  = (*Connector)(nil)
)
