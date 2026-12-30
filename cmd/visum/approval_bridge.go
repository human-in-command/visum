// A refusal is given after the record: the row of a refused approval stays stored.

package main

import (
	"context"
	"io"
	"strconv"

	"github.com/human-in-command/visum/internal/connectors/bridge"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/platform"
	"github.com/human-in-command/visum/internal/store"
)

// The error names every missing `[bridge]` key, alsoNeeded included, so one fix covers the call.
func bridgeSetting(native nativeRead, key string, alsoNeeded ...string) (string, error) {
	return core.RequiredBridgeSetting(native.conf, key, platform.ConfigPath(), native.rt.tr, alsoNeeded...)
}

// nil when the bridge holds no such message; a denied reading is a refusal.
func readBridgeApproval(native nativeRead, thread, message int64) func(context.Context) (*core.BridgeMessage, error) {
	return func(ctx context.Context) (*core.BridgeMessage, error) {
		found, ok, err := bridge.New(native.conf, nil).Read(ctx, strconv.FormatInt(thread, 10),
			core.IntValue(message))
		if err != nil {
			if refusal := core.BridgeReadRefusal(err, thread, native.rt.tr); refusal != nil {
				return nil, refusal
			}
			return nil, err
		}
		if !ok {
			return nil, nil
		}
		return core.BridgeApprovalMessage(found), nil
	}
}

func readBridgeReply(native nativeRead, thread int64) func(context.Context, int64) (*core.BridgeMessage, error) {
	return func(ctx context.Context, message int64) (*core.BridgeMessage, error) {
		return readBridgeApproval(native, thread, message)(ctx)
	}
}

// Claims the cited message for the write: an approval must be recent and is used once.
func bridgeApproval(native nativeRead, thread, message int64) (store.ApprovalRecord, error) {
	record, err := verifiedBridgeApproval(native, thread, message)
	if err != nil || native.db.Reach() != nil { // a key with a reach claimed it as it verified
		return record, err
	}
	return record, native.db.ClaimCitedApproval(context.Background(), record, nowISO(native), native.rt.tr)
}

func verifiedBridgeApproval(native nativeRead, thread, message int64) (store.ApprovalRecord, error) {
	if core.ApprovalControlFor(native.db.Reach() != nil, core.ApprovalAskBridge) == core.ControlScopedBridge {
		return scopedBridgeApproval(context.Background(), native, thread, message, false)
	}
	owner, err := bridgeSetting(native, "owner_channel", "owner_author")
	if err != nil {
		return store.ApprovalRecord{}, err
	}
	tr := native.rt.tr
	warning, outside := core.OutsideOwnerThreadWarning(thread, owner, tr)
	if outside {
		native.gateWarnings.add(warning)
	}
	record, err := native.db.CheckBridgeApproval(context.Background(), store.BridgeApprovalRequest{
		ReadMessage: readBridgeReply(native, thread),
		Thread:      thread, Message: message, Now: nowISO(native), RequireChannel: outside,
		ExpectedAuthor: func() (string, error) { return bridgeSetting(native, "owner_author") },
		Read:           readBridgeApproval(native, thread, message),
	})
	if err != nil {
		return store.ApprovalRecord{}, err
	}
	if record.CheckStatus == core.ApprovalStatusVerified {
		return record, nil
	}
	expected, err := bridgeSetting(native, "owner_author")
	if err != nil {
		return store.ApprovalRecord{}, err
	}
	author := ""
	if record.Author != nil {
		author = *record.Author
	}
	if refusal := core.BridgeApprovalRefusal(core.ApprovalCheck{Status: record.CheckStatus, Author: author},
		thread, message, expected, tr); refusal != nil {
		return store.ApprovalRecord{}, refusal
	}
	return record, nil
}

// For a key with a reach (#909): only the owner's approval, from their thread, recent and never used,
// claimed for this call; a dry run writes nothing.
func scopedBridgeApproval(ctx context.Context, native nativeRead, thread, message int64,
	dryRun bool) (store.ApprovalRecord, error) {
	owner, err := bridgeSetting(native, "owner_channel", "owner_author")
	if err != nil {
		return store.ApprovalRecord{}, err
	}
	// outside the owner's thread: the one refusal, the bridge left unread, and no thread named
	if _, outside := core.OutsideOwnerThreadWarning(thread, owner, native.rt.tr); outside {
		return store.ApprovalRecord{}, core.ScopedApprovalRefusal(core.ApprovalAskBridge, native.rt.tr)
	}
	record, err := native.db.CheckScopedBridgeApproval(ctx, store.BridgeApprovalRequest{
		ReadMessage: readBridgeReply(native, thread),
		Thread:      thread, Message: message, Now: nowISO(native),
		ExpectedAuthor: func() (string, error) { return bridgeSetting(native, "owner_author") },
		Read:           readBridgeApproval(native, thread, message),
	}, dryRun, native.rt.tr)
	if err != nil {
		return store.ApprovalRecord{}, err
	}
	return record, nil
}

// Checks through the bridge whatever `[approval] verify` says.
func approvalVerifyVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	// As in Python, a negative integer reads as no reference.
	reference := core.BridgeReferenceText(v.posInt(0), v.posInt(1), native.rt.tr)
	plan, err := core.PlanVerifiedApproval(&reference, true, native.conf.Opt("notification", "mode"), native.rt.tr)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	record, err := verifiedBridgeApproval(native, plan.Thread, plan.Message)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	data := objectOf(fld("parole", approvalRecordValue(record))) //nolint:misspell // internal key, translated at the boundary
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

func approvalRecordValue(r store.ApprovalRecord) core.Value {
	author := r.Author
	if author != nil {
		label := core.ApprovalAuthorLabel(*author)
		author = &label
	}
	return approvalLineValue(store.ApprovalLine{ID: r.ID, CreatedAt: r.CreatedAt, ChannelThread: r.Thread,
		ChannelMsg: r.Message, Author: author, StatedAt: r.SaidAt, Citation: r.Citation,
		CheckStatus: r.CheckStatus, VerifiedAt: r.VerifiedAt, Source: r.Source, ExternalRef: r.ExternalRef})
}
