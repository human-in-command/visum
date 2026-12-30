// A declared approval is recorded as given; a notes-chat or thread approval is verified, must be fresh and unused,
// and is claimed for the write as it is verified; a failure before that write commits drops the claim (#742).
package main

import (
	"context"
	"io"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

type gateOutcome struct {
	code int
}

// A storage failure is answered as `usage` with its message, as the native reads do.
func writeAppFailure(native nativeRead, internal string, err error, wantJSON bool, stdout, stderr io.Writer) int {
	if failure, ok := err.(core.Failure); ok { //nolint:errorlint // the core answers its failures unwrapped
		return writeFailure(internal, failure, native.now, native.rt.loc, native.rt.tr, wantJSON, stdout, stderr)
	}
	return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
}

// A failed write must not spend the owner's approval. A failed release leaves it spent:
// the owner is asked again, never the other way round.
func releaseApprovalClaims(native nativeRead) {
	if native.db == nil {
		return
	}
	for _, id := range native.db.CallClaims() {
		_ = native.db.ReleaseApproval(context.Background(), id)
	}
}

// A failed verb drops the approvals it claimed (#742), except those a committed write already kept.
func runNativeVerb(native nativeRead, decl verbDecl, parsed *leafValues, wantJSON bool, stdout, stderr io.Writer) int {
	if err := requireWriteTargets(context.Background(), native, decl.internal, parsed); err != nil {
		return writeAppFailure(native, decl.internal, err, wantJSON, stdout, stderr)
	}
	if err := requireOwnedRows(context.Background(), native, decl.internal, parsed); err != nil {
		return writeAppFailure(native, decl.internal, err, wantJSON, stdout, stderr)
	}
	code := decl.native(native, parsed, decl.internal, wantJSON, stdout, stderr)
	if code != 0 {
		releaseApprovalClaims(native)
	}
	return code
}

// nil reference: `--approval` never stood. A verified approval must be recent and unused,
// and is claimed for this write as it is verified (#742).
func requireApproval(native nativeRead, v *leafValues, internal string, reference *string, wantJSON bool,
	stdout, stderr io.Writer) (store.MandateApproval, *gateOutcome) {
	tr := native.rt.tr
	plan, err := core.PlanApproval(native.conf.Opt("approval", "verify"), native.conf.Opt("notification", "mode"),
		reference, tr)
	if err != nil {
		return store.MandateApproval{}, &gateOutcome{writeAppFailure(native, internal, err, wantJSON, stdout, stderr)}
	}
	return runApprovalPlan(native, v, internal, plan, wantJSON, stdout, stderr)
}

func runApprovalPlan(native nativeRead, v *leafValues, internal string, plan core.ApprovalPlan, wantJSON bool,
	stdout, stderr io.Writer) (store.MandateApproval, *gateOutcome) {
	ctx := context.Background()
	var id int64
	var err error
	switch plan.Step {
	case core.ApprovalDeclare:
		id, err = native.db.DeclareApproval(ctx, plan.Text)
	case core.ApprovalCheckNotes:
		id, err = native.db.CheckNotesApproval(ctx, plan.NotesID, nowISO(native), native.rt.tr)
	case core.ApprovalAskBridge:
		var record store.ApprovalRecord
		record, err = bridgeApproval(native, plan.Thread, plan.Message)
		id = record.ID
	default:
		return store.MandateApproval{}, &gateOutcome{failUsage(native, internal, "unknown approval step",
			wantJSON, stdout, stderr)}
	}
	if err != nil {
		return store.MandateApproval{}, &gateOutcome{writeAppFailure(native, internal, err, wantJSON, stdout, stderr)}
	}
	approval := store.MandateApproval{ID: id}
	record, found, err := native.db.ApprovalByID(ctx, id)
	if err != nil {
		return store.MandateApproval{}, &gateOutcome{writeAppFailure(native, internal, err, wantJSON, stdout, stderr)}
	}
	if found && record.Row().IsNotes() {
		label := core.ApprovalLabel(record.Row(), native.rt.tr)
		approval.NotesLabel = &label
	}
	return approval, nil
}

func approvalVerifyDecl() verbDecl {
	return verbDecl{
		internal: "parole verifier", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{positionals: []posDecl{
			{name: "thread", required: true, isInt: true, help: "arg.approval verify.thread"},
			{name: "msg", required: true, isInt: true, help: "arg.approval verify.msg"},
		}},
		native: approvalVerifyVerb,
	}
}
