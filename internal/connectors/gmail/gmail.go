// The Gmail connector: registration, opening, capability declaration, connection rights, send mode, owner profile,
// and clear refusal of unsupported chat operations (ported from `assistant/connecteurs/gmail/connecteur.py`).

package gmail

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

const profilePath = "/profile"

// Connector reads and writes one Google / Gmail account.
type Connector struct {
	environment connectors.Environment
	tokens      *connectors.TokenKeeper
	api         *apiClient

	ownerMu sync.Mutex
	owner   *core.SourceAccount
}

// String names the connector and nothing it holds.
func (*Connector) String() string { return "gmail.Connector(source=" + Name + ")" }

// GoString names the connector and nothing it holds.
func (c *Connector) GoString() string { return c.String() }

// Format names the connector under every verb.
func (c *Connector) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, c.String()) }

// MarshalText names the connector in structured encoding.
func (c *Connector) MarshalText() ([]byte, error) { return []byte(c.String()), nil }

// Register adds the Gmail connector to registry under Name.
func Register(registry *connectors.Registry, tr *core.Translator) error {
	return registry.RegisterWithCapabilities(Name, Open, (&Connector{}).Capabilities(), tr)
}

// Open opens the connector in an environment without making any network call.
func Open(environment connectors.Environment) (core.ConnectorRead, error) {
	limits, stats := &throttle{}, &callStats{}
	environment.Sleep = stats.counting(environment.Wait)
	if environment.Transport != nil {
		environment.Transport = throttleWatch{next: environment.Transport, throttle: limits, stats: stats}
	}
	client, err := environment.NewClient(connectors.ClientOptions{
		MaxBytes: maxAnswerBytes,
		Retry:    connectors.DefaultReadRetry(),
	})
	if err != nil {
		return nil, &core.ConnectorError{Code: core.CodeExternal, Reason: "connector “" + Name + "”: " + err.Error()}
	}
	tokens, err := environment.NewTokenKeeper(
		Name,
		environment.Translator.M("msg.gmail_auth.not_connected"),
		renewer{environment: environment, http: client}.renew,
	)
	if err != nil {
		return nil, err
	}
	return &Connector{
		environment: environment,
		tokens:      tokens,
		api: &apiClient{
			http:     client,
			tokens:   tokens,
			tr:       environment.Translator,
			throttle: limits,
			stats:    stats,
		},
	}, nil
}

// Capabilities declares what the Gmail and Google Calendar connector supports.
func (*Connector) Capabilities() core.ConnectorCapabilities {
	return core.ConnectorCapabilities{
		Source:              Name,
		Label:               Label,
		CanRead:             true,
		CanWrite:            true,
		CanSend:             true,
		SupportsPreflight:   true,
		SupportsAttachments: true,
		Drafts:              true,
		BlindCopy:           true,
		InlineMailImages:    true,
		CalendarFilter:      true,
	}
}

// Rights tells the state of the stored OAuth token without making a network call.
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

// DraftOnly reports whether outbound mail is restricted to drafts (true unless ENVOI=direct).
func (c *Connector) DraftOnly(context.Context) (bool, error) {
	direct, err := isDirectSend(c.environment)
	if err != nil {
		return true, err
	}
	return !direct, nil
}

// Owner returns the Gmail profile address of the account, cached after the first read.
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
	var profile struct {
		EmailAddress string `json:"emailAddress"`
	}
	if err := c.api.get(ctx, profilePath, &profile); err != nil {
		return core.SourceAccount{}, err
	}
	address := strings.ToLower(strings.TrimSpace(profile.EmailAddress))
	if address == "" {
		return core.SourceAccount{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.environment.Translator.T("msg.gmail_connecteur.account_address_not_found"),
		}
	}
	return core.SourceAccount{
		Mail:      address,
		Addresses: []string{address},
	}, nil
}

func (c *Connector) forgetOwner() {
	c.ownerMu.Lock()
	c.owner = nil
	c.ownerMu.Unlock()
}

// ReadChat refuses chat reads clearly because Gmail has no chat streams.
func (c *Connector) ReadChat(context.Context, core.ChatQuery) ([]core.SourceMessage, error) {
	return nil, &core.ConnectorError{
		Code:   core.CodeExternal,
		Reason: c.environment.Translator.T("msg.gmail_connecteur.no_chat"),
	}
}

// ChatMembers refuses chat member reads clearly because Gmail has no chat streams.
func (c *Connector) ChatMembers(context.Context, string) ([]core.SourcePerson, error) {
	return nil, &core.ConnectorError{
		Code:   core.CodeExternal,
		Reason: c.environment.Translator.T("msg.gmail_connecteur.no_chat"),
	}
}

var (
	_ core.ConnectorRead      = (*Connector)(nil)
	_ core.ConnectorWrite     = (*Connector)(nil)
	_ core.ConnectorMailWrite = (*Connector)(nil)
	_ core.ConnectorSendMode  = (*Connector)(nil)
)
