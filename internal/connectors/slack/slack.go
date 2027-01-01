// Slack connector: identity, capabilities, registration, and port wiring.
package slack

import (
	"cmp"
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
	authTestMethod = "auth.test"
	maxAnswerBytes = 16 << 20
)

type ownerInfo struct {
	account core.SourceAccount
	rawID   string
}

type authTestReply struct {
	slackReply
	UserID string `json:"user_id"`
	User   string `json:"user"`
}

type Connector struct {
	env      connectors.Environment
	settings settings
	http     *connectors.Client
	tr       *core.Translator

	ownerMu sync.Mutex
	owner   *ownerInfo

	cacheMu  sync.Mutex
	users    map[string]slackUser
	channels map[string]slackChannel
}

var (
	_ core.ConnectorRead          = (*Connector)(nil)
	_ core.ConnectorWrite         = (*Connector)(nil)
	_ core.ConnectorSendMode      = (*Connector)(nil)
	_ core.ConnectorConversations = (*Connector)(nil)
	_ core.ConnectorHistoryChats  = (*Connector)(nil)
	_ core.ConnectorPlannedCalls  = (*Connector)(nil)
)

func (*Connector) String() string { return "slack.Connector(source=" + Name + ")" }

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
		users:    map[string]slackUser{},
		channels: map[string]slackChannel{},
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
	scopes := []string{"slack:read"}
	if loaded.directSend {
		scopes = append(scopes, "slack:write")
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
	var reply authTestReply
	if err := c.getJSON(ctx, authTestMethod, nil, &reply); err != nil {
		return ownerInfo{}, err
	}
	id := strings.TrimSpace(reply.UserID)
	if !isValidID(id) {
		return ownerInfo{}, c.unreadableReply(authTestMethod, http.StatusOK, false)
	}
	ref := userRef(id)
	info := ownerInfo{
		account: core.SourceAccount{
			AccountID:    ref,
			Name:         cmp.Or(strings.TrimSpace(reply.User), id),
			Mail:         "",
			Addresses:    []string{},
			MessagingIDs: []string{ref},
		},
		rawID: id,
	}
	c.owner = &info
	return info, nil
}

func cloneOwner(owner core.SourceAccount) core.SourceAccount {
	owner.Addresses = slices.Clone(owner.Addresses)
	owner.MessagingIDs = slices.Clone(owner.MessagingIDs)
	return owner
}

func (c *Connector) cacheUsers(users ...slackUser) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	for _, u := range users {
		if isValidID(u.ID) {
			c.users[u.ID] = u
		}
	}
}

func (c *Connector) cachedUser(id string) (slackUser, bool) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	u, ok := c.users[id]
	return u, ok
}

func (c *Connector) cacheChannels(channels ...slackChannel) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	for _, ch := range channels {
		if isValidID(ch.ID) {
			c.channels[ch.ID] = ch
		}
	}
}

func (c *Connector) cachedChannel(id string) (slackChannel, bool) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	ch, ok := c.channels[id]
	return ch, ok
}

func (c *Connector) channelName(id string) string {
	ch, _ := c.cachedChannel(id)
	return ch.Name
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
		Reason: c.tr.M("msg.slack.unsupported"),
	}
}

func (c *Connector) invalidTarget(target string) error {
	return &core.ConnectorError{
		Code:   core.CodeExternal,
		Reason: c.tr.M("msg.slack.invalid_target", core.StringParam("target", wire.TruncateRunes(target, 80))),
	}
}
