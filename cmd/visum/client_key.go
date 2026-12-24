// The native `visum client-key create|list|revoke|role|scope` command (#672, reach #721, roles #795; the wake-up
// subscriptions of visum#433 are in client_key_subscribe.go): the owner, or an `admin` key, issues, lists and
// revokes the client keys an agent presents when `access_mode` is `protected`. Creation shows the
// plain key once, in its answer and nowhere else — never on stderr, never in the journal; listing
// and revocation expose the id, label, prefix and instants only, never the key nor its hash.

package main

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// clientKeyListLeaf is `client-key list`.
func clientKeyListLeaf() verbDecl {
	return verbDecl{
		internal: "cle-client lister", //nolint:misspell // internal command name, translated at the boundary
		native:   clientKeyListVerb,
	}
}

// clientKeyCreateDecl is the native `client-key create --label NAME --role ROLE [--space S]… [--account A]…`.
func clientKeyCreateDecl() verbDecl {
	return verbDecl{
		internal: "cle-client creer", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{options: append([]optDecl{
			{flag: "--label", dest: "libelle", kind: optText, required: true, help: "arg.libelle"}, //nolint:misspell // internal dest name
			{flag: "--role", dest: "role", kind: optChoice, choices: core.ClientRoles, required: true, help: "arg.cle-client.role"},
		}, clientKeyReachOptions()...)},
		native: clientKeyCreateVerb,
	}
}

// clientKeyCreateVerb answers `client-key create`: one fresh key, shown once in the answer, with its reach when
// --space or --account name one (#721).
func clientKeyCreateVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	tr := native.rt.tr
	label, err := core.ValidateClientKeyLabel(v.text("libelle")) //nolint:misspell // internal dest name
	if err != nil {
		return failCode(native, internal, "usage", clientKeyLabelReason(tr, err), wantJSON, stdout, stderr)
	}
	spaces, accounts, code, done := clientKeyReachIDs(native, v, internal, wantJSON, stdout, stderr)
	if done {
		return code
	}
	role := v.choice("role")
	if err := core.CheckRoleReach(role, len(spaces)+len(accounts) > 0); err != nil {
		return clientKeyRuleFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	plain, prefix, hash, err := core.GenerateClientKey()
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	rec, err := native.db.CreateClientKeyWithReach(context.Background(), label, hash, prefix,
		role, v.globals.actor, nowISO(native), spaces, accounts)
	if errors.Is(err, store.ErrClientKeyDuplicateLabel) {
		return failCode(native, internal, "deja_existant", //nolint:misspell // internal error code, translated at the boundary
			tr.T("msg.client_key.duplicate_label", core.StringParam("libelle", label)), //nolint:misspell // locale parameter name
			wantJSON, stdout, stderr)
	}
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	reaches, err := native.db.ClientKeyReaches(context.Background())
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	return succeed(native, internal, clientKeyCreateData(rec, plain, reaches[rec.ID], native.rt.loc, tr),
		nil, wantJSON, stdout, stderr)
}

// clientKeyListVerb answers `client-key list`: every key, without the key or its hash.
func clientKeyListVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	keys, err := native.db.ListClientKeys(context.Background())
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	reaches, err := native.db.ClientKeyReaches(context.Background())
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	subscriptions, err := native.db.WakeSubscriptions(context.Background())
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	commands, err := native.db.KeyWakeCommands(context.Background())
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	return succeed(native, internal, clientKeyListData(keys, reaches, subscriptions, commands, native.rt.loc), nil,
		wantJSON, stdout, stderr)
}

// clientKeyRevokeDecl is the native `client-key revoke <id>`.
func clientKeyRevokeDecl() verbDecl {
	return verbDecl{
		internal: "cle-client revoquer", //nolint:misspell // internal command name, translated at the boundary
		decl:     commandDecl{positionals: []posDecl{{name: "id", required: true, isInt: true, help: "arg.id-cle-client"}}},
		native:   clientKeyRevokeVerb,
	}
}

// clientKeyRevokeVerb answers `client-key revoke`: closing a key twice keeps the first instant.
func clientKeyRevokeVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	served, _ := servedIdentity(os.Getenv)
	rec, changed, err := native.db.RevokeClientKey(context.Background(), v.posInt(0), served,
		v.globals.actor, nowISO(native))
	if errors.Is(err, sql.ErrNoRows) {
		return failCode(native, internal, "introuvable", //nolint:misspell // internal error code, translated at the boundary
			native.rt.tr.T("msg.client_key.not_found", core.IntParam("id", v.posInt(0))),
			wantJSON, stdout, stderr)
	}
	if err != nil {
		return clientKeyRuleFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return succeed(native, internal, clientKeyRevokeData(rec, changed, native.rt.loc),
		revocationWarnings(native, rec), wantJSON, stdout, stderr)
}

// clientKeyRoleDecl is the native `client-key role <id> <role>` (#795).
func clientKeyRoleDecl() verbDecl {
	return verbDecl{
		internal: "cle-client role", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{positionals: []posDecl{
			{name: "id", required: true, isInt: true, help: "arg.id-cle-client"},
			{name: "role", required: true, choices: core.ClientRoles, help: "arg.cle-client.role"},
		}},
		native: clientKeyRoleVerb,
	}
}

// clientKeyRoleVerb answers `client-key role`: the role of one active key changed, journaled with the caller.
func clientKeyRoleVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	tr := native.rt.tr
	id := v.posInt(0)
	served, _ := servedIdentity(os.Getenv)
	rec, changed, err := native.db.SetClientKeyRole(context.Background(), id, v.pos(1), served, v.globals.actor)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return failCode(native, internal, "introuvable", //nolint:misspell // internal error code, translated at the boundary
			tr.T("msg.client_key.not_found", core.IntParam("id", id)), wantJSON, stdout, stderr)
	case errors.Is(err, store.ErrClientKeyRevoked):
		return failCode(native, internal, "etat_conflit", //nolint:misspell // internal error code, translated at the boundary
			tr.T("msg.client_key.revoked", core.IntParam("id", id)), wantJSON, stdout, stderr)
	case err != nil:
		return clientKeyRuleFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	return succeed(native, internal, objectOf(
		fld("id", core.IntValue(rec.ID)),
		fld("label", core.StringValue(rec.Label)),
		fld("prefix", core.StringValue(rec.Prefix)),
		fld("role", core.StringValue(rec.Role)),
		fld("changed", core.BoolValue(changed)),
	), nil, wantJSON, stdout, stderr)
}

// clientKeyRuleFailure writes the refusal of an `admin` rule (#795), or the usage failure of any other error.
func clientKeyRuleFailure(native nativeRead, internal string, err error, wantJSON bool,
	stdout, stderr io.Writer) int {
	var code, key string
	switch {
	case errors.Is(err, core.ErrAdminKeyReach):
		code, key = core.CodeAdminReach, "msg.client_key.admin_reach"
	case errors.Is(err, core.ErrLastAdminKey):
		code, key = core.CodeLastAdminKey, "msg.client_key.last_admin"
	default:
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	return writeFailure(internal, core.NewRefusals(core.Refusal{Code: code, Reason: native.rt.tr.T(key)}),
		native.now, native.rt.loc, native.rt.tr, wantJSON, stdout, stderr)
}

// clientKeyLabelReason is the refusal sentence of a label the validation refuses.
func clientKeyLabelReason(tr *core.Translator, err error) string {
	return tr.T("msg.client_key.bad_label", core.StringParam("raison", err.Error())) //nolint:misspell // locale parameter name
}

// clientKeyCreateData is the answer of `client-key create`: the only place the plain key appears.
// The keys are English by construction, like `sealed_at` or `auto_send_caps`.
func clientKeyCreateData(rec store.ClientKeyRecord, plain string, reach []store.ClientKeyReachRow, loc *time.Location,
	tr *core.Translator) core.Value {
	return objectOf(
		fld("id", core.IntValue(rec.ID)),
		fld("label", core.StringValue(rec.Label)),
		fld("prefix", core.StringValue(rec.Prefix)),
		fld("role", core.StringValue(rec.Role)),
		fld("key", core.StringValue(plain)),
		fld("created_at", localTextValue(&rec.CreatedAt, loc)),
		fld("reach", clientKeyReachValue(reach)),
		fld("note", core.StringValue(tr.T("msg.client_key.shown_once"))),
	)
}

// clientKeyListData is the answer of `client-key list`: every key with its reach, its wake-up subscriptions and its
// wake command; the key and its hash never appear.
func clientKeyListData(keys []store.ClientKeyRecord, reaches map[int64][]store.ClientKeyReachRow,
	subscriptions map[int64][]store.WakeSubscriptionRow, commands []core.KeyWakeCommand, loc *time.Location) core.Value {
	items := make([]core.Value, len(keys))
	for i, rec := range keys {
		items[i] = objectOf(
			fld("id", core.IntValue(rec.ID)),
			fld("label", core.StringValue(rec.Label)),
			fld("prefix", core.StringValue(rec.Prefix)),
			fld("role", core.StringValue(rec.Role)),
			fld("created_at", localTextValue(&rec.CreatedAt, loc)),
			fld("revoked_at", localTextValue(rec.RevokedAt, loc)),
			fld("active", core.BoolValue(rec.RevokedAt == nil)),
			fld("caps", capsValue(rec.Caps)),
			fld("auto_suspended", core.BoolValue(rec.Suspended)),
			fld("reach", clientKeyReachValue(reaches[rec.ID])),
			fld("subscriptions", subscriptionsValue(subscriptions[rec.ID])),
			fld("wake", keyWakeValue(rec.ID, commands)),
		)
	}
	return objectOf(fld("keys", core.ListValue(items)))
}

// clientKeyRevokeData is the answer of `client-key revoke`.
func clientKeyRevokeData(rec store.ClientKeyRecord, changed bool, loc *time.Location) core.Value {
	return objectOf(
		fld("id", core.IntValue(rec.ID)),
		fld("label", core.StringValue(rec.Label)),
		fld("prefix", core.StringValue(rec.Prefix)),
		fld("revoked_at", localTextValue(rec.RevokedAt, loc)),
		fld("changed", core.BoolValue(changed)),
		fld("wakeups_returned", core.IntValue(rec.Returned)),
	)
}

// revocationWarnings says what a revocation moved: the checkpoint cursor, and the open wake-ups with where to read them.
func revocationWarnings(native nativeRead, rec store.ClientKeyRecord) []string {
	warnings := checkpointReturnWarnings(native, rec.Shared)
	if rec.Returned > 0 {
		warnings = append(warnings, native.rt.tr.T("msg.client_key.wakeups_returned",
			core.IntParam("n", rec.Returned), core.StringParam("prog", native.rt.prog)))
	}
	return warnings
}
