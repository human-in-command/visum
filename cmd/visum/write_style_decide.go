// Owner-gated style decisions: the state conflict and `--approval` are checked before any write.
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

func styleValidateDecl() commandDecl {
	return commandDecl{
		options: []optDecl{
			approvalOption(true),
			{flag: "--correct", dest: "corrige", kind: optAppendText, convert: correctionKey, help: "arg.style valider.corrige"}, //nolint:misspell // internal dest name
		},
		positionals: []posDecl{{name: "id", required: true, help: "arg.style validate.id"}},
	}
}

func styleRefuseDecl() commandDecl {
	return commandDecl{
		options:     []optDecl{approvalOption(true)},
		positionals: []posDecl{{name: "id", required: true, help: "arg.style refuse.id"}},
	}
}

func styleValidateVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	row, outcome := styleDecisionRow(native, v, internal, wantJSON, stdout, stderr)
	if outcome != nil {
		return outcome.code
	}
	if err := core.CheckStyleValidatable(row.Line, native.rt.tr); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	corrections, renamed := styleCorrectionsStored(v.all("corrige"), native.rt.tr) //nolint:misspell // internal dest name
	if len(renamed) > 0 {
		reason := native.rt.tr.T("msg.services_style.invalid_corrections",
			core.StringParam("erreurs", strings.Join(renamed, native.rt.tr.ListSeparator()))) //nolint:misspell // message parameter name, shared with Python
		return failCode(native, internal, "usage", reason, wantJSON, stdout, stderr)
	}
	hasCorr, values, err := core.StyleApplyCorrections(row.Line, corrections, native.rt.tr)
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
