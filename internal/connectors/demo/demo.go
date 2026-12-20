// Package demo implements the offline trial connector (`assistant/connecteurs/demo/connecteur.py`): it satisfies the
// core read ports without any network access, refuses attachment downloads, validates reaction names for dry-runs, and
// never implements write capabilities so nothing can ever leave a trial database.
package demo

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/connectors"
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

// reactionNames maps the Teams/demo reaction keywords to their emoji.
var reactionNames = map[string]string{
	"like":      "\U0001F44D",
	"heart":     "\u2764\ufe0f",
	"laugh":     "\U0001F606",
	"surprised": "\U0001F62E",
	"sad":       "\U0001F622",
	"angry":     "\U0001F620",
}

const (
	reactionNamesList = "like, heart, laugh, surprised, sad, angry"
	codeUsage         = "usage"
)

// chatMembers mirrors `MEMBRES` and `PERSONNES` from `assistant/demo.py`.
var chatMembers = map[string][]core.SourcePerson{
	"chat-daniel": {
		{Name: "Alex Morgan", Mail: "alex.morgan@larkspur.example"},
		{Name: "Daniel Okafor", Mail: "daniel.okafor@brightwater-foods.example"},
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
	return registry.Register(Name, Open, tr)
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

// ReadMail reports that remote mails cannot be fetched in a trial database.
func (c *Connector) ReadMail(context.Context, string) (core.SourceMessage, error) {
	return core.SourceMessage{}, &core.ConnectorError{
		Code:           core.CodeExternal,
		StaleReference: true,
		Reason:         c.tr.T("msg.demo.nothing_sent"),
	}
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

// NormalizeReaction validates a reaction keyword or emoji for dry-runs and pre-flight checks.
func (c *Connector) NormalizeReaction(text string) (string, error) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "", &core.AppError{Code: codeUsage, Reason: c.tr.T("msg.m365_analyse.empty_reaction")}
	}
	if isASCII(trimmed) {
		if emoji, ok := reactionNames[strings.ToLower(trimmed)]; ok {
			return emoji, nil
		}
		return "", &core.AppError{
			Code: codeUsage,
			Reason: c.tr.T("msg.m365_analyse.reaction_unknown",
				core.StringParam("reaction", fmt.Sprintf("%q", trimmed)),
				core.StringParam("names", reactionNamesList)),
		}
	}
	if count := utf8.RuneCountInString(trimmed); count > 8 {
		return "", &core.AppError{
			Code:   codeUsage,
			Reason: c.tr.T("msg.m365_analyse.reaction_too_long", core.IntParam("n", int64(count))),
		}
	}
	for _, r := range trimmed {
		if (r < 128 && !strings.ContainsRune("0123456789#*", r)) || unicode.IsSpace(r) {
			return "", &core.AppError{
				Code: codeUsage,
				Reason: c.tr.T("msg.m365_analyse.reaction_ascii_forbidden",
					core.StringParam("reaction", fmt.Sprintf("%q", trimmed)),
					core.StringParam("char", fmt.Sprintf("%q", r))),
			}
		}
	}
	return trimmed, nil
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 128 {
			return false
		}
	}
	return true
}

var (
	_ core.ConnectorRead          = (*Connector)(nil)
	_ core.ConnectorConversations = (*Connector)(nil)
	_ core.ConnectorMailFinder    = (*Connector)(nil)
	_ core.ConnectorSendMode      = (*Connector)(nil)
	_ core.ConnectorReactionNames = (*Connector)(nil)
)
