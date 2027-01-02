package m365

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

const ownerPath = "/me?$select=id,displayName,mail,userPrincipalName"

type Connector struct {
	environment connectors.Environment
	tokens      *connectors.TokenKeeper
	graph       *graphClient

	ownerMu sync.Mutex
	owner   *core.SourceAccount // nil until it was read

	foldersMu sync.Mutex
	folders   *mailFolders // nil until they were read
}

// Names the connector only: what it holds stays out of logs.
func (*Connector) String() string { return "m365.Connector(source=" + Name + ")" }

func (c *Connector) GoString() string { return c.String() }

func (c *Connector) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, c.String()) }

func (c *Connector) MarshalText() ([]byte, error) { return []byte(c.String()), nil }

func Register(registry *connectors.Registry, tr *core.Translator) error {
	return registry.RegisterWithCapabilities(Name, Open, (&Connector{}).Capabilities(), tr)
}

func Open(environment connectors.Environment) (core.ConnectorRead, error) {
	limits, stats := &throttle{}, &callStats{}
	if environment.Clock != nil {
		limits.now = environment.Clock.Now
	}
	environment.Sleep = stats.counting(environment.Wait)
	if environment.Transport != nil {
		environment.Transport = throttleWatch{next: environment.Transport, throttle: limits, stats: stats}
	}
	client, err := environment.NewClient(connectors.ClientOptions{MaxBytes: maxAnswerBytes,
		Retry: connectors.DefaultReadRetry()})
	if err != nil {
		return nil, &core.ConnectorError{Code: core.CodeExternal, Reason: "connector “" + Name + "”: " + err.Error()}
	}
	tokens, err := environment.NewTokenKeeper(Name, environment.Translator.M("msg.m365_auth.not_connected"),
		renewer{environment: environment, http: client}.renew)
	if err != nil {
		return nil, err
	}
	connector := &Connector{environment: environment, tokens: tokens,
		graph: &graphClient{http: client, tokens: tokens, tr: environment.Translator, throttle: limits, stats: stats}}
	connector.graph.permit = connector.permitRequest
	return connector, nil
}

func (*Connector) Capabilities() core.ConnectorCapabilities {
	return core.ConnectorCapabilities{Source: Name, Label: Label, CanRead: true, CanWrite: true, CanSend: true, Drafts: true,
		SupportsPreflight: true, SupportsAttachments: true, Chats: true, MentionsOwner: true, BlindCopy: true,
		InlineMailImages: true, ChatImages: true, CommentNeedsSend: true, Marks: []core.MarkKind{core.MarkFlag}}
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

// No setting of this connection closes the sending: the account does.
func (*Connector) DraftOnly(context.Context) (bool, error) { return false, nil }

func (c *Connector) Owner(ctx context.Context) (core.SourceAccount, error) {
	c.ownerMu.Lock()
	defer c.ownerMu.Unlock()
	if c.owner == nil {
		owner, err := c.readOwner(ctx)
		if err != nil {
			return core.SourceAccount{}, err
		}
		c.owner = &owner
	}
	owner := *c.owner
	owner.Addresses = append([]string{}, c.owner.Addresses...)
	return owner, nil
}

func (c *Connector) readOwner(ctx context.Context) (core.SourceAccount, error) {
	var me struct {
		ID            string `json:"id"`
		Name          string `json:"displayName"`
		Mail          string `json:"mail"`
		PrincipalName string `json:"userPrincipalName"`
	}
	if err := c.graph.get(ctx, ownerPath, nil, &me); err != nil {
		return core.SourceAccount{}, err
	}
	// Every message is told from the owner or not by this identity: without it, nothing can be attributed.
	if me.ID == "" {
		return core.SourceAccount{}, c.graph.http.UnreadableReply(
			connectors.Request{Method: http.MethodGet, URL: graphRoot + ownerPath}, http.StatusOK)
	}
	mail := strings.ToLower(strings.TrimSpace(me.Mail))
	principal := strings.ToLower(strings.TrimSpace(me.PrincipalName))
	owner := core.SourceAccount{Name: me.Name, AccountID: me.ID, Mail: cmp.Or(mail, principal), Addresses: []string{}}
	for _, address := range []string{mail, principal} {
		if address != "" && (len(owner.Addresses) == 0 || owner.Addresses[0] != address) {
			owner.Addresses = append(owner.Addresses, address)
		}
	}
	return owner, nil
}

var (
	_ core.ConnectorRead     = (*Connector)(nil)
	_ core.ConnectorWrite    = (*Connector)(nil)
	_ core.ConnectorSendMode = (*Connector)(nil)
	_ core.ConnectorSignIn   = (*Connector)(nil)
)
