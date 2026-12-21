// Pure declaration tests of `person seal` and `person unseal` (#668): both are the owner's decisions, so both
// declare a required `--approval`.

package main

import "testing"

func TestPersonSealDeclarationsRequireApproval(t *testing.T) {
	for verb, decl := range map[string]commandDecl{"seal": personSealDecl(), "unseal": personUnsealDecl()} {
		required := false
		for _, option := range decl.options {
			required = required || (option.flag == "--approval" && option.required)
		}
		if !required {
			t.Errorf("person %s must declare a required --approval", verb)
		}
	}
}
