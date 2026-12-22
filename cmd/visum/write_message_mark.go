// The native `message mark` command (visum#843): the agent marks one mail in the owner's mailbox on the owner's
// approval, or removes a mark Visum set itself. Refusals come first (unknown message, not a mail, a connector that
// cannot mark, a write whose outcome is unknown), then the approval; nothing is written on a refusal.

package main

import (
	"context"
	"io"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// messageMarkDecl is the native `message mark ID [--remove] [--approval …]`.
func messageMarkDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "id", required: true, isInt: true, help: "arg.message mark.id"}},
		options: []optDecl{
			{flag: "--remove", dest: "retirer", kind: optFlag, help: "arg.message mark.remove"},    //nolint:misspell // internal dest name
			{flag: "--approval", dest: "parole", kind: optText, help: "arg.message mark.approval"}, //nolint:misspell // internal dest name
		},
	}
}

// messageMarkVerb answers `message mark` natively.
func messageMarkVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ctx := context.Background()
	tr := native.rt.tr
	id, remove := v.posInt(0), v.flag("retirer") //nolint:misspell // internal dest name
	refuse := func(err error) int { return writeAppFailure(native, internal, err, wantJSON, stdout, stderr) }
	mail, found, err := native.db.MarkMail(ctx, id)
	if err != nil {
		return refuse(err)
	}
	if !found {
		code, reason := messageNotFoundRefusal(native, id)
		return failCode(native, internal, code, reason, wantJSON, stdout, stderr)
	}
	if mail.ChannelType != core.ChannelMail || strings.TrimSpace(mail.Ref) == "" {
		return failCode(native, internal, "unsupported_channel", tr.T("msg.marking.not_a_mail", core.IntParam("id", id)),
			wantJSON, stdout, stderr)
	}
	kind, marks := core.MarkKindOf(mail.Connector)
	if !marks {
		return refuse(core.CapabilityMissingError(mail.Connector, "marks", tr))
	}
	switch {
	case remove && !core.PlanUnmark(mail.Record):
		return failCode(native, internal, "mark_not_set_by_visum", tr.T("msg.marking.not_ours", core.IntParam("id", id)),
			wantJSON, stdout, stderr)
	case remove:
		kind = mail.Kind
	case core.PlanMarkCommand(mail.Record) == core.MarkAlreadyDone:
		return succeed(native, internal, markData(mail.ID, mail.Kind, mail.Record, false), nil, wantJSON,
			stdout, stderr)
	case core.PlanMarkCommand(mail.Record) == core.MarkRefuseUnsure:
		return failCode(native, internal, core.CodeWriteUncertain, tr.T("msg.marking.uncertain", core.IntParam("id", id)),
			wantJSON, stdout, stderr)
	}
	approval, outcome := requireApproval(native, v, internal, textOptPtr(v, "parole"), //nolint:misspell // internal dest name
		wantJSON, stdout, stderr)
	if outcome != nil {
		return outcome.code
	}
	var warnings []string
	writer := markWriter{native: native, warn: func(w string) { warnings = append(warnings, w) }}
	label := textValue(textOptPtr(v, "parole")) //nolint:misspell // internal dest name
	result, err := writer.write(ctx, markRequest{mail: mail, kind: kind, origin: core.MarkByCommand,
		approvalID: approval.ID, approval: label, remove: remove}, nowISO(native))
	if err != nil {
		return refuse(err)
	}
	if result.failure != nil {
		return refuse(result.failure)
	}
	return succeed(native, internal, markData(mail.ID, kind, result.state, !result.already), warnings, wantJSON,
		stdout, stderr)
}

// markData is the answer of `message mark`: the state of the mail's mark, and whether this call wrote it.
func markData(id int64, kind core.MarkKind, state core.MarkState, changed bool) core.Value {
	return objectOf(
		fld("id", core.IntValue(id)),
		fld("kind", core.StringValue(string(kind))),
		fld("state", core.StringValue(string(state))),
		fld("changed", core.BoolValue(changed)),
	)
}
