// The native `mail dedupe` verb (ported from `assistant/services_mail.py`, issue #457): the
// duplicate rows a moved mail leaves behind, listed by internet_message_id — dry run by default,
// nothing written; `--apply` handles the movable pairs in one transaction (the oldest row keeps
// the newest remote id, attachments included, the duplicate closes ignore). The other `mail`
// verbs stay with Python: they read at the source connector.
package main

import (
	"context"
	"io"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// mailDedupeDecl is the native `mail dedupe` leaf: the single --apply flag.
func mailDedupeDecl() commandDecl {
	return commandDecl{options: []optDecl{
		{flag: "--apply", dest: "appliquer", kind: optFlag, help: "arg.appliquer"}, //nolint:misspell // internal dest name
	}}
}

// mailDedupeVerb answers `mail dedupe` natively: the pairs as listed (the same shape as the
// reference), the movable/unmovable counts, the applied keep ids, and the summary message.
func mailDedupeVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	apply := v.flag("appliquer") //nolint:misspell // internal dest name
	result, err := native.db.MailDedupe(context.Background(), apply, v.globals.actor,
		nowISO(native), native.rt.tr)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	return succeed(native, internal, mailDedupeValue(result), nil, wantJSON, stdout, stderr)
}

// mailDedupeValue is the answer data of `mail dedupe`, with the internal keys of the reference
// (translated at the boundary by `succeed`).
func mailDedupeValue(result store.MailDedupeResult) core.Value {
	pairs := make([]core.Value, len(result.Pairs))
	for i, pair := range result.Pairs {
		duplicates := make([]core.Value, len(pair.Duplicates))
		for j, dup := range pair.Duplicates {
			duplicates[j] = objectOf(
				fld("id", core.IntValue(dup.ID)),
				fld("statut", core.StringValue(dup.Status)),                     //nolint:misspell // internal key
				fld("ref_courte", core.StringValue(core.ShortGraphID(dup.Ref))), //nolint:misspell // internal key
				fld("propositions", core.IntValue(dup.Proposals)),               //nolint:misspell // internal key
				fld("envois", core.IntValue(dup.Sends)),                         //nolint:misspell // internal key
				fld("reveils_ouverts", core.IntValue(dup.OpenWakeups)),          //nolint:misspell // internal key
				fld("charges_a_decider", core.BoolValue(dup.Proposals > 0 || //nolint:misspell // internal key
					dup.Sends > 0 || dup.OpenWakeups > 0)),
			)
		}
		obj := core.NewOrderedObject(
			fld("internet_message_id", core.StringValue(pair.InternetMessageID)),
			fld("garde", objectOf( //nolint:misspell // internal key
				fld("id", core.IntValue(pair.KeepID)),
				fld("recu_le", core.StringValue(pair.KeepReceivedAt)),                //nolint:misspell // internal key
				fld("ref_courte", core.StringValue(core.ShortGraphID(pair.KeepRef))), //nolint:misspell // internal key
			)),
			fld("doublons", core.ListValue(duplicates)),                                  //nolint:misspell // internal key
			fld("nouvelle_ref_courte", core.StringValue(core.ShortGraphID(pair.NewRef))), //nolint:misspell // internal key
			fld("deplacable", core.BoolValue(pair.Movable)),                              //nolint:misspell // internal key
		)
		if pair.Applied {
			obj.Set("appliquee", core.BoolValue(true)) //nolint:misspell // internal key, only on handled pairs
		}
		pairs[i] = core.ObjectValue(obj)
	}
	return objectOf(
		fld("a_sec", core.BoolValue(result.DryRun)),                    //nolint:misspell // internal key
		fld("paires", core.ListValue(pairs)),                           //nolint:misspell // internal key
		fld("deplacables", core.IntValue(int64(result.Movable))),       //nolint:misspell // internal key
		fld("non_deplacables", core.IntValue(int64(result.Unmovable))), //nolint:misspell // internal key
		fld("appliquees", int64ListValue(result.AppliedIDs)),           //nolint:misspell // internal key
		fld("message", core.StringValue(result.Message)),
	)
}
