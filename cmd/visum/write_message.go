// The native message writes (ported from `assistant/services_etat.py` and
// `assistant/services_emetteur.py`, issue #453): `message confirm` settles every `to_confirm`
// message of a conversation that a reply of the owner covers, and `message sender` corrects who
// wrote a message — the owner's approval is demanded only for `owner`, never for another sender,
// and nothing is written on a refusal.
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
