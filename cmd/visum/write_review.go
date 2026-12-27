package main

import (
	"context"
	"io"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

func reviewIgnoreLeaf() verbDecl {
	return verbDecl{
		internal: "revoir ignorer", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			positionals: []posDecl{{name: "kind", required: true, help: "arg.revoir ignorer.kind"}}, //nolint:misspell // internal help key
		},
		native: reviewIgnoreVerb,
	}
}

func reviewResetLeaf() verbDecl {
	return verbDecl{
		internal: "revoir reinitialiser", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{
			positionals: []posDecl{{name: "kind", required: false, help: "arg.revoir reinitialiser.kind"}}, //nolint:misspell // internal help key
			options: []optDecl{
				{flag: "--all", dest: "tous", kind: optFlag, help: "arg.revoir reinitialiser.tous"}, //nolint:misspell // internal dest and help key
			},
		},
		native: reviewResetVerb,
	}
}

func reviewRequireKind(native nativeRead, raw, internal string, wantJSON bool, stdout, stderr io.Writer) (string, int, bool) {
	kind := pythonStrip(raw)
	if !core.IsReviewKind(kind) {
		reason := native.rt.tr.T("msg.revue.invalid_kind",
			core.StringParam("kind", kind),
			core.StringParam("kinds", strings.Join(core.ReviewKinds, ", ")))
		return "", failUsage(native, internal, reason, wantJSON, stdout, stderr), false
	}
	return kind, 0, true
}

func reviewIgnoreVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	kind, code, ok := reviewRequireKind(native, v.pos(0), internal, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	installed := core.NormalizeVersion(version)
	if err := native.db.IgnoreWelcomeReview(context.Background(), kind, installed, nowISO(native)); err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	prog := strings.TrimSpace(native.rt.tr.Prog)
	if prog == "" {
		prog = "visum"
	}
	resetCmd := prog + " review reset " + kind
	msg := native.rt.tr.T("msg.revue.ignored",
		core.StringParam("kind", kind),
		core.StringParam("version", installed),
		core.StringParam("reset", resetCmd))
	data := objectOf(
		fld("kind", core.StringValue(kind)),
		fld("version", core.StringValue(installed)),
		fld("etat", core.StringValue("ignore")), //nolint:misspell // internal key, translated at the boundary
		fld("reset_command", core.StringValue(resetCmd)),
		fld("message", core.StringValue(msg)),
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

func reviewResetVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	rawKind := pythonStrip(v.pos(0))
	all := v.flag("tous") //nolint:misspell // internal dest name
	if (rawKind == "" && !all) || (rawKind != "" && all) {
		reason := native.rt.tr.T("msg.revue.reset_scope")
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	kind := ""
	if !all {
		var code int
		var ok bool
		kind, code, ok = reviewRequireKind(native, rawKind, internal, wantJSON, stdout, stderr)
		if !ok {
			return code
		}
	}
	cleared, err := native.db.ResetWelcomeReview(context.Background(), kind, all)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	var msg string
	switch {
	case all:
		msg = native.rt.tr.T("msg.revue.reset_all", core.IntParam("n", cleared))
	case cleared > 0:
		msg = native.rt.tr.T("msg.revue.reset_one", core.StringParam("kind", kind))
	default:
		msg = native.rt.tr.T("msg.revue.reset_none", core.StringParam("kind", kind))
	}
	fields := make([]core.Field, 0, 4)
	if all {
		fields = append(fields, fld("all", core.BoolValue(true)))
	} else {
		fields = append(fields, fld("kind", core.StringValue(kind)))
	}
	fields = append(fields,
		fld("cleared", core.IntValue(cleared)),
		fld("reinitialise", core.BoolValue(cleared > 0)), //nolint:misspell // internal key, translated at the boundary
		fld("message", core.StringValue(msg)),
	)
	return succeed(native, internal, objectOf(fields...), nil, wantJSON, stdout, stderr)
}
