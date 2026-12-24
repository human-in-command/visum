// It never implements the send ports: nothing can leave a trial database.
package demo

import (
	"context"
	"maps"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const (
	Name      = "demo"
	Label     = "demo"
	Domain    = "larkspur.example"
	OwnerMail = "alex.morgan@larkspur.example"
	OwnerName = "Alex Morgan"
)

var chatMembers = map[string][]core.SourcePerson{
	"chat-daniel": {
		{Name: "Alex Morgan", Mail: "alex.morgan@larkspur.example"},
		{Name: "Daniel Okafor", Mail: "daniel.okafor@brightwater-foods.example"},
	},
	"chat-nina": {
		{Name: "Alex Morgan", Mail: OwnerMail},
		{Name: "Nina Morgan", Mail: "nina@morgan.example"},
	},
	"chat-delivery": {
		{Name: "Alex Morgan", Mail: "alex.morgan@larkspur.example"},
		{Name: "Priya Raman", Mail: "priya.raman@larkspur.example"},
		{Name: "Tomás Ibarra", Mail: "tomas.ibarra@larkspur.example"},
		{Name: "Kofi Mensah", Mail: "kofi.mensah@larkspur.example"},
	},
}

type Connector struct {
	tr *core.Translator
}

func Open(env connectors.Environment) (core.ConnectorRead, error) {
	return &Connector{tr: env.Translator}, nil
}

func Register(registry *connectors.Registry, tr *core.Translator) error {
	return registry.RegisterWithCapabilities(Name, Open, (&Connector{}).Capabilities(), tr)
}

var _ core.ConnectorStatistics = (*Connector)(nil)

func (*Connector) ResetStatistics() {}

func (*Connector) Statistics() core.OrderedObject {
	return core.NewOrderedObject(core.Field{Key: "appels", Value: core.IntValue(0)}) //nolint:misspell // key shared with Python
}

func (*Connector) Capabilities() core.ConnectorCapabilities {
	return core.ConnectorCapabilities{
		Source:  Name,
		Label:   Label,
		CanRead: true,
		Chats:   true,
		Marks:   []core.MarkKind{core.MarkFlag},
	}
}

func (*Connector) Rights(context.Context) (core.ConnectorRights, error) {
	return core.ConnectorRights{Valid: true}, nil
}

func (*Connector) Owner(context.Context) (core.SourceAccount, error) {
	return core.SourceAccount{
		Name:      OwnerName,
		Mail:      OwnerMail,
		Addresses: []string{OwnerMail},
	}, nil
}

func (*Connector) Collect(_ context.Context, request core.CollectRequest) (core.Collection, error) {
	cursors := make(core.ConnectorCursors, len(request.Cursors))
	maps.Copy(cursors, request.Cursors)
	return core.Collection{Cursors: cursors}, nil
}

func (*Connector) ReadChat(context.Context, core.ChatQuery) ([]core.SourceMessage, error) {
	return []core.SourceMessage{}, nil
}

func (*Connector) ReadConversation(context.Context, core.ChatQuery) ([]core.SourceMessage, error) {
	return []core.SourceMessage{}, nil
}

// No remote mail exists in a trial database: the answer is none, not an error.
func (*Connector) ReadMail(context.Context, string) (core.SourceMessage, error) {
	return core.SourceMessage{}, core.ErrRemoteAbsent
}

func (*Connector) FindMail(context.Context, string) ([]string, error) {
	return []string{}, nil
}

func (*Connector) ChatMembers(_ context.Context, chatRef string) ([]core.SourcePerson, error) {
	members := chatMembers[chatRef]
	if len(members) == 0 {
		return []core.SourcePerson{}, nil
	}
	out := make([]core.SourcePerson, len(members))
	copy(out, members)
	return out, nil
}

func (*Connector) ListAttachments(context.Context, string) ([]core.SourceFile, error) {
	return []core.SourceFile{}, nil
}

func (c *Connector) ReadAttachment(context.Context, core.AttachmentQuery) (core.AttachmentContent, error) {
	return core.AttachmentContent{}, &core.ConnectorError{
		Code:   core.CodeExternal,
		Reason: c.tr.T("msg.demo.no_attachment"),
	}
}

func (*Connector) DraftOnly(context.Context) (bool, error) {
	return false, nil
}

var _ core.ConnectorMailRequests = (*Connector)(nil)

// A trial database makes no provider call, so it names none.
func (*Connector) MailRequests(core.MailRequestsRequest) []core.OrderedObject {
	return []core.OrderedObject{core.NewOrderedObject(
		core.Field{Key: "simulated", Value: core.BoolValue(true)})}
}

func (c *Connector) NormalizeReaction(text string) (string, error) {
	return wire.NormalizeReaction(c.tr, text)
}

var (
	_ core.ConnectorRead          = (*Connector)(nil)
	_ core.ConnectorConversations = (*Connector)(nil)
	_ core.ConnectorMailFinder    = (*Connector)(nil)
	_ core.ConnectorSendMode      = (*Connector)(nil)
	_ core.ConnectorReactionNames = (*Connector)(nil)
)

var _ core.ConnectorMarks = (*Connector)(nil)

// The mark is only recorded locally: a trial database has no mailbox.
func (c *Connector) SetMark(_ context.Context, authorization core.WriteAuthorization,
	mark core.MarkWrite) (core.MarkReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMark, mark.MessageRef, c.tr); err != nil {
		return core.MarkReceipt{}, err
	}
	return core.MarkReceipt{WriteReceipt: core.WriteReceipt{MessageRef: SimulatedRef(authorization, mark.MessageRef)}}, nil
}
