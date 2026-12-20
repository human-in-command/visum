// The native message writes (ported from `assistant/services_etat.py` and
// `assistant/services_emetteur.py`, issue #453): `message confirm` settles every `to_confirm`
// message of a conversation that a reply of the owner covers, and `message sender` corrects who
// wrote a message — the owner's approval is demanded only for an `owner` value, never for another
// sender, and nothing is written on a refusal.
package main

import (
	"context"
	"io"

	"github.com/human-in-command/visum/internal/core"
)

// messageConfirmDecl is the native `message confirm`.
func messageConfirmDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "discussion", required: true, isInt: true}}, //nolint:misspell // internal positional name
		options: []optDecl{{flag: "--outcome", dest: "issue", kind: optChoice, //nolint:misspell // internal dest name
			choices: []string{"conclu", "a_repondre"}, required: true}}, //nolint:misspell // internal choice values, shared with Python
	}
}

// messageConfirmVerb answers `message confirm` natively: one transaction over the shared triage
// list, the same journaling as the reference (`message_statut`, reason `settled_by_reply #N`).
func messageConfirmVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	conversation := v.posInt(0)
	result, err := native.db.MessageConfirm(context.Background(), conversation,
		v.choice("issue") == "conclu", v.globals.actor, nowISO(native)) //nolint:misspell // internal dest name
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	data := objectOf(
		fld("conversation", core.IntValue(result.Conversation)),
		fld("statut", core.StringValue(result.Status)),
		fld("total", core.IntValue(int64(len(result.IDs)))),
		fld("ids", int64ListValue(result.IDs)),
		fld("couvert_par", int64ListValue(result.CoveredBy)), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// messageSenderDecl is the native `message sender`.
func messageSenderDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "id", required: true, isInt: true}},
		options: []optDecl{
			{flag: "--value", dest: "valeur", kind: optChoice, required: true, //nolint:misspell // internal dest name
				choices: corrigibleSenders}, //nolint:misspell // internal choice values, shared with Python
			{flag: "--approval", dest: "parole", kind: optText}, //nolint:misspell // internal dest name
		},
	}
}

// corrigibleSenders are the stored `emetteur` values a hand correction may pose (`CORRIGEABLES`).
var corrigibleSenders = []string{"titulaire", "assistant", "autrui"} //nolint:misspell // stored sender values, shared with Python

// messageSenderVerb answers `message sender` natively: the approval gate runs only for `owner`
// (a blank approval is refused there), and a value already posed changes nothing.
func messageSenderVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ctx := context.Background()
	id := v.posInt(0)
	row, err := native.db.MessageSender(ctx, id)
	if err != nil {
		return messageFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	value := v.choice("valeur") //nolint:misspell // internal dest name
	paroleID := int64(0)
	if value == "titulaire" { //nolint:misspell // stored sender value, shared with Python
		approval, outcome := requireApproval(native, v, internal, textOptPtr(v, "parole"), //nolint:misspell // internal dest name
			wantJSON, stdout, stderr)
		if outcome != nil {
			return outcome.code
		}
		paroleID = approval.ID
	}
	changed, err := native.db.MessageSenderSet(ctx, id, value, v.globals.actor, paroleID, row)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	data := objectOf(
		fld("id", core.IntValue(row.ID)),
		fld("avant", nullableTextValue(row.Sender)),                      //nolint:misspell // internal key, translated at the boundary
		fld("emetteur", core.StringValue(value)),                         //nolint:misspell // internal key, translated at the boundary
		fld("change", core.BoolValue(changed)),                           //nolint:misspell // internal key, translated at the boundary
		fld("canal_id", int64PtrValue(row.ChannelID)),                    //nolint:misspell // internal key, translated at the boundary
		fld("recu_paris", localTextValue(row.ReceivedAt, native.rt.loc)), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}
