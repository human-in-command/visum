// The native `channel attach-members` verb (ported from `assistant/services_canal_membres.py`,
// issue #479): links the free chat members to their people — by exact identity (noted account, owner
// address, known mail, never a display name), then the sole other author of a one-to-one chat, else
// a to-qualify person created with the member's mail. Write by default; `--dry-run` computes the
// same links and rolls everything back. Before/after counts and the unresolved cases; idempotent.

package main

import (
	"context"
	"io"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// channelAttachMembersDecl is the native `channel attach-members [--dry-run]`.
func channelAttachMembersDecl() commandDecl {
	return commandDecl{options: []optDecl{
		{flag: "--dry-run", dest: "a_sec", kind: optFlag, help: "arg.simuler"}, //nolint:misspell // internal dest name
	}}
}

// channelAttachMembersVerb answers `channel attach-members`.
func channelAttachMembersVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	result, err := native.db.ChannelAttachMembers(context.Background(), store.ChannelAttachInput{
		DryRun: v.flag("a_sec"), //nolint:misspell // internal dest name
		Now:    nowISO(native), Tr: native.rt.tr,
	})
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	data := objectOf(
		fld("a_sec", core.BoolValue(result.DryRun)),                  //nolint:misspell // internal key, translated at the boundary
		fld("avant", core.ObjectValue(result.Before)),                //nolint:misspell // internal key, translated at the boundary
		fld("apres", core.ObjectValue(result.After)),                 //nolint:misspell // internal key, translated at the boundary
		fld("rattachements", core.ObjectValue(result.Linkings)),      //nolint:misspell // internal key, translated at the boundary
		fld("non_resolus", attachUnresolvedValue(result.Unresolved)), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// attachUnresolvedValue is the list of the free members no rule could link.
func attachUnresolvedValue(unresolved []store.ChannelAttachUnresolved) core.Value {
	items := make([]core.Value, len(unresolved))
	for i, line := range unresolved {
		fields := []core.Field{
			fld("canal", core.IntValue(line.ChannelID)),
			fld("titre", core.StringValue(line.Title)),
			fld("mail", nullableTextValue(line.Mail)),
		}
		if line.OwnerMessages != nil {
			fields = append(fields,
				fld("messages_titulaire", core.IntValue(*line.OwnerMessages))) //nolint:misspell // internal key, translated at the boundary
		}
		fields = append(fields,
			fld("raison", core.StringValue(line.Reason)), //nolint:misspell // internal key, translated at the boundary
			fld("detail", core.StringValue(line.Detail)),
		)
		items[i] = objectOf(fields...)
	}
	return core.ListValue(items)
}
