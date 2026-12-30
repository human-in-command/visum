// Mattermost connector: identity, capabilities, registration, and port wiring.
package mattermost

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const (
	usersMePath    = "/users/me"
	maxAnswerBytes = 16 << 20
)

type ownerInfo struct {
	account  core.SourceAccount
	rawID    string
	username string
}

type Connector struct {
	env      connectors.Environment
	settings settings
	http     *connectors.Client
	tr       *core.Translator

	ownerMu sync.Mutex
	owner   *ownerInfo

	cacheMu  sync.Mutex
	users    map[string]mmUser
	channels map[string]mmChannel
}

var (
	_ core.ConnectorRead          = (*Connector)(nil)
	_ core.ConnectorWrite         = (*Connector)(nil)
	_ core.ConnectorSendMode      = (*Connector)(nil)
	_ core.ConnectorConversations = (*Connector)(nil)
	_ core.ConnectorHistoryChats  = (*Connector)(nil)
	_ core.ConnectorPlannedCalls  = (*Connector)(nil)
)

func (*Connector) String() string { return "mattermost.Connector(source=" + Name + ")" }

func (c *Connector) GoString() string { return c.String() }

func (c *Connector) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, c.String()) }

func (c *Connector) MarshalText() ([]byte, error) { return []byte(c.String()), nil }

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
	return &Connector{
		env:      env,
		settings: loaded,
		http:     client,
		tr:       env.Translator,
		users:    map[string]mmUser{},
		channels: map[string]mmChannel{},
	}, nil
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
		MentionsOwner:     true,
		RoutesByChannel:   true,
		PlainTextOnly:     true,
		MaxTextRunes:      MaxTextRunes,
		RefPrefix:         RefPrefix,
	}
}

func (c *Connector) Rights(_ context.Context) (core.ConnectorRights, error) {
	loaded, err := loadSettings(c.env)
	if err != nil {
		var ce *core.ConnectorError
		if errors.As(err, &ce) && ce.Code == core.CodeAuthRequired {
			return core.ConnectorRights{
				Valid:   false,
				Scopes:  []string{},
				Problem: ce.Reason,
			}, nil
		}
		return core.ConnectorRights{}, err
	}
	scopes := []string{"mattermost:read"}
	if loaded.directSend {
		scopes = append(scopes, "mattermost:write")
	}
	return core.ConnectorRights{
		Valid:  true,
		Scopes: scopes,
	}, nil
}

func (c *Connector) DraftOnly(context.Context) (bool, error) {
	return !c.settings.directSend, nil
}

func (c *Connector) Owner(ctx context.Context) (core.SourceAccount, error) {
	info, err := c.ownerDetails(ctx)
	if err != nil {
		return core.SourceAccount{}, err
	}
	return cloneOwner(info.account), nil
}

func (c *Connector) ownerDetails(ctx context.Context) (ownerInfo, error) {
	c.ownerMu.Lock()
	defer c.ownerMu.Unlock()
	if c.owner != nil {
		return *c.owner, nil
	}
	var u mmUser
	if err := c.getJSON(ctx, usersMePath, nil, &u); err != nil {
		return ownerInfo{}, err
	}
	id := strings.TrimSpace(u.ID)
	if !isValidID(id) {
		return ownerInfo{}, c.unreadableReply(http.MethodGet, usersMePath, http.StatusOK, false)
	}
	c.cacheUsers([]mmUser{u})
	email := strings.ToLower(strings.TrimSpace(u.Email))
	addrs := []string{}
	if email != "" {
		addrs = append(addrs, email)
	}
	ref := userRef(id)
	account := core.SourceAccount{
		AccountID:    ref,
		Name:         userDisplayName(u),
		Mail:         email,
		Addresses:    addrs,
		MessagingIDs: []string{ref},
	}
	info := ownerInfo{
		account:  account,
		rawID:    id,
		username: strings.TrimSpace(u.Username),
	}
	c.owner = &info
	return info, nil
}

func cloneOwner(owner core.SourceAccount) core.SourceAccount {
	owner.Addresses = slices.Clone(owner.Addresses)
	owner.MessagingIDs = slices.Clone(owner.MessagingIDs)
	return owner
}

func (c *Connector) cacheUsers(users []mmUser) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	if c.users == nil {
		c.users = map[string]mmUser{}
	}
	for _, u := range users {
		id := strings.TrimSpace(u.ID)
		if isValidID(id) {
			c.users[id] = u
		}
	}
}

func (c *Connector) cachedUser(id string) (mmUser, bool) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	u, ok := c.users[id]
	return u, ok
}

func (c *Connector) cacheChannels(channels []mmChannel) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	if c.channels == nil {
		c.channels = map[string]mmChannel{}
	}
	for _, ch := range channels {
		id := strings.TrimSpace(ch.ID)
		if isValidID(id) {
			c.channels[id] = ch
		}
	}
}

func (c *Connector) cachedChannel(id string) (mmChannel, bool) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	ch, ok := c.channels[id]
	return ch, ok
}

func (c *Connector) ReadMail(context.Context, string) (core.SourceMessage, error) {
	return core.SourceMessage{}, c.unsupported()
}

func (c *Connector) ListAttachments(context.Context, string) ([]core.SourceFile, error) {
	return nil, c.unsupported()
}

func (c *Connector) ReadAttachment(context.Context, core.AttachmentQuery) (core.AttachmentContent, error) {
	return core.AttachmentContent{}, c.unsupported()
}

func (c *Connector) unsupported() error {
	return &core.ConnectorError{
		Code:   core.CodeExternal,
		Reason: c.tr.M("msg.mattermost.unsupported"),
	}
}

func (c *Connector) invalidTarget(target string) error {
	truncated := wire.TruncateRunes(target, 80)
	return &core.ConnectorError{
		Code:   core.CodeExternal,
		Reason: c.tr.M("msg.mattermost.invalid_target", core.StringParam("target", truncated)),
	}
}
