// `topic scope <slug> [--space S]… [--clear] --approval A` (#929): the owner attaches a topic to spaces, or makes it
// shared again. A key whose reach holds none of them is answered as if the topic did not exist.

package main

import (
	"context"
	"io"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// topicScopeLeaf is `topic scope`.
func topicScopeLeaf() verbDecl {
	return verbDecl{
		internal: "sujet perimetre", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			positionals: []posDecl{{name: "slug", required: true, help: "arg.sujet"}},
			options: []optDecl{
				{flag: "--space", dest: "espace", kind: optAppendText, help: "arg.sujet perimetre.espace"}, //nolint:misspell // internal dest name
				{flag: "--clear", dest: "vider", kind: optFlag, help: "arg.sujet perimetre.vider"},         //nolint:misspell // internal dest name
				approvalOption(true),
			},
		},
		native: topicScopeVerb,
	}
}

// topicScopeVerb answers `topic scope`: the spaces of the topic replaced whole, or removed with --clear.
func topicScopeVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	clearing := v.flag("vider") //nolint:misspell // internal dest name
	if clearing == v.has("espace") {
		return failUsage(native, internal, native.rt.tr.T("msg.services_memoire.topic_scope_usage"), //nolint:misspell // internal message key
			wantJSON, stdout, stderr)
	}
	ref := strings.TrimSpace(v.pos(0))
	topic, code, ok := topicIDOfRef(native, ref, internal, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	spaces, _, code, done := clientKeyReachIDs(native, v, internal, wantJSON, stdout, stderr)
	if done {
		return code
	}
	approval, outcome := requireApproval(native, v, internal, textOptPtr(v, "parole"), wantJSON, stdout, stderr) //nolint:misspell // internal dest name
	if outcome != nil {
		return outcome.code
	}
	before, after, err := native.db.TopicScopeSet(context.Background(), topic, spaces, v.globals.actor, approval.ID)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	return succeed(native, internal, objectOf(
		fld("id", core.IntValue(topic)),
		fld("espaces", stringListValue(after)), //nolint:misspell // internal key, translated at the boundary
		fld("avant", stringListValue(before)),  //nolint:misspell // internal key, translated at the boundary
	), nil, wantJSON, stdout, stderr)
}
