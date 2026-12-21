// The native `visum client-key create|list|revoke` command (#672): the owner issues, lists and
// revokes the client keys an agent presents when `access_mode` is `protected`. Creation shows the
// plain key once, in its answer and nowhere else — never on stderr, never in the journal; listing
// and revocation expose the id, label, prefix and instants only, never the key nor its hash.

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

// runClientKey answers the `client-key` group.
func runClientKey(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	return runGroup(argv, req, prog0, stdout, stderr, clientKeyGroupDecl())
}

// clientKeyGroupDecl declares the client-key group: create, list, revoke.
func clientKeyGroupDecl() groupDecl {
	verbs := map[string]verbDecl{
		"create": clientKeyCreateDecl(),
		"list": {
			internal: "cle-client lister", //nolint:misspell // internal command name, translated at the boundary
			native:   clientKeyListVerb,
		},
		"revoke": clientKeyRevokeDecl(),
	}
	return groupDecl{object: "client-key", verbs: verbs, order: sortedVerbs(verbs)}
}

// clientKeyCreateDecl is the native `client-key create --label NAME`.
func clientKeyCreateDecl() verbDecl {
	return verbDecl{
		internal: "cle-client creer", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{options: []optDecl{
			{flag: "--label", dest: "libelle", kind: optText, required: true}, //nolint:misspell // internal dest name
		}},
		native: clientKeyCreateVerb,
	}
}

// clientKeyCreateVerb answers `client-key create`: one fresh key, shown once in the answer.
func clientKeyCreateVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	tr := native.rt.tr
	label, err := core.ValidateClientKeyLabel(v.text("libelle")) //nolint:misspell // internal dest name
	if err != nil {
		return failCode(native, internal, "usage", clientKeyLabelReason(tr, err), wantJSON, stdout, stderr)
	}
	plain, prefix, hash, err := core.GenerateClientKey()
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	rec, err := native.db.CreateClientKey(context.Background(), label, hash, prefix,
		v.globals.actor, nowISO(native))
	if errors.Is(err, store.ErrClientKeyDuplicateLabel) {
		return failCode(native, internal, "deja_existant", //nolint:misspell // internal error code, translated at the boundary
			tr.T("msg.client_key.duplicate_label", core.StringParam("libelle", label)), //nolint:misspell // locale parameter name
			wantJSON, stdout, stderr)
	}
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	return succeed(native, internal, clientKeyCreateData(rec, plain, native.rt.loc, tr),
		nil, wantJSON, stdout, stderr)
}

// clientKeyListVerb answers `client-key list`: every key, without the key or its hash.
func clientKeyListVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	keys, err := native.db.ListClientKeys(context.Background())
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	return succeed(native, internal, clientKeyListData(keys, native.rt.loc), nil, wantJSON, stdout, stderr)
}

// clientKeyRevokeDecl is the native `client-key revoke <id>`.
func clientKeyRevokeDecl() verbDecl {
	return verbDecl{
		internal: "cle-client revoquer", //nolint:misspell // internal command name, translated at the boundary
		decl:     commandDecl{positionals: []posDecl{{name: "id", required: true, isInt: true}}},
		native:   clientKeyRevokeVerb,
	}
}

// clientKeyRevokeVerb answers `client-key revoke`: closing a key twice keeps the first instant.
func clientKeyRevokeVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	rec, changed, err := native.db.RevokeClientKey(context.Background(), v.posInt(0),
		v.globals.actor, nowISO(native))
	if errors.Is(err, sql.ErrNoRows) {
		return failCode(native, internal, "introuvable", //nolint:misspell // internal error code, translated at the boundary
			native.rt.tr.T("msg.client_key.not_found", core.IntParam("id", v.posInt(0))),
			wantJSON, stdout, stderr)
	}
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	return succeed(native, internal, clientKeyRevokeData(rec, changed, native.rt.loc),
		nil, wantJSON, stdout, stderr)
}

// clientKeyLabelReason is the refusal sentence of a label the validation refuses.
func clientKeyLabelReason(tr *core.Translator, err error) string {
	return tr.T("msg.client_key.bad_label", core.StringParam("raison", err.Error())) //nolint:misspell // locale parameter name
}

// clientKeyCreateData is the answer of `client-key create`: the only place the plain key appears.
func clientKeyCreateData(rec store.ClientKeyRecord, plain string, loc *time.Location, tr *core.Translator) core.Value {
	return objectOf(
		fld("id", core.IntValue(rec.ID)),
		fld("libelle", core.StringValue(rec.Label)),             //nolint:misspell // internal key, translated at the boundary
		fld("prefixe", core.StringValue(rec.Prefix)),            //nolint:misspell // internal key, translated at the boundary
		fld("cle", core.StringValue(plain)),                     //nolint:misspell // internal key, translated at the boundary
		fld("creee_paris", localTextValue(&rec.CreatedAt, loc)), //nolint:misspell // internal key, translated at the boundary
		fld("note", core.StringValue(tr.T("msg.client_key.shown_once"))),
	)
}

// clientKeyListData is the answer of `client-key list`: every key, the key and its hash never appear.
func clientKeyListData(keys []store.ClientKeyRecord, loc *time.Location) core.Value {
	items := make([]core.Value, len(keys))
	for i, rec := range keys {
		items[i] = objectOf(
			fld("id", core.IntValue(rec.ID)),
			fld("libelle", core.StringValue(rec.Label)),               //nolint:misspell // internal key, translated at the boundary
			fld("prefixe", core.StringValue(rec.Prefix)),              //nolint:misspell // internal key, translated at the boundary
			fld("creee_paris", localTextValue(&rec.CreatedAt, loc)),   //nolint:misspell // internal key, translated at the boundary
			fld("revoquee_paris", localTextValue(rec.RevokedAt, loc)), //nolint:misspell // internal key, translated at the boundary
			fld("active", core.BoolValue(rec.RevokedAt == nil)),
		)
	}
	return objectOf(fld("cles", core.ListValue(items))) //nolint:misspell // internal key, translated at the boundary
}

// clientKeyRevokeData is the answer of `client-key revoke`.
func clientKeyRevokeData(rec store.ClientKeyRecord, changed bool, loc *time.Location) core.Value {
	return objectOf(
		fld("id", core.IntValue(rec.ID)),
		fld("libelle", core.StringValue(rec.Label)),               //nolint:misspell // internal key, translated at the boundary
		fld("prefixe", core.StringValue(rec.Prefix)),              //nolint:misspell // internal key, translated at the boundary
		fld("revoquee_paris", localTextValue(rec.RevokedAt, loc)), //nolint:misspell // internal key, translated at the boundary
		fld("changee", core.BoolValue(changed)),                   //nolint:misspell // internal key, translated at the boundary
	)
}
