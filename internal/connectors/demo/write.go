// The writes of a trial database: each one checks its authorization first, exactly like a real connector, then is
// recorded locally as simulated and calls nothing: nothing ever leaves a trial database. The receipt carries a
// reference marked simulated, so the send completes like a real one (statuses, write journal, closure of the
// conversation) and stays recognizable as never sent. Writes stays apart from Connector: the connector declares no
// write, and keeps declaring none.

package demo

import (
	"context"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// SimulatedPrefix starts the reference of every write a trial database records: no provider ever gave it.
const SimulatedPrefix = "simulated:"

// JournalSuffix ends the kind of a write journal line for a write a trial database recorded without sending it.
const JournalSuffix = "-simulated"

// Writes is the write port a send of a trial database calls.
type Writes struct {
	tr *core.Translator
}

var _ core.ConnectorWrite = Writes{}

var _ core.ConnectorReactions = Writes{}

// NewWrites is the write port of a trial database, its refusals in the owner's language.
func NewWrites(tr *core.Translator) Writes { return Writes{tr: tr} }

// SimulatedRef is the reference of a simulated write: the confirmed pre-flight it consumed (single use, so one
// reference per write) and the target it was authorized for.
func SimulatedRef(authorization core.WriteAuthorization, target string) string {
	return SimulatedPrefix + authorization.PreflightID() + ":" + target
}

// IsSimulated reports whether a write reference is one a trial database recorded without sending anything.
func IsSimulated(ref string) bool { return strings.HasPrefix(ref, SimulatedPrefix) }

// SendChat records a message in an existing conversation as simulated, once its authorization permits it.
func (w Writes) SendChat(_ context.Context, authorization core.WriteAuthorization,
	message core.ChatMessageWrite) (core.WriteReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMessage, message.ChatRef, w.tr); err != nil {
		return core.WriteReceipt{}, err
	}
	return core.WriteReceipt{MessageRef: SimulatedRef(authorization, message.ChatRef)}, nil
}

// SendOwnerMail records a mail to the owner as simulated, once its authorization permits it.
func (w Writes) SendOwnerMail(_ context.Context, authorization core.WriteAuthorization,
	_ core.OwnerMailWrite) (core.WriteReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMail, core.WriteOwnerMailRef, w.tr); err != nil {
		return core.WriteReceipt{}, err
	}
	return core.WriteReceipt{MessageRef: SimulatedRef(authorization, core.WriteOwnerMailRef)}, nil
}

// React records a reaction as simulated, once its authorization permits it. The trial connector itself still
// declares no reaction: only this separate write port writes.
func (w Writes) React(_ context.Context, authorization core.WriteAuthorization,
	reaction core.ReactionWrite) (core.WriteReceipt, error) {
	if err := authorization.Permit(core.PreflightActionReaction, reaction.ChatRef, w.tr); err != nil {
		return core.WriteReceipt{}, err
	}
	return core.WriteReceipt{MessageRef: SimulatedRef(authorization, reaction.ChatRef)}, nil
}

var _ core.ConnectorMailWrite = Writes{}

// WriteMail records a mail, or its draft, as simulated, once its authorization permits it. What it would read back is
// the declared mail itself.
func (w Writes) WriteMail(_ context.Context, authorization core.WriteAuthorization,
	mail core.MailWrite) (core.MailReceipt, error) {
	target := core.WriteMailRef(mail.Operation)
	if err := authorization.Permit(core.PreflightActionMail, target, w.tr); err != nil {
		return core.MailReceipt{}, err
	}
	receipt := core.MailReceipt{WriteReceipt: core.WriteReceipt{MessageRef: SimulatedRef(authorization, target)},
		Verified: core.MailContent{Operation: mail.Operation, Subject: mail.Subject, Recipients: mail.Recipients}}
	if mail.DraftOnly {
		receipt.DraftRef = receipt.MessageRef
	}
	return receipt, nil
}

var _ core.ConnectorChatOpener = Writes{}

// OpenChat records the first message of a conversation as simulated, once its authorization permits it: the
// conversation it opens has a simulated reference, its members the trial owner and the recipients.
func (w Writes) OpenChat(_ context.Context, authorization core.WriteAuthorization,
	chat core.NewChatWrite) (core.NewChatReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMessage, chat.TargetRef, w.tr); err != nil {
		return core.NewChatReceipt{}, err
	}
	chatRef, created := chat.ChatRef, false
	if chatRef == "" {
		chatRef, created = SimulatedPrefix+"chat:"+authorization.PreflightID(), true
	}
	members := []core.SourcePerson{{Name: OwnerName, Mail: OwnerMail}}
	for _, recipient := range chat.Recipients {
		members = append(members, core.SourcePerson{Name: recipient.Name, Mail: recipient.Mail})
	}
	return core.NewChatReceipt{
		WriteReceipt: core.WriteReceipt{MessageRef: SimulatedRef(authorization, chatRef)},
		ChatRef:      chatRef,
		Created:      created,
		Members:      members,
	}, nil
}
