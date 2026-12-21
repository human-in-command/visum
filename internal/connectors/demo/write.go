// The writes of a trial database (`_refus` of `assistant/connecteurs/demo/connecteur.py`): every one is refused in code
// before anything is asked, even with a confirmed pre-flight. The refusal is a certain failure, so the send that tried
// releases its reservation. Writes stays apart from Connector: the connector declares no write, and keeps declaring
// none.

package demo

import (
	"context"

	"github.com/human-in-command/visum/internal/core"
)

// Writes is the write port a send of a trial database calls.
type Writes struct {
	tr *core.Translator
}

var _ core.ConnectorWrite = Writes{}

var _ core.ConnectorReactions = Writes{}

// NewWrites is the write port of a trial database, its refusal in the owner's language.
func NewWrites(tr *core.Translator) Writes { return Writes{tr: tr} }

// SendChat refuses: nothing ever leaves a trial database.
func (w Writes) SendChat(context.Context, core.WriteAuthorization, core.ChatMessageWrite) (core.WriteReceipt, error) {
	return core.WriteReceipt{}, w.nothingSent()
}

// SendOwnerMail refuses: nothing ever leaves a trial database.
func (w Writes) SendOwnerMail(context.Context, core.WriteAuthorization, core.OwnerMailWrite) (core.WriteReceipt, error) {
	return core.WriteReceipt{}, w.nothingSent()
}

// React refuses: nothing ever leaves a trial database. The trial connector itself still declares no reaction:
// only this separate write port refuses.
func (w Writes) React(context.Context, core.WriteAuthorization, core.ReactionWrite) (core.WriteReceipt, error) {
	return core.WriteReceipt{}, w.nothingSent()
}

// nothingSent is the certain failure of any write: no status, as no request was made.
func (w Writes) nothingSent() error {
	return &core.ConnectorError{Code: core.CodeExternal, Reason: w.tr.T("msg.demo.nothing_sent")}
}

var _ core.ConnectorChatOpener = Writes{}

// OpenChat refuses: nothing ever leaves a trial database, no conversation is opened (`envoyer_nouveau_chat`,
// `envoyer_nouveau_groupe`).
func (w Writes) OpenChat(context.Context, core.WriteAuthorization, core.NewChatWrite) (core.NewChatReceipt, error) {
	return core.NewChatReceipt{}, w.nothingSent()
}
