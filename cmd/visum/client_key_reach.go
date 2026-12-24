// #721: a key with no space and no account is unrestricted. Like the rest of `client-key`, these run on
// the owner's terminal, or through the Visum socket with an `admin` key (#795).

package main

import (
	"context"
	"io"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func clientKeyReachOptions() []optDecl {
	return []optDecl{
		{flag: "--space", dest: "espace", kind: optAppendText, help: "arg.cle-client.espace"},   //nolint:misspell // internal dest name
		{flag: "--account", dest: "compte", kind: optAppendText, help: "arg.cle-client.compte"}, //nolint:misspell // internal dest name
	}
}

func clientKeyScopeDecl() verbDecl {
	return verbDecl{
		internal: "cle-client perimetre", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			positionals: []posDecl{{name: "id", required: true, isInt: true, help: "arg.id-cle-client"}},
			options: append(clientKeyReachOptions(),
				optDecl{flag: "--clear", dest: "vider", kind: optFlag, help: "arg.cle-client.vider"}), //nolint:misspell // internal dest name
		},
		native: clientKeyScopeVerb,
	}
}

func clientKeyReachIDs(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) (spaces, accounts []int64, code int, done bool) {
	for _, ref := range v.all("espace") { //nolint:misspell // internal dest name
		id, refusal, err := resolveRuleSpace(native, strings.TrimSpace(ref))
		if refusal != nil {
			return nil, nil, failCode(native, internal, refusal.code, refusal.reason, wantJSON, stdout, stderr), true
		}
		if err != nil {
			return nil, nil, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), true
		}
		spaces = appendUnique(spaces, id)
	}
	if !v.has("compte") { //nolint:misspell // internal dest name
		return spaces, nil, 0, false
	}
	known, err := native.db.ReachAccounts(context.Background())
	if err != nil {
		return nil, nil, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), true
	}
	for _, ref := range v.all("compte") { //nolint:misspell // internal dest name
		matched := core.ResolveReachAccountRef(known, ref)
		if len(matched) != 1 {
			var candidates []string
			if len(matched) > 1 {
				for _, a := range matched {
					candidates = append(candidates, a.Slug)
				}
			}
			refusal := entityRefusal(native, "label.table.compte", strings.TrimSpace(ref), candidates) //nolint:misspell // message key
			return nil, nil, failCode(native, internal, refusal.code, refusal.reason, wantJSON, stdout, stderr), true
		}
		accounts = appendUnique(accounts, matched[0].ID)
	}
	return spaces, accounts, 0, false
}

func appendUnique(ids []int64, id int64) []int64 {
	for _, have := range ids {
		if have == id {
			return ids
		}
	}
	return append(ids, id)
}

// The key's reach is replaced whole, or cleared with --clear.
func clientKeyScopeVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	tr := native.rt.tr
	clearing := v.flag("vider")                  //nolint:misspell // internal dest name
	naming := v.has("espace") || v.has("compte") //nolint:misspell // internal dest names
	if clearing == naming {
		return failUsage(native, internal, tr.T("msg.client_key.scope_usage"), wantJSON, stdout, stderr)
	}
	spaces, accounts, code, done := clientKeyReachIDs(native, v, internal, wantJSON, stdout, stderr)
	if done {
		return code
	}
	id := v.posInt(0)
	rec, err := native.db.SetClientKeyReach(context.Background(), id, spaces, accounts, v.globals.actor)
	if err != nil {
		return clientKeyChangeFailure(native, internal, id, "msg.client_key.revoked", err, wantJSON, stdout, stderr)
	}
	reaches, err := native.db.ClientKeyReaches(context.Background())
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	return succeed(native, internal, objectOf(
		fld("id", core.IntValue(rec.ID)),
		fld("label", core.StringValue(rec.Label)),
		fld("prefix", core.StringValue(rec.Prefix)),
		fld("reach", clientKeyReachValue(reaches[rec.ID])),
	), nil, wantJSON, stdout, stderr)
}

// A key is unrestricted when it has no reach row at all.
func clientKeyReachValue(rows []store.ClientKeyReachRow) core.Value {
	var spaces, accounts []string
	for _, row := range rows {
		if row.SpaceID != nil {
			spaces = append(spaces, row.SpaceSlug)
		}
		if row.AccountID != nil {
			accounts = append(accounts, row.AccountSlug)
		}
	}
	return reachValue(spaces, accounts)
}

func reachValue(spaces, accounts []string) core.Value {
	return objectOf(
		fld("unrestricted", core.BoolValue(len(spaces)+len(accounts) == 0)),
		fld("spaces", stringListValue(spaces)),
		fld("accounts", stringListValue(accounts)),
	)
}
