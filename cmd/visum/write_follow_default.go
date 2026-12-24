// `follow remove` and `follow confirm` (visum#960): one or several rules under one approval, all or none, so that
// the rules an upgrade converted are settled with a single answer of the owner.

package main

import (
	"context"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func followIDsDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "id", required: true, isInt: true, variadic: true, help: "arg.follow remove.id"}},
		options:     []optDecl{approvalOption(true)},
	}
}

// followRemoveDecl is the native `follow remove <id>... --approval <reference>`.
func followRemoveDecl() verbDecl {
	return verbDecl{internal: "suivi retirer", decl: followIDsDecl(), native: followRemoveVerb} //nolint:misspell // internal command name, translated at the boundary
}

// followConfirmDecl is the native `follow confirm <id>... --approval <reference>`.
func followConfirmDecl() verbDecl {
	return verbDecl{internal: "suivi confirmer", decl: followIDsDecl(), native: followConfirmVerb} //nolint:misspell // internal command name, translated at the boundary
}

// followIDs are the rules named, each once, in the order given.
func followIDs(v *leafValues) []int64 {
	out := []int64{}
	for i := range v.positionals {
		if id := v.posInt(i); !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

func followRemoveVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	return followChange(native, v, internal, wantJSON, stdout, stderr,
		func(state store.FollowRuleState, id int64) error {
			return core.CanRemoveFollowRule(state.Found, state.ValidTo, id, native.rt.tr)
		},
		func(ids []int64, approval int64) ([]store.FollowLine, error) {
			return native.db.FollowRemoveAll(context.Background(), ids, approval, v.globals.actor, nowISO(native))
		}, "retiree", "retirees") //nolint:misspell // internal keys, translated at the boundary
}

func followConfirmVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	return followChange(native, v, internal, wantJSON, stdout, stderr,
		func(state store.FollowRuleState, id int64) error {
			return core.CanConfirmFollowRule(state.Found, state.ValidTo, state.Origin, id, native.rt.tr)
		},
		func(ids []int64, approval int64) ([]store.FollowLine, error) {
			return native.db.FollowConfirm(context.Background(), ids, approval, v.globals.actor)
		}, "confirmee", "confirmees") //nolint:misspell // internal keys, translated at the boundary
}

// followChange checks every rule before asking for the approval, then writes them together. One rule answers under
// one, several under many.
func followChange(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer,
	check func(store.FollowRuleState, int64) error,
	write func([]int64, int64) ([]store.FollowLine, error), one, many string) int {
	ctx := context.Background()
	ids := followIDs(v)
	states, err := native.db.FollowRuleStates(ctx, ids)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	for _, id := range ids {
		if err := check(states[id], id); err != nil {
			return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
		}
	}
	approval, outcome := requireApproval(native, v, internal, textOptPtr(v, "parole"), wantJSON, stdout, stderr) //nolint:misspell // internal dest name
	if outcome != nil {
		return outcome.code
	}
	lines, err := write(ids, approval.ID)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	name, err := native.db.FollowRefNames(ctx)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	values := make([]core.Value, len(lines))
	for i, line := range lines {
		values[i] = followListedValue(line, name, native.rt.tr)
	}
	data := objectOf(fld(many, core.ListValue(values)))
	if len(values) == 1 {
		data = objectOf(fld(one, values[0]))
	}
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// followCommandOfIDs is a command line over several rules, ready to copy.
func followCommandOfIDs(prog, verb string, ids []int64) string {
	words := make([]string, len(ids))
	for i, id := range ids {
		words[i] = strconv.FormatInt(id, 10)
	}
	return prog + " follow " + verb + " " + strings.Join(words, " ") + " --approval \"…\""
}
