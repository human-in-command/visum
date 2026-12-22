// The native owner-gated style decision commands (issue #446): `style validate` promotes a
// proposed style row (with optional `--correct` overrides creating a new version and closing the
// prior proposal and any standing validated row for the same scope), and `style refuse` declines a
// standing style row. Both enforce state-conflict checks and `--approval` before writing.
package main

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// styleValidateDecl is the native `style validate ID --approval REF [--correct FIELD=VALUE ...]`.
func styleValidateDecl() commandDecl {
	return commandDecl{
		options: []optDecl{
			approvalOption(true),
			{flag: "--correct", dest: "corrige", kind: optAppendText, convert: convertPairs, help: "arg.style valider.corrige"}, //nolint:misspell // internal dest name
		},
		positionals: []posDecl{{name: "id", required: true, help: "arg.style validate.id"}},
	}
}

// styleRefuseDecl is the native `style refuse ID --approval REF`.
func styleRefuseDecl() commandDecl {
	return commandDecl{
		options:     []optDecl{approvalOption(true)},
		positionals: []posDecl{{name: "id", required: true, help: "arg.style refuse.id"}},
	}
}

// styleValidateVerb answers `style validate` natively (`style_valider`): lookup, state-conflict
// check, `--correct` parsing/validation, approval gate, then traced store writes.
func styleValidateVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	row, outcome := styleDecisionRow(native, v, internal, wantJSON, stdout, stderr)
	if outcome != nil {
		return outcome.code
	}
	if err := core.CheckStyleValidatable(row.Line, native.rt.tr); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	hasCorr, values, err := core.StyleApplyCorrections(row.Line, v.all("corrige"), native.rt.tr) //nolint:misspell // internal dest name
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	approval, outcome := requireApproval(native, v, internal, textOptPtr(v, "parole"), wantJSON, stdout, stderr) //nolint:misspell // internal dest name
	if outcome != nil {
		return outcome.code
	}
	if err := core.RequireStyleApprovalID(approval.ID, native.rt.tr); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	view, err := native.db.StyleValidate(context.Background(), store.StyleValidateInput{
		Row:            row,
		HasCorrections: hasCorr,
		Values:         values,
		ApprovalID:     approval.ID,
		By:             v.globals.actor,
		Now:            nowISO(native),
		Translator:     native.rt.tr,
	})
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	obj := styleLineValue(view).Object
	versionKey := "msg.services_style.validated_as_is"
	if hasCorr {
		versionKey = "msg.services_style.corrected_version"
	}
	obj.Set("version", core.StringValue(native.rt.tr.T(versionKey, core.IntParam("id", row.Line.ID))))
	return succeed(native, internal, core.ObjectValue(obj), nil, wantJSON, stdout, stderr)
}

// styleRefuseVerb answers `style refuse` natively (`style_refuser`): lookup, state-conflict check,
// approval gate, then traced store write.
func styleRefuseVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	row, outcome := styleDecisionRow(native, v, internal, wantJSON, stdout, stderr)
	if outcome != nil {
		return outcome.code
	}
	if err := core.CheckStyleRefusable(row.Line, native.rt.tr); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	approval, outcome := requireApproval(native, v, internal, textOptPtr(v, "parole"), wantJSON, stdout, stderr) //nolint:misspell // internal dest name
	if outcome != nil {
		return outcome.code
	}
	if err := core.RequireStyleApprovalID(approval.ID, native.rt.tr); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	if err := native.db.StyleRefuse(context.Background(), row.Line.ID, approval.ID, v.globals.actor,
		nowISO(native)); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	data := objectOf(
		fld("id", core.IntValue(row.Line.ID)),
		fld("statut", core.StringValue(core.StyleStatusRefused)), //nolint:misspell // internal key and value, translated at the boundary
		fld("note", core.StringValue(native.rt.tr.T("msg.services_style.refused_note"))),
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// styleDecisionRow parses the positional id and loads the target `style_titulaire` row (`trouver`).
func styleDecisionRow(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) (store.StyleDecisionRow, *gateOutcome) {
	raw := v.pos(0)
	id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		reason := native.rt.tr.T("msg.services_memoire.numeric_id_expected",
			core.StringParam("nom", "style"), core.StringParam("valeur", raw)) //nolint:misspell // internal param name
		return store.StyleDecisionRow{}, &gateOutcome{failCode(native, internal, "usage", reason, wantJSON, stdout, stderr)}
	}
	row, err := native.db.StyleForDecision(context.Background(), id)
	if err != nil {
		if errors.Is(err, store.ErrStyleNotFound) {
			reason := native.rt.tr.T("msg.services_memoire.not_found",
				core.StringParam("nom", "style"), core.IntParam("id", id))
			return store.StyleDecisionRow{}, &gateOutcome{failCode(native, internal, "introuvable", reason, wantJSON, stdout, stderr)} //nolint:misspell // internal error code
		}
		return store.StyleDecisionRow{}, &gateOutcome{failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)}
	}
	return row, nil
}
