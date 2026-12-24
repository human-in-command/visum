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
	"github.com/human-in-command/visum/internal/store"
)

// messageConfirmDecl is the native `message confirm`.
func messageConfirmDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "discussion", required: true, isInt: true, help: "arg.message confirmer.discussion"}}, //nolint:misspell // internal positional name
		options: []optDecl{{flag: "--outcome", dest: "issue", kind: optChoice, //nolint:misspell // internal dest name
			choices: []string{"conclu", "a_repondre"}, required: true, help: "arg.message confirmer.issue"}}, //nolint:misspell // internal choice values, shared with Python
	}
}

// messageConfirmVerb answers `message confirm` natively: one transaction over the shared triage
// list, the same journaling as the reference (`message_statut`, reason `settled_by_reply #N`).
func messageConfirmVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	conversation := v.posInt(0)
	if hidden, err := native.db.ReachHidesChannel(context.Background(), conversation); err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	} else if hidden {
		return writeAppFailure(native, internal, core.WriteTargetFound(native.db.Reach(), false), wantJSON, stdout, stderr)
	}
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
		positionals: []posDecl{{name: "id", required: true, isInt: true, help: "arg.message sender.id"}},
		options: []optDecl{
			{flag: "--value", dest: "valeur", kind: optChoice, required: true, //nolint:misspell // internal dest name
				choices: corrigibleSenders, help: "arg.message sender.value"}, //nolint:misspell // internal choice values, shared with Python
			{flag: "--approval", dest: "parole", kind: optText, help: "arg.message emetteur.parole"}, //nolint:misspell // internal dest name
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
	changed, err := native.db.MessageSenderSet(ctx, id, value, v.globals.actor, paroleID)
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

// messageBackfillBurstsDecl is the native `message backfill-bursts [--dry-run] [--apply]`.
func messageBackfillBurstsDecl() commandDecl {
	return commandDecl{options: []optDecl{
		{flag: "--dry-run", dest: "a_sec", kind: optFlag, help: "arg.simuler"},                              //nolint:misspell // internal dest name
		{flag: "--apply", dest: "appliquer", kind: optFlag, help: "arg.message rafale-reprendre.appliquer"}, //nolint:misspell // internal dest name
	}}
}

// messageBackfillBurstsVerb answers `message backfill-bursts`: dry run by default, `--apply`
// writes in one transaction, and `--dry-run --apply` together are refused as a usage error.
func messageBackfillBurstsVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	dryRun, apply := v.flag("a_sec"), v.flag("appliquer") //nolint:misspell // internal dest names
	if dryRun && apply {
		return failUsage(native, internal, native.rt.tr.M("msg.services_envoi.dry_run_or_apply"),
			wantJSON, stdout, stderr)
	}
	result, err := native.db.MessageBackfillBursts(context.Background(), apply, v.globals.actor, nowISO(native))
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	return succeed(native, internal, backfillBurstsData(result, apply, native.rt.tr), nil, wantJSON, stdout, stderr)
}

// backfillBurstsData builds the untranslated response object of `message backfill-bursts` in the
// exact field order of `services_envoi.cmd_rafale_reprendre`.
func backfillBurstsData(result store.BackfillBurstsResult, apply bool, tr *core.Translator) core.Value {
	messages := make([]core.Value, len(result.Plan))
	for i, item := range result.Plan {
		messages[i] = burstClosureValue(item)
	}
	msgKey := "msg.services_envoi.backfill_bursts_dry_run"
	if apply {
		msgKey = "msg.services_envoi.backfill_bursts_applied"
	}
	return objectOf(
		fld("a_sec", core.BoolValue(!apply)), //nolint:misspell // internal key, translated at the boundary
		fld("total", core.IntValue(int64(len(result.Plan)))),
		fld("messages", core.ListValue(messages)),
		fld("messages_clos", int64ListValue(result.ClosedIDs)), //nolint:misspell // internal key, translated at the boundary
		fld("message", core.StringValue(tr.T(msgKey, core.IntParam("n", int64(len(result.Plan)))))),
	)
}

// burstClosureValue renders one `plan_rattrapage_rafales` item with its exact internal keys.
func burstClosureValue(item core.BurstClosure) core.Value {
	proposalID := core.NullValue()
	if item.ProposalID != 0 {
		proposalID = core.IntValue(item.ProposalID)
	}
	return objectOf(
		fld("message_id", core.IntValue(item.MessageID)),
		fld("canal_id", core.IntValue(item.ChannelID)), //nolint:misspell // internal key, translated at the boundary
		fld("envoi_id", core.IntValue(item.SendID)),    //nolint:misspell // internal key, translated at the boundary
		fld("proposition_id", proposalID),              //nolint:misspell // internal key, translated at the boundary
		fld("raison", core.StringValue(item.Reason)),   //nolint:misspell // internal key, translated at the boundary
	)
}
