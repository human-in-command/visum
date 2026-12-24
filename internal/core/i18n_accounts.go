// The account lists of the messages under a client key's reach: a refusal that lists the accounts of the
// configuration names only those the key reaches. Set once on the translator of the call, so that every such message
// follows. Pure.

package core

import (
	"slices"
	"strings"
)

// accountListParams are the message fields that hold a list of account slugs, separated by a comma and a space.
var accountListParams = []string{"accounts", "comptes"} //nolint:misspell // catalogue params shared with Python

// NameOnlyAccounts makes every later message list no account but these.
func (tr *Translator) NameOnlyAccounts(slugs map[string]bool) {
	tr.named = slugs
}

// namedParams are the params with their account lists cut to the accounts the translator may name.
func (tr *Translator) namedParams(params []Param) []Param {
	if tr == nil || tr.named == nil {
		return params
	}
	out := slices.Clone(params)
	for i, p := range out {
		list, ok := p.Value.(string)
		if !ok || !slices.Contains(accountListParams, p.Key) {
			continue
		}
		kept := slices.DeleteFunc(strings.Split(list, ", "), func(slug string) bool { return !tr.named[slug] })
		out[i].Value = "-"
		if len(kept) > 0 {
			out[i].Value = strings.Join(kept, ", ")
		}
	}
	return out
}
