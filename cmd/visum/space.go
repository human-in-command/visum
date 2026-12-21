// The native `visum space` commands (`space list`): read-only listing of each active space (id, slug,
// name, category) and its active accounts (slug, connector).
package main

import (
	"context"
	"io"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// runSpace answers `space list` natively.
func runSpace(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	return runGroup(argv, req, prog0, stdout, stderr, spaceGroupDecl())
}

func spaceGroupDecl() groupDecl {
	verbs := map[string]verbDecl{
		"list": {
			internal: "espace lister", //nolint:misspell // internal command name, translated at the boundary
			decl:     commandDecl{},
			native:   spaceListVerb,
		},
	}
	return groupDecl{object: "space", verbs: verbs, order: sortedVerbs(verbs)}
}

// spaceListVerb answers `space list`.
func spaceListVerb(native nativeRead, _ *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	result, err := native.db.SpaceList(context.Background())
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	return succeed(native, internal, spaceListData(result), nil, wantJSON, stdout, stderr)
}

// spaceListData formats SpaceListResult into the internal payload translated at the output boundary.
func spaceListData(result store.SpaceListResult) core.Value {
	spaces := make([]core.Value, len(result.Spaces))
	for i, space := range result.Spaces {
		accounts := make([]core.Value, len(space.Accounts))
		for j, account := range space.Accounts {
			accounts[j] = objectOf(
				fld("slug", core.StringValue(account.Slug)),
				fld("connecteur", core.StringValue(account.Connector)),
			)
		}
		spaces[i] = objectOf(
			fld("id", core.IntValue(space.ID)),
			fld("slug", core.StringValue(space.Slug)),
			fld("nom", core.StringValue(space.Name)),           //nolint:misspell // internal key, translated at the boundary
			fld("categorie", core.StringValue(space.Category)), //nolint:misspell // internal key, translated at the boundary
			fld("comptes", core.ListValue(accounts)),           //nolint:misspell // internal key, translated at the boundary
		)
	}
	return objectOf(
		fld("espaces", core.ListValue(spaces)), //nolint:misspell // internal key, translated at the boundary
		fld("total", core.IntValue(int64(result.Total))),
	)
}
