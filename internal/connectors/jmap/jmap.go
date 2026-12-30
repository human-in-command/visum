// JMAP (RFC 8620/8621) mail connector: identity, capabilities, registration, and ports.
package jmap

import (
	"cmp"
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

const maxAnswerBytes = 32 << 20

type Connector struct {
	env      connectors.Environment
	settings settings
	http     *connectors.Client
	tr       *core.Translator

	sessionMu sync.Mutex
	session   *sessionInfo

	ownerMu sync.Mutex
	owner   *core.SourceAccount
}

var (
	_ core.ConnectorRead          = (*Connector)(nil)
	_ core.ConnectorWrite         = (*Connector)(nil)
	_ core.ConnectorMailWrite     = (*Connector)(nil)
	_ core.ConnectorSendMode      = (*Connector)(nil)
	_ core.ConnectorMarks         = (*Connector)(nil)
	_ core.ConnectorConversations = (*Connector)(nil)
	_ core.ConnectorMailSearch    = (*Connector)(nil)
	_ core.ConnectorMailFinder    = (*Connector)(nil)
	_ core.ConnectorMailRequests  = (*Connector)(nil)
)

func (*Connector) String() string { return "jmap.Connector(source=" + Name + ")" }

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
		RefPrefix:           RefPrefix,
		Marks:               []core.MarkKind{core.MarkFlag},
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
			}, nil //nolint:nilerr // auth/config errors are reported in ConnectorRights.Problem without failing Rights
		}
		return core.ConnectorRights{}, err
	}
	scopes := []string{"jmap:read", "jmap:drafts"}
	if loaded.directSend {
		scopes = append(scopes, "jmap:send")
	}
	return core.ConnectorRights{
		Valid:  true,
		Scopes: scopes,
	}, nil
}

func (c *Connector) DraftOnly(_ context.Context) (bool, error) {
	return !c.settings.directSend, nil
}

func (c *Connector) Owner(ctx context.Context) (core.SourceAccount, error) {
	return c.ownerWithMode(ctx, true)
}

func (c *Connector) ownerWithMode(ctx context.Context, readOnly bool) (core.SourceAccount, error) {
	c.ownerMu.Lock()
	defer c.ownerMu.Unlock()
	if c.owner != nil {
		out := *c.owner
		out.Addresses = slices.Clone(c.owner.Addresses)
		return out, nil
	}
	owner, err := c.readOwner(ctx, readOnly)
	if err != nil {
		return core.SourceAccount{}, err
	}
	c.owner = &owner
	out := owner
	out.Addresses = slices.Clone(owner.Addresses)
	return out, nil
}

func (c *Connector) readOwner(ctx context.Context, readOnly bool) (core.SourceAccount, error) {
	sess, err := c.discoverSession(ctx)
	if err != nil {
		return core.SourceAccount{}, err
	}
	var addresses []string
	var name string
	if c.settings.fromEmail != "" {
		addresses = appendUniqueLower(addresses, c.settings.fromEmail)
	}
	if sess.SubmissionAccountID != "" {
		identAddrs, identName, identErr := c.fetchIdentities(ctx, sess, readOnly)
		if identErr != nil {
			return core.SourceAccount{}, identErr
		}
		name = identName
		for _, addr := range identAddrs {
			addresses = appendUniqueLower(addresses, addr)
		}
	}
	if addr, ok := core.NormalizeMailAddress(sess.Username); ok {
		addresses = appendUniqueLower(addresses, addr)
	}
	primary := c.settings.fromEmail
	if primary == "" && len(addresses) > 0 {
		primary = addresses[0]
	}
	return core.SourceAccount{
		Name:      name,
		Mail:      primary,
		Addresses: addresses,
	}, nil
}

func (c *Connector) unsupported() error {
	return &core.ConnectorError{
		Code:   core.CodeExternal,
		Reason: c.tr.M("msg.jmap.unsupported"),
	}
}

func (c *Connector) ReadChat(context.Context, core.ChatQuery) ([]core.SourceMessage, error) {
	return nil, c.unsupported()
}

func (c *Connector) ChatMembers(context.Context, string) ([]core.SourcePerson, error) {
	return nil, c.unsupported()
}

func (c *Connector) MailRequests(req core.MailRequestsRequest) []core.OrderedObject {
	var calls []core.OrderedObject
	if req.Operation != core.MailCreate {
		calls = append(calls, core.NewOrderedObject(
			core.Field{Key: "methode", Value: core.StringValue("JMAP Email/get")}, //nolint:misspell // internal key shared with Python
			core.Field{Key: "chemin", Value: core.StringValue("{ref_message}")},   //nolint:misspell // internal key shared with Python
			core.Field{Key: "role", Value: core.StringValue(c.tr.T("msg.jmap.sim_original_mail"))},
		))
	}
	pieces := make([]core.Value, len(req.Files))
	for i, f := range req.Files {
		pieces[i] = core.StringValue(c.tr.T("msg.jmap.sim_attachment",
			core.StringParam("name", f.Name), core.IntParam("size", f.Size)))
	}
	toList := func(addrs []string) core.Value {
		vals := make([]core.Value, len(addrs))
		for i, addr := range addrs {
			vals[i] = core.StringValue(addr)
		}
		return core.ListValue(vals)
	}
	body := core.NewOrderedObject(
		core.Field{Key: "to", Value: toList(req.Recipients.To)},
		core.Field{Key: "cc", Value: toList(req.Recipients.Cc)},
		core.Field{Key: "bcc", Value: toList(req.Recipients.Bcc)},
		core.Field{Key: "objet", Value: core.StringValue(req.Subject)}, //nolint:misspell // internal key shared with Python
		core.Field{Key: "pieces", Value: core.ListValue(pieces)},       //nolint:misspell // internal key shared with Python
	)
	calls = append(calls, core.NewOrderedObject(
		core.Field{Key: "methode", Value: core.StringValue("JMAP Email/set / EmailSubmission/set")}, //nolint:misspell // internal key shared with Python
		core.Field{Key: "chemin", Value: core.StringValue(c.tr.T("msg.jmap.sim_submit_or_draft"))},  //nolint:misspell // internal key shared with Python
		core.Field{Key: "corps", Value: core.ObjectValue(body)},                                     //nolint:misspell // internal key shared with Python
	))
	return calls
}

func appendUniqueLower(list []string, raw string) []string {
	addr := strings.ToLower(strings.TrimSpace(raw))
	if addr == "" || slices.Contains(list, addr) {
		return list
	}
	return append(list, addr)
}

func (c *Connector) resolveOwnerAddresses(ctx context.Context) []string {
	owner, err := c.Owner(ctx)
	if err == nil && len(owner.Addresses) > 0 {
		return owner.Addresses
	}
	if c.settings.fromEmail != "" {
		return []string{c.settings.fromEmail}
	}
	return nil
}

func (c *Connector) primarySubmissionAccount(sess sessionInfo) string {
	return cmp.Or(sess.SubmissionAccountID, sess.MailAccountID)
}
