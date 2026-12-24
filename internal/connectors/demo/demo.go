// Package demo implements the offline trial connector (`assistant/connecteurs/demo/connecteur.py`): it satisfies the
// core read ports without any network access, refuses attachment downloads, validates reaction names for dry-runs, marks
// mails by calling nothing, and never implements the send ports so nothing can ever leave a trial database.
package demo

import (
	"context"
	"maps"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

// Identity constants matching `assistant/connecteurs/demo/connecteur.py`.
const (
	Name      = "demo"
	Label     = "demo"
	Domain    = "larkspur.example"
	OwnerMail = "alex.morgan@larkspur.example"
	OwnerName = "Alex Morgan"
)

// chatMembers mirrors `MEMBRES` and `PERSONNES` from `assistant/demo.py`.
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

// Connector is the offline trial adapter.
type Connector struct {
	tr *core.Translator
}

// Open constructs a demo connector in the given environment without touching the network or secrets.
func Open(env connectors.Environment) (core.ConnectorRead, error) {
	return &Connector{tr: env.Translator}, nil
}

// Register adds the demo connector to registry under Name.
func Register(registry *connectors.Registry, tr *core.Translator) error {
	return registry.RegisterWithCapabilities(Name, Open, (&Connector{}).Capabilities(), tr)
}

var _ core.ConnectorStatistics = (*Connector)(nil)

// ResetStatistics has nothing to reset: the demo adapter makes no call.
func (*Connector) ResetStatistics() {}

// Statistics is the count of calls, always zero (`statistiques`).
func (*Connector) Statistics() core.OrderedObject {
	return core.NewOrderedObject(core.Field{Key: "appels", Value: core.IntValue(0)}) //nolint:misspell // key shared with Python
}

// Capabilities declares what the demo adapter supports: read-only plus chats.
func (*Connector) Capabilities() core.ConnectorCapabilities {
	return core.ConnectorCapabilities{
		Source:  Name,
		Label:   Label,
		CanRead: true,
		Chats:   true,
		Marks:   []core.MarkKind{core.MarkFlag},
	}
}

// Rights reports the demo connection as always valid without credentials.
func (*Connector) Rights(context.Context) (core.ConnectorRights, error) {
	return core.ConnectorRights{Valid: true}, nil
}

// Owner returns the fictional owner of the trial database.
func (*Connector) Owner(context.Context) (core.SourceAccount, error) {
	return core.SourceAccount{
		Name:      OwnerName,
		Mail:      OwnerMail,
		Addresses: []string{OwnerMail},
	}, nil
}

// Collect returns an empty collection while preserving the caller's cursors.
func (*Connector) Collect(_ context.Context, request core.CollectRequest) (core.Collection, error) {
	cursors := make(core.ConnectorCursors, len(request.Cursors))
	maps.Copy(cursors, request.Cursors)
	return core.Collection{Cursors: cursors}, nil
}

// ReadChat returns no remote chat messages (the trial database is already populated).
func (*Connector) ReadChat(context.Context, core.ChatQuery) ([]core.SourceMessage, error) {
	return []core.SourceMessage{}, nil
}

// ReadConversation returns no remote mail thread messages.
func (*Connector) ReadConversation(context.Context, core.ChatQuery) ([]core.SourceMessage, error) {
	return []core.SourceMessage{}, nil
}

// ReadMail reports that no remote mail exists in a trial database: the reference answers None, not an error.
func (*Connector) ReadMail(context.Context, string) (core.SourceMessage, error) {
	return core.SourceMessage{}, core.ErrRemoteAbsent
}

// FindMail returns no remote references.
func (*Connector) FindMail(context.Context, string) ([]string, error) {
	return []string{}, nil
}

// ChatMembers returns the fictional members of a known trial chat, or an empty slice.
func (*Connector) ChatMembers(_ context.Context, chatRef string) ([]core.SourcePerson, error) {
	members := chatMembers[chatRef]
	if len(members) == 0 {
		return []core.SourcePerson{}, nil
	}
	out := make([]core.SourcePerson, len(members))
	copy(out, members)
	return out, nil
}

// ListAttachments returns no attachments.
func (*Connector) ListAttachments(context.Context, string) ([]core.SourceFile, error) {
	return []core.SourceFile{}, nil
}

// ReadAttachment refuses attachment downloads in the trial database.
func (c *Connector) ReadAttachment(context.Context, core.AttachmentQuery) (core.AttachmentContent, error) {
	return core.AttachmentContent{}, &core.ConnectorError{
		Code:   core.CodeExternal,
		Reason: c.tr.T("msg.demo.no_attachment"),
	}
}

// DraftOnly reports that the demo connector does not force draft-only mail mode.
func (*Connector) DraftOnly(context.Context) (bool, error) {
	return false, nil
}

var _ core.ConnectorMailRequests = (*Connector)(nil)

// MailRequests is the preview of a mail write: a trial database makes no provider call, so it names none.
func (*Connector) MailRequests(core.MailRequestsRequest) []core.OrderedObject {
	return []core.OrderedObject{core.NewOrderedObject(
		core.Field{Key: "simulated", Value: core.BoolValue(true)})}
}

// NormalizeReaction validates a reaction keyword or emoji for dry-runs and pre-flight checks.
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

// SetMark answers a mark without calling anything, once its authorization permits it: a trial database has no mailbox,
// the mark is only recorded locally.
func (c *Connector) SetMark(_ context.Context, authorization core.WriteAuthorization,
	mark core.MarkWrite) (core.MarkReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMark, mark.MessageRef, c.tr); err != nil {
		return core.MarkReceipt{}, err
	}
	return core.MarkReceipt{WriteReceipt: core.WriteReceipt{MessageRef: SimulatedRef(authorization, mark.MessageRef)}}, nil
}
