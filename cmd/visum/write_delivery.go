// The native `delivery resolve` (ported from `envoi_resoudre` of `assistant/services_envoi_reprise.py`): the agent
// verified in the conversation whether an uncertain send went out. A send that did not go out frees the pre-flight it
// consumed; a send that did is completed and closes the burst it covers. When the pre-flight of a send that went out
// still owes a deferred qualification, which only Python ties to the send, Python answers the whole command line
// before anything is written.

//nolint:misspell // the internal command and dest names of the registry are French, byte for byte
package main

import (
	"context"
	"errors"
	"io"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// deliveryResolveDecl is the native `delivery resolve ID --outcome sent|not_sent [--message-ref REF]`.
func deliveryResolveDecl() verbDecl {
	return verbDecl{
		internal: "envoi resoudre",
		decl: commandDecl{
			positionals: []posDecl{{name: "id", required: true, isInt: true}},
			options: []optDecl{
				{flag: "--outcome", dest: "issue", kind: optChoice, choices: []string{core.DeliverySent, core.DeliveryNotSent}, required: true},
				{flag: "--message-ref", dest: "ref_message", kind: optText},
			},
		},
		native: deliveryResolveVerb,
	}
}

// deliveryResolveVerb answers `delivery resolve`.
func deliveryResolveVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ctx := context.Background()
	id := v.posInt(0)
	outcome := v.choice("issue")
	owes, err := native.db.DeliveryResolvable(ctx, id)
	if err != nil {
		return deliveryResolveFailure(native, internal, id, err, wantJSON, stdout, stderr)
	}
	if owes && outcome == core.DeliverySent {
		return handToPython(native, v, stdout, stderr)
	}
	tr := native.rt.tr
	done, err := native.db.ResolveDelivery(ctx, store.DeliveryResolution{ID: id, Outcome: outcome,
		MessageRef: v.text("ref_message"), By: v.globals.actor, Now: nowISO(native),
		ConfirmedReason: tr.T("msg.services_envoi_reprise.uncertain_confirmed_sent"),
		DeletedReason:   tr.T("msg.services_envoi_reprise.deleted_not_sent")})
	if err != nil {
		return deliveryResolveFailure(native, internal, id, err, wantJSON, stdout, stderr)
	}
	fields := []core.Field{fld("envoi", core.IntValue(id)), fld("issue", core.StringValue(outcome))}
	if len(done.ClosedIDs) > 0 {
		closed := make([]core.Value, len(done.ClosedIDs))
		for i, messageID := range done.ClosedIDs {
			closed[i] = core.IntValue(messageID)
		}
		fields = append(fields, fld("messages_clos_rafale", core.ListValue(closed)))
	}
	return succeed(native, internal, objectOf(fields...), nil, wantJSON, stdout, stderr)
}

// deliveryResolveFailure maps a storage failure of the resolution to its catalogue refusal.
func deliveryResolveFailure(native nativeRead, internal string, id int64, err error, wantJSON bool,
	stdout, stderr io.Writer) int {
	if errors.Is(err, store.ErrDeliveryNotUncertain) {
		return writeAppFailure(native, internal, core.DeliveryNotUncertain(id, native.rt.tr), wantJSON, stdout, stderr)
	}
	return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
}
