// The native `message sender-backfill` verb (ported from `assistant/services_emetteur.py`,
// issue #479): the sender values the collection left unset, set in one transaction from the send
// references, the agent mark and the `ecritures.log` write journal; the counts after the plan and
// the `assistant_presume` items left for the agent to confirm. Write by default; `--dry-run`
// computes the same plan and rolls everything back. Idempotent, never destructive.

package main

import (
	"context"
	"io"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// senderBackfillDecl is the native `message sender-backfill [--dry-run]`.
func senderBackfillDecl() commandDecl {
	return commandDecl{options: []optDecl{
		{flag: "--dry-run", dest: "a_sec", kind: optFlag, help: "arg.simuler"}, //nolint:misspell // internal dest name
	}}
}

// senderBackfillVerb answers `message sender-backfill`.
func senderBackfillVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	result, err := native.db.MessageSenderBackfill(context.Background(), store.SenderBackfillInput{
		DryRun: v.flag("a_sec"), //nolint:misspell // internal dest name
		By:     v.globals.actor, Writes: readWriteJournal(native),
		Loc: native.rt.loc, Tr: native.rt.tr,
	})
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	data := core.NewOrderedObject(
		fld("a_sec", core.BoolValue(result.DryRun)),                       //nolint:misspell // internal key, translated at the boundary
		fld("ecritures_lues", core.IntValue(int64(result.WritesScanned))), //nolint:misspell // internal key, translated at the boundary
		fld("messages", core.IntValue(int64(result.Messages))),
		fld("poses_ou_corriges", core.ObjectValue(result.SetOrCorrected)), //nolint:misspell // internal key, translated at the boundary
		fld("comptes", core.ObjectValue(result.Counts)),                   //nolint:misspell // internal key, translated at the boundary
		fld("assistant_presume", presumedItemsValue(result.Presumed)),
	)
	if result.ToConfirm != "" {
		data.Set("a_confirmer", core.StringValue(result.ToConfirm)) //nolint:misspell // internal key, translated at the boundary
	}
	return succeed(native, internal, core.ObjectValue(data), nil, wantJSON, stdout, stderr)
}

// presumedItemsValue is the `assistant_presume` list the agent confirms or corrects.
func presumedItemsValue(presumed []store.SenderBackfillPresumed) core.Value {
	items := make([]core.Value, len(presumed))
	for i, line := range presumed {
		items[i] = objectOf(
			fld("id", core.IntValue(line.ID)),
			fld("canal", core.StringValue(line.Channel)),
			fld("recu_paris", core.StringValue(line.ReceivedLocal)), //nolint:misspell // internal key, translated at the boundary
			fld("debut", core.StringValue(line.Excerpt)),            //nolint:misspell // internal key, translated at the boundary
		)
	}
	return core.ListValue(items)
}
