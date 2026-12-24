// The owner's approval gate of the native write commands (ported from `paroles.exiger` of `assistant/paroles.py`)
// and the native `approval verify`. The core plans the step (`core.PlanApproval`): a declared approval is recorded
// as given, an approval of the notes chat is checked in the database, and a thread reference is verified through
// the control bridge (approval_bridge.go). A verified approval must then be fresh and unused, and is claimed for the
// write before it runs; the claim is dropped when the command fails (#742). Every refusal carries the exact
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

// approvalClaims are the approvals this call claimed for its write: dropped when the command fails, so the owner's
// approval is not spent on a write that did not happen.
type approvalClaims struct {
	ids []int64
}

// add records one claim of the call; a call without a sink claims nothing it could not release.
func (a *approvalClaims) add(id int64) {
	if a != nil {
		a.ids = append(a.ids, id)
	}
}

// releaseApprovalClaims drops the claims of a call whose command failed. A failure to release leaves the approval
// spent: the owner is asked again, never the other way round.
func releaseApprovalClaims(native nativeRead) {
	if native.claims == nil || native.db == nil {
		return
	}
	for _, id := range native.claims.ids {
		_ = native.db.ReleaseApproval(context.Background(), id)
	}
	native.claims.ids = nil
	// the approvals a key with a reach spent when it cited them (#794)
	for _, id := range native.db.ScopedClaims() {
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
// record with the write, or the outcome already written (a refusal or a failure). A verified approval answers no
// question here: it must be fresh and unused, and is claimed for this write (#742).
func requireApproval(native nativeRead, v *leafValues, internal string, reference *string, wantJSON bool,
	stdout, stderr io.Writer) (store.MandateApproval, *gateOutcome) {
	approval, outcome := requireLinkedApproval(native, v, internal, reference, wantJSON, stdout, stderr)
	if outcome != nil {
		return approval, outcome
	}
	if outcome := claimApproval(native, internal, approval.ID, wantJSON, stdout, stderr); outcome != nil {
		return store.MandateApproval{}, outcome
	}
	return approval, nil
}

// claimApproval checks that a verified approval is fresh and unused (`core.ApprovalUseRefusals`), then claims it for
// the write of this call. A declared approval is left as it is (`[approval] verify = none`).
func claimApproval(native nativeRead, internal string, id int64, wantJSON bool, stdout, stderr io.Writer) *gateOutcome {
	ctx := context.Background()
	tr := native.rt.tr
	record, found, err := native.db.ApprovalByID(ctx, id)
	if err != nil {
		return &gateOutcome{writeAppFailure(native, internal, err, wantJSON, stdout, stderr)}
	}
	if !found {
		return &gateOutcome{failUsage(native, internal, "the approval of the write is not stored", wantJSON, stdout,
			stderr)}
	}
	if record.Row().IsDeclared() {
		return nil
	}
	now := nowISO(native)
	used, err := native.db.ApprovalUsedAnywhere(ctx, id)
	if err != nil {
		return &gateOutcome{writeAppFailure(native, internal, err, wantJSON, stdout, stderr)}
	}
	if refusals := core.ApprovalUseRefusals(record.Row(), used, now, tr); len(refusals) > 0 {
		return &gateOutcome{writeAppFailure(native, internal, core.NewRefusals(refusals...), wantJSON, stdout, stderr)}
	}
	claimed, err := native.db.ClaimApproval(ctx, id, internal, now)
	if err != nil {
		return &gateOutcome{writeAppFailure(native, internal, err, wantJSON, stdout, stderr)}
	}
	if !claimed { // a concurrent command used it between the check and the claim
		return &gateOutcome{writeAppFailure(native, internal,
			core.NewRefusals(core.ApprovalUseRefusals(record.Row(), true, now, tr)...), wantJSON, stdout, stderr)}
	}
	native.claims.add(id)
	return nil
}

// requireLinkedApproval runs the gate without the single use and the freshness of claimApproval: for a write whose
// approval answers a question and keeps its own link to it (a proposal decision, `core.ApprovalDecisionRefusals`).
func requireLinkedApproval(native nativeRead, v *leafValues, internal string, reference *string, wantJSON bool,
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
