// The owner's approval gate of the native write commands (ported from `paroles.exiger` of `assistant/paroles.py`)
// and the native `approval verify`. The core plans the step (`core.PlanApproval`): a declared approval is recorded
// as given, an approval of the notes chat is checked in the database, and a thread reference is verified through
// the control bridge (approval_bridge.go). A verified approval must be fresh and unused, and is claimed for the
// write as it is verified; the claim is dropped when the command fails (#742). Every refusal carries the exact
// catalogue code.
package main

import (
	"context"
	"io"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// gateOutcome is how the gate ended when it did not grant an approval: the exit code already written.
type gateOutcome struct {
	code int
}

// writeAppFailure writes one failure of a native write: a refusal, an application error, or a storage failure
// answered as `usage` with its message, as the native reads do.
func writeAppFailure(native nativeRead, internal string, err error, wantJSON bool, stdout, stderr io.Writer) int {
	if failure, ok := err.(core.Failure); ok { //nolint:errorlint // the core answers its failures unwrapped
		return writeFailure(internal, failure, native.now, native.rt.loc, native.rt.tr, wantJSON, stdout, stderr)
	}
	return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
}

// releaseApprovalClaims drops the claims of a call whose command failed, so the owner's approval is not spent on a
// write that did not happen. A failure to release leaves it spent: the owner is asked again, never the other way round.
func releaseApprovalClaims(native nativeRead) {
	if native.db == nil {
		return
	}
	for _, id := range native.db.CallClaims() {
		_ = native.db.ReleaseApproval(context.Background(), id)
	}
}

// runNativeVerb runs one native verb and drops the approvals it claimed when it fails.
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

// requireApproval runs the gate on a given `--approval` (nil when it never stood): it answers the approval to
// record with the write, or the outcome already written (a refusal or a failure). A verified approval must be recent
// and unused, and is claimed for this write as it is verified (#742).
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

// runApprovalPlan performs the step of a plan.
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

// approvalVerifyDecl is the native `approval verify THREAD MSG`.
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
