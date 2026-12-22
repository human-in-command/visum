// `message claim ID [--minutes M | --release]` (#798): an agent takes a message before acting on it, and gives it
// back; `preflight open`, `preflight confirm` and `propose` refuse a message another holds. The holder is the
// client key of the call. In open mode, where the gate asks for no key, a key presented
// still names its holder, so that agents sharing one Visum hold distinct claims; a call without a key from the
// owner's terminal is the console. The console and an `admin` key release any claim (#795).

package main

import (
	"context"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// messageClaimDecl is the native `message claim`.
func messageClaimDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "id", required: true, isInt: true, help: "arg.message reserver.id"}},
		options: []optDecl{
			{flag: "--minutes", dest: "minutes", kind: optInt, help: "arg.message reserver.minutes"},
			{flag: "--release", dest: "release", kind: optFlag, help: "arg.message reserver.release"},
		},
	}
}

// claimCaller is who the call is for a claim. A key presented in open mode is verified like in protected mode: a
// wrong or revoked one is refused rather than read as no key, which would give it the console's release.
func claimCaller(ctx context.Context, native nativeRead, v *leafValues) (core.ClaimCaller, error) {
	if native.clientKey != nil {
		return core.ClaimCaller{KeyID: native.clientKey.ID, Admin: native.clientKey.Role == core.RoleAdmin}, nil
	}
	presented := resolvePresentedClientKey(v.globals.clientKey, os.Getenv)
	if presented == "" {
		served, _ := servedIdentity(os.Getenv)
		return core.ClaimCaller{Console: !served}, nil
	}
	rec, storedHash, found, err := native.db.LookupClientKeyByHash(ctx, core.HashClientKey(presented))
	if err != nil {
		return core.ClaimCaller{}, err
	}
	revokedAt := ""
	if found && rec.RevokedAt != nil {
		revokedAt = *rec.RevokedAt
	}
	if !found {
		storedHash = ""
	}
	if err := core.VerifyClientKey(presented, storedHash, revokedAt); err != nil {
		return core.ClaimCaller{}, err
	}
	return core.ClaimCaller{KeyID: rec.ID, Admin: rec.Role == core.RoleAdmin}, nil
}

// claimHeldError is the `message_claimed` refusal: its reason and its fix name the holder and the expiry.
func claimHeldError(native nativeRead, messageID int64, claim core.MessageClaim) *core.RefusalsError {
	tr := native.rt.tr
	until := claim.ExpiresAt.In(native.rt.loc).Format("2006-01-02 15:04")
	holder := claim.Label
	if holder == "" {
		holder = tr.T("msg.message_claim.keyless")
	}
	params := []core.Param{core.IntParam("id", messageID), core.StringParam("holder", holder),
		core.StringParam("until", until)}
	fix := tr.T("msg.message_claim.held_fix", params...)
	return &core.RefusalsError{Refusals: []core.Refusal{{
		Code: core.CodeMessageClaimed, Reason: tr.T("msg.message_claim.held", params...), Fix: &fix,
	}}}
}

// requireUnclaimed refuses a write answering a message another caller holds. The caller is only identified when a
// claim stands, so that without one nothing changes, a key presented in open mode included.
func requireUnclaimed(ctx context.Context, native nativeRead, v *leafValues, messageIDs ...int64) error {
	claims, err := native.db.ClaimsOn(ctx, messageIDs)
	if err != nil {
		return err
	}
	standing := slices.DeleteFunc(claims, func(on core.ClaimOn) bool { return !on.Claim.Active(native.now) })
	if len(standing) == 0 {
		return nil
	}
	by, err := claimCaller(ctx, native, v)
	if err != nil {
		return err
	}
	if on, blocked := core.BlockingClaim(standing, by, native.now); blocked {
		return claimHeldError(native, on.MessageID, on.Claim)
	}
	return nil
}

// claimValue is a claim as the answers show it: its holder's label (null when taken without a key) and its expiry in
// local time.
func claimValue(native nativeRead, claim core.MessageClaim) core.Value {
	holder := core.NullValue()
	if claim.Label != "" {
		holder = core.StringValue(claim.Label)
	}
	expires := core.ToUTCISO(claim.ExpiresAt)
	return objectOf(
		fld("holder", holder),
		fld("expires_at", localTextValue(&expires, native.rt.loc)),
	)
}

// messageClaimVerb answers `message claim`.
func messageClaimVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ctx := context.Background()
	id := v.posInt(0)
	release := v.flag("release")
	var asked *int
	if raw := strings.TrimSpace(v.text("minutes")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			n = 0 // out of range: refused below
		}
		asked = &n
	}
	minutes, ok := core.ClaimMinutes(asked)
	if !ok || (release && asked != nil) {
		return failUsage(native, internal, native.rt.tr.T("msg.message_claim.usage",
			core.IntParam("max", core.ClaimMaxMinutes)), wantJSON, stdout, stderr)
	}
	by, err := claimCaller(ctx, native, v)
	if err != nil {
		return writeFailure(internal, nativeFailure(err), native.now, native.rt.loc, native.rt.tr, wantJSON,
			stdout, stderr)
	}
	if release {
		current, outcome, err := native.db.ReleaseMessage(ctx, id, by, native.now, v.globals.actor)
		if err != nil {
			return messageFailure(native, internal, err, wantJSON, stdout, stderr)
		}
		if outcome == core.ClaimReleaseRefused {
			return writeFailure(internal, claimHeldError(native, id, *current), native.now, native.rt.loc,
				native.rt.tr, wantJSON, stdout, stderr)
		}
		return succeed(native, internal, objectOf(
			fld("message_id", core.IntValue(id)),
			fld("released", core.BoolValue(outcome == core.ClaimReleased)),
		), nil, wantJSON, stdout, stderr)
	}
	claim, outcome, err := native.db.ClaimMessage(ctx, id, by, native.now, minutes, v.globals.actor)
	if err != nil {
		return messageFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	if outcome == core.ClaimHeld {
		return writeFailure(internal, claimHeldError(native, id, claim), native.now, native.rt.loc, native.rt.tr,
			wantJSON, stdout, stderr)
	}
	return succeed(native, internal, objectOf(
		fld("message_id", core.IntValue(id)),
		fld("extended", core.BoolValue(outcome == core.ClaimExtended)),
		fld("claim", claimValue(native, claim)),
	), nil, wantJSON, stdout, stderr)
}
