// The limits of one client key on the command line (#797): `client-key caps ID` sets its own automatic-send caps,
// `auto suspend|resume --key ID` its own suspension, `mandate set --key ID` its mandates. `state`, `welcome` and `auto
// state` show the key that calls its own limits. The global caps and the global suspension stay above every key.

package main

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// keyOption is the `--key ID` option of a command that acts for one client key.
func keyOption(help string) optDecl {
	return optDecl{flag: "--key", dest: "cle_client", kind: optInt, help: help} //nolint:misspell // internal dest name
}

// clientKeyFailure writes the refusal of a command that names a key: not there, revoked, or a rule of the keys.
func clientKeyFailure(native nativeRead, internal string, id int64, err error, wantJSON bool,
	stdout, stderr io.Writer) int {
	tr := native.rt.tr
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return failCode(native, internal, "introuvable", //nolint:misspell // internal error code, translated at the boundary
			tr.T("msg.client_key.not_found", core.IntParam("id", id)), wantJSON, stdout, stderr)
	case errors.Is(err, store.ErrClientKeyRevoked):
		return failCode(native, internal, "etat_conflit", //nolint:misspell // internal error code, translated at the boundary
			tr.T("msg.client_key.revoked_limits", core.IntParam("id", id)), wantJSON, stdout, stderr)
	default:
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
}

// keyCapMax is the highest cap a key may have, the bound of the global caps.
const keyCapMax = 100000

// clientKeyCapsDecl is the native `client-key caps <id> [--hourly N] [--daily N] [--approval A]`.
func clientKeyCapsDecl() verbDecl {
	return verbDecl{
		internal: "cle-client plafonds", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			positionals: []posDecl{{name: "id", required: true, isInt: true, help: "arg.id-cle-client"}},
			options: []optDecl{
				{flag: "--hourly", dest: "par_heure", kind: optInt, help: "arg.cle-client.par-heure"}, //nolint:misspell // internal dest name
				{flag: "--daily", dest: "par_jour", kind: optInt, help: "arg.cle-client.par-jour"},    //nolint:misspell // internal dest name
				approvalOptionAs(false, "arg.cle-client.parole"),
			},
		},
		native: clientKeyCapsVerb,
	}
}

// clientKeyCapsVerb answers `client-key caps`: the caps given are set, the other keeps its value. Raising or removing
// one asks for the owner's approval, as for the global caps.
func clientKeyCapsVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	tr, id := native.rt.tr, v.posInt(0)
	hourly, hasHourly := v.intValue("par_heure") //nolint:misspell // internal dest name
	daily, hasDaily := v.intValue("par_jour")    //nolint:misspell // internal dest name
	if (!hasHourly && !hasDaily) || min(hourly, daily) < 0 || max(hourly, daily) > keyCapMax {
		return failUsage(native, internal, tr.T("msg.client_key.caps_usage"), wantJSON, stdout, stderr)
	}
	ctx := context.Background()
	current, err := native.db.ActiveClientKey(ctx, id)
	if err != nil {
		return clientKeyFailure(native, internal, id, err, wantJSON, stdout, stderr)
	}
	caps := current.Caps
	if hasHourly {
		caps.Hourly = int(hourly)
	}
	if hasDaily {
		caps.Daily = int(daily)
	}
	approval := store.MandateApproval{}
	if core.KeyCapsRequireApproval(current.Caps, caps) {
		var outcome *gateOutcome
		reference := textOptPtr(v, "parole") //nolint:misspell // internal dest name
		if approval, outcome = requireApproval(native, v, internal, reference, wantJSON, stdout, stderr); outcome != nil {
			return outcome.code
		}
	}
	rec, changed, err := native.db.SetClientKeyCaps(ctx, id, caps, v.globals.actor, approval.ID)
	if errors.Is(err, store.ErrKeyCapsNeedApproval) { // another command lowered the caps meanwhile
		return failCode(native, internal, "etat_conflit", //nolint:misspell // internal error code, translated at the boundary
			tr.T("msg.client_key.caps_moved", core.IntParam("id", id)), wantJSON, stdout, stderr)
	}
	if err != nil {
		return clientKeyFailure(native, internal, id, err, wantJSON, stdout, stderr)
	}
	return succeed(native, internal, objectOf(
		fld("id", core.IntValue(rec.ID)),
		fld("label", core.StringValue(rec.Label)),
		fld("prefix", core.StringValue(rec.Prefix)),
		fld("caps", capsValue(rec.Caps)),
		fld("changed", core.BoolValue(changed)),
	), nil, wantJSON, stdout, stderr)
}

// capsValue is a pair of caps, null for none.
func capsValue(caps core.AutoSendCaps) core.Value {
	limit := func(n int) core.Value {
		if n <= 0 {
			return core.NullValue()
		}
		return core.IntValue(int64(n))
	}
	return objectOf(fld("hourly", limit(caps.Hourly)), fld("daily", limit(caps.Daily)))
}

// setKeySuspended is `auto suspend|resume --key ID`: the switch of one key moves, the global one does not. done is
// false when the call names no key.
func setKeySuspended(native nativeRead, v *leafValues, internal string, suspended bool, approvalID int64,
	warnings []string, wantJSON bool, stdout, stderr io.Writer) (code int, done bool) {
	id, named := v.intValue("cle_client") //nolint:misspell // internal dest name
	if !named {
		return 0, false
	}
	rec, changed, err := native.db.SetClientKeySuspended(context.Background(), id, suspended, v.globals.actor, approvalID)
	if err != nil {
		return clientKeyFailure(native, internal, id, err, wantJSON, stdout, stderr), true
	}
	return autoStateAnswer(native, internal, warnings, wantJSON, stdout, stderr, fld("key", objectOf(
		fld("id", core.IntValue(rec.ID)),
		fld("label", core.StringValue(rec.Label)),
		fld("auto_suspended", core.BoolValue(rec.Suspended)),
		fld("changed", core.BoolValue(changed)),
	))), true
}

// callerKeyFields are the limits of the calling key, as `state`, `welcome` and `auto state` show them: nothing for a
// call without a key.
func callerKeyFields(limits *store.CallerKeyLimits, loc *time.Location) []core.Field {
	if limits == nil {
		return nil
	}
	return []core.Field{fld("client_key", objectOf(
		fld("id", core.IntValue(limits.Key.ID)),
		fld("label", core.StringValue(limits.Key.Label)),
		fld("role", core.StringValue(limits.Key.Role)),
		fld("auto_suspended", core.BoolValue(limits.Key.Suspended)),
		fld("auto_send_caps", core.AutoSendCapsValue(limits.Key.Caps, limits.Status, loc)),
	))}
}

// mandateKeyValue is the key a mandate names, null for none.
func mandateKeyValue(id *int64, label *string) core.Value {
	if id == nil {
		return core.NullValue()
	}
	return objectOf(fld("id", core.IntValue(*id)), fld("label", nullableTextValue(label)))
}
