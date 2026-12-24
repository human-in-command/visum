// A refusal lists only the accounts the client key reaches, never the others of the configuration.

package core

import (
	"slices"
	"strings"
)

var accountListParams = []string{"accounts", "comptes"} //nolint:misspell // catalogue params shared with Python

func (tr *Translator) NameOnlyAccounts(slugs map[string]bool) {
	tr.named = slugs
}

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
