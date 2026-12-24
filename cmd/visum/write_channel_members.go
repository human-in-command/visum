// Members are linked by exact identity only, never by a display name.
// --dry-run computes the same links and rolls everything back; the command is idempotent.

package main

import (
	"context"
	"io"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func channelAttachMembersDecl() commandDecl {
	return commandDecl{options: []optDecl{
		{flag: "--dry-run", dest: "a_sec", kind: optFlag, help: "arg.simuler"}, //nolint:misspell // internal dest name
	}}
}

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
