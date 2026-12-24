// The connector: how it opens, what it declares, and who the owner is.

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

// Connector reads one Microsoft 365 account.
type Connector struct {
	environment connectors.Environment
	tokens      *connectors.TokenKeeper
	graph       *graphClient

	ownerMu sync.Mutex
	owner   *core.SourceAccount // nil until it was read

	foldersMu sync.Mutex
	folders   *mailFolders // nil until they were read
}

// String names the connector and nothing it holds.
func (*Connector) String() string { return "m365.Connector(source=" + Name + ")" }

// GoString names the connector and nothing it holds.
func (c *Connector) GoString() string { return c.String() }

// Format names the connector under every verb.
func (c *Connector) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, c.String()) }

// MarshalText names the connector in structured encoding.
func (c *Connector) MarshalText() ([]byte, error) { return []byte(c.String()), nil }

// Register adds the connector to registry under Name.
func Register(registry *connectors.Registry, tr *core.Translator) error {
	return registry.RegisterWithCapabilities(Name, Open, (&Connector{}).Capabilities(), tr)
}

// Open opens the connector in an environment, without a call.
func Open(environment connectors.Environment) (core.ConnectorRead, error) {
	limits, stats := &throttle{}, &callStats{}
	environment.Sleep = stats.counting(environment.Wait)
	if environment.Transport != nil { // without one, the client refuses to be built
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

// Capabilities declares what the connector does. A draft asked for stays in the mailbox; otherwise the one a mail goes
// through is taken away or sent.
func (*Connector) Capabilities() core.ConnectorCapabilities {
	return core.ConnectorCapabilities{Source: Name, Label: Label, CanRead: true, CanWrite: true, CanSend: true, Drafts: true,
		SupportsPreflight: true, SupportsAttachments: true, Chats: true, MentionsOwner: true, BlindCopy: true,
		InlineMailImages: true, ChatImages: true, CommentNeedsSend: true, Marks: []core.MarkKind{core.MarkFlag}}
}

// Rights tells the state of the connection from the stored token.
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

// DraftOnly is always false: no setting of this connection closes the sending, it is the account that does.
func (*Connector) DraftOnly(context.Context) (bool, error) { return false, nil }

// Owner is the account behind the token (`/me`), read once.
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
