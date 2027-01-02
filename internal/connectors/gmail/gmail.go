package gmail

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

const (
	profilePath = "/profile"
	sendAsPath  = "/settings/sendAs"
)

type Connector struct {
	environment connectors.Environment
	tokens      *connectors.TokenKeeper
	api         *apiClient
	markRight   bool // the next sign-in asks for gmail.modify

	ownerMu   sync.Mutex
	owner     *core.SourceAccount
	historyID string
}

// Names the connector only: what it holds stays out of logs.
func (*Connector) String() string { return "gmail.Connector(source=" + Name + ")" }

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
		Marks:               []core.MarkKind{core.MarkStar},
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
	direct, err := isDirectSend(c.environment)
	if err != nil {
		return true, err
	}
	return !direct, nil
}

func (c *Connector) Owner(ctx context.Context) (core.SourceAccount, error) {
	c.ownerMu.Lock()
	defer c.ownerMu.Unlock()
	if c.owner == nil {
		owner, complete, err := c.readOwner(ctx)
		if err != nil {
			return core.SourceAccount{}, err
		}
		if !complete {
			return owner, nil
		}
		c.owner = &owner
	}
	owner := *c.owner
	owner.Addresses = append([]string{}, c.owner.Addresses...)
	return owner, nil
}

func (c *Connector) profileHistoryID() string {
	c.ownerMu.Lock()
	defer c.ownerMu.Unlock()
	return c.historyID
}

// complete is false when the aliases could not be read, so the owner is not cached.
func (c *Connector) readOwner(ctx context.Context) (owner core.SourceAccount, complete bool, err error) {
	var profile struct {
		EmailAddress string `json:"emailAddress"`
		HistoryID    string `json:"historyId"`
	}
	if err := c.api.get(ctx, profilePath, &profile); err != nil {
		return core.SourceAccount{}, false, err
	}
	address := strings.ToLower(strings.TrimSpace(profile.EmailAddress))
	if address == "" {
		return core.SourceAccount{}, false, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.environment.Translator.T("msg.gmail_connecteur.account_address_not_found"),
		}
	}
	c.historyID = strings.TrimSpace(profile.HistoryID)
	// Unreadable aliases serve the profile address alone, and the owner is asked again on the next call.
	aliases, err := c.readAliases(ctx)
	if endsPass(ctx, err) {
		return core.SourceAccount{}, false, err
	}
	return core.SourceAccount{Mail: address, Addresses: appendUnique([]string{address}, aliases...)}, err == nil, nil
}

func (c *Connector) readAliases(ctx context.Context) ([]string, error) {
	var list struct {
		SendAs []struct {
			Email string `json:"sendAsEmail"`
		} `json:"sendAs"`
	}
	if err := c.api.get(ctx, sendAsPath, &list); err != nil {
		return nil, err
	}
	addresses := make([]string, 0, len(list.SendAs))
	for _, alias := range list.SendAs {
		if mail := strings.ToLower(strings.TrimSpace(alias.Email)); mail != "" {
			addresses = append(addresses, mail)
		}
	}
	return addresses, nil
}

func appendUnique(list []string, more ...string) []string {
	for _, item := range more {
		if !slices.Contains(list, item) {
			list = append(list, item)
		}
	}
	return list
}

func (c *Connector) forgetOwner() {
	c.ownerMu.Lock()
	c.owner = nil
	c.ownerMu.Unlock()
}

// Gmail has no chat streams.
func (c *Connector) ReadChat(context.Context, core.ChatQuery) ([]core.SourceMessage, error) {
	return nil, &core.ConnectorError{
		Code:   core.CodeExternal,
		Reason: c.environment.Translator.T("msg.gmail_connecteur.no_chat"),
	}
}

// Gmail has no chat streams.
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
