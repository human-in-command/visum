// #798: a claimed message is refused to any other caller. The holder is the client key, in open mode too;
// a call without a key from the owner's terminal is the console. The console and an `admin` key
// release any claim (#795).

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

func messageClaimDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "id", required: true, isInt: true, help: "arg.message reserver.id"}},
		options: []optDecl{
			{flag: "--minutes", dest: "minutes", kind: optInt, help: "arg.message reserver.minutes"},
			{flag: "--release", dest: "release", kind: optFlag, help: "arg.message reserver.release"},
		},
	}
}

// A key presented in open mode is verified too: a wrong or revoked one is refused, never read as no key,
// which would give it the console's release.
func claimCaller(ctx context.Context, native nativeRead, v *leafValues) (core.ClaimCaller, error) {
	return claimCallerOf(ctx, native, v.globals)
}

func claimCallerOf(ctx context.Context, native nativeRead, globals globalOpts) (core.ClaimCaller, error) {
	if native.clientKey != nil {
		return core.ClaimCaller{KeyID: native.clientKey.ID, Admin: native.clientKey.Role == core.RoleAdmin}, nil
	}
	presented := resolvePresentedClientKey(globals.clientKey, os.Getenv)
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
		return core.ClaimCaller{}, core.LocalizeKeyRefusal(err, native.rt.tr)
	}
	return core.ClaimCaller{KeyID: rec.ID, Admin: rec.Role == core.RoleAdmin}, nil
}

func claimHeldError(native nativeRead, messageID int64, claim core.MessageClaim) *core.RefusalsError {
	return core.ClaimHeldRefusal(messageID, claim, native.rt.loc, native.rt.tr)
}

// The caller is identified only when a claim stands: without one nothing changes, a key presented in
// open mode included.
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

// The holder's label is null when the claim was taken without a key.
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
