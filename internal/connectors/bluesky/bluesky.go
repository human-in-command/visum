// Bluesky connector: identity, capabilities, rights, and port wiring.
package bluesky

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const maxAnswerBytes = 16 << 20

const redactedSession = "bluesky.session([redacted])"

type sessionState struct {
	did        string
	handle     string
	email      string
	pdsURL     string
	accessJwt  string
	refreshJwt string
}

func (sessionState) String() string { return redactedSession }

func (sessionState) GoString() string { return redactedSession }

func (sessionState) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, redactedSession) }

func (sessionState) MarshalText() ([]byte, error) { return []byte(redactedSession), nil }

type Connector struct {
	env      connectors.Environment
	settings settings
	http     *connectors.Client
	tr       *core.Translator

	sessionMu sync.Mutex
	session   *sessionState

	cacheMu  sync.Mutex
	profiles map[string]atProfile
	convos   map[string]atConvo
}

var (
	_ core.ConnectorRead          = (*Connector)(nil)
	_ core.ConnectorWrite         = (*Connector)(nil)
	_ core.ConnectorSendMode      = (*Connector)(nil)
	_ core.ConnectorConversations = (*Connector)(nil)
	_ core.ConnectorHistoryChats  = (*Connector)(nil)
	_ core.ConnectorPlannedCalls  = (*Connector)(nil)
)

func (*Connector) String() string { return "bluesky.Connector(source=" + Name + ")" }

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
		profiles: map[string]atProfile{},
		convos:   map[string]atConvo{},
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
		SocialNetwork:     true,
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
	scopes := []string{"bluesky:read"}
	if loaded.directSend {
		scopes = append(scopes, "bluesky:write")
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
	sess, err := c.ensureSession(ctx)
	if err != nil {
		return core.SourceAccount{}, err
	}
	email := strings.ToLower(strings.TrimSpace(sess.email))
	addrs := []string{}
	if email != "" {
		addrs = append(addrs, email)
	}
	ref := userRef(sess.did)
	return core.SourceAccount{
		AccountID:    ref,
		Name:         cmp.Or(strings.TrimSpace(sess.handle), sess.did),
		Mail:         email,
		Addresses:    addrs,
		MessagingIDs: []string{ref},
	}, nil
}

func (c *Connector) cacheProfiles(profiles []atProfile) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	if c.profiles == nil {
		c.profiles = map[string]atProfile{}
	}
	for _, p := range profiles {
		did := strings.TrimSpace(p.DID)
		if isValidDID(did) {
			c.profiles[did] = p
		}
	}
}

func (c *Connector) cachedProfile(did string) (atProfile, bool) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	p, ok := c.profiles[did]
	return p, ok
}

func (c *Connector) cacheConvos(convos []atConvo) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	if c.convos == nil {
		c.convos = map[string]atConvo{}
	}
	for _, cv := range convos {
		id := strings.TrimSpace(cv.ID)
		if isValidID(id) {
			c.convos[id] = cv
		}
	}
}

func (c *Connector) cachedConvo(id string) (atConvo, bool) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	cv, ok := c.convos[id]
	return cv, ok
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
		Reason: c.tr.M("msg.bluesky.unsupported"),
	}
}

func (c *Connector) invalidTarget(target string) error {
	truncated := wire.TruncateRunes(target, 80)
	return &core.ConnectorError{
		Code:   core.CodeExternal,
		Reason: c.tr.M("msg.bluesky.invalid_target", core.StringParam("target", truncated)),
	}
}
