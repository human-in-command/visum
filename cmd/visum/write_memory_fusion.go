package main

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func mergeDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "keep", required: true, help: "arg.personne fusionner.garde"}, {name: "absorbed", required: true, help: "arg.personne fusionner.absorbe"}},
		options: []optDecl{
			{flag: "--dry-run", dest: "a_sec", kind: optFlag, help: "arg.simuler"},                                       //nolint:misspell // internal dest name
			{flag: "--force-nature", dest: "forcer_nature", kind: optFlag, help: "arg.personne fusionner.forcer-nature"}, //nolint:misspell // internal dest name
			approvalOptionAs(false, "arg.personne fusionner.parole"),
		},
	}
}

func mergePreviewDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "id", required: true, help: "arg.personne fusion-voir.id"}},
		options:     []optDecl{{flag: "--ids", dest: "ids", kind: optFlag, help: "arg.personne fusion-voir.ids"}},
	}
}

func duplicatesDecl() commandDecl {
	return commandDecl{
		options: []optDecl{{flag: "--limit", dest: "limite", kind: optInt, help: "arg.limite"}}, //nolint:misspell // internal dest name
	}
}

func distinctDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "personne", required: true, help: "arg.personne distinguer.personne"}, {name: "autre", required: true, help: "arg.personne distinguer.autre"}}, //nolint:misspell // internal positional names
	}
}

func mergeVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	rule := native.rt.tr.T("msg.services_fusion.rule_label") //nolint:misspell // internal message key
	uncovered, err := native.db.FusionCoverage(context.Background())
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	if len(uncovered) > 0 {
		return fusionCoverageFailure(native, internal, uncovered, rule, wantJSON, stdout, stderr)
	}
	garde, code, ok := resolveWritePerson(native, v.pos(0), internal, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	absorbe, code, ok := resolveWritePerson(native, v.pos(1), internal, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	refusals := core.FusionCheck(fusionCheckOf(garde), fusionCheckOf(absorbe),
		v.flag("forcer_nature"), native.rt.tr) //nolint:misspell // internal dest name
	if len(refusals) > 0 {
		for i := range refusals {
			refusals[i].Rule = rule
		}
		return writeFailure(internal, core.NewRefusals(refusals...), native.now, native.rt.loc,
			native.rt.tr, wantJSON, stdout, stderr)
	}
	dryRun := v.flag("a_sec") //nolint:misspell // internal dest name
	var paroleID int64
	if !dryRun {
		paroleID, code, ok = memoryApproval(native, v, internal, false, wantJSON, stdout, stderr)
		if !ok {
			return code
		}
	}
	result, err := native.db.MergePerson(context.Background(), store.MergePersonInput{
		GardeID: garde.ID, AbsorbeID: absorbe.ID, DryRun: dryRun, ParoleID: paroleID,
		By: v.globals.actor, Now: nowISO(native),
	}, native.rt.tr)
	if err != nil {
		var refused *core.RefusalsError
		if errors.As(err, &refused) {
			return writeFailure(internal, refused, native.now, native.rt.loc, native.rt.tr, wantJSON, stdout, stderr)
		}
		var coverage *store.FusionCoverageError
		if errors.As(err, &coverage) {
			return fusionCoverageFailure(native, internal, coverage.Columns, rule, wantJSON, stdout, stderr)
		}
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	native.db.KeepApproval(paroleID)
	fields := []core.Field{
		fld("fusion", fusionIDValue(result.FusionID)),
		fld("a_sec", core.BoolValue(result.DryRun)),
		fld("garde", mergeBriefValue(result.Garde)),
		fld("absorbe", mergeBriefValue(result.Absorbe)),
		fld("comptes_actions", core.ObjectValue(result.Counts)),
		fld("comptes_avant", core.ObjectValue(result.Before)),
		fld("comptes_apres", core.ObjectValue(result.After)),
		fld("conflits", fusionConflictsValue(result.Conflicts)),
		fld("alias_ajoutes", fusionAliasNamesValue(result.AliasAdded)), //nolint:misspell // internal key, translated at the boundary
	}
	if result.DryRun {
		fields = append(fields, fld("note", core.StringValue(
			native.rt.tr.T("msg.services_fusion.dry_run_nothing_written")))) //nolint:misspell // internal message key
	} else {
		fields = append(fields, fld("rejeu", core.StringValue(
			native.rt.tr.T("msg.services_fusion.replay_refused", core.IntParam("id", *result.FusionID))))) //nolint:misspell // internal message key
	}
	var warnings []string
	if result.NameCrossesSpaces {
		warnings = append(warnings, native.rt.tr.T("msg.services_fusion.name_crosses_spaces"))
	}
	return succeed(native, internal, objectOf(fields...), warnings, wantJSON, stdout, stderr)
}

func mergePreviewVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ref := pythonStrip(v.pos(0))
	result, err := native.db.MergePreview(context.Background(), ref, v.flag("ids"), native.rt.loc)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrMergeIDNotNumeric):
			reason := native.rt.tr.T("msg.services_fusion.numeric_id_expected") //nolint:misspell // internal message key
			return failUsage(native, internal, reason, wantJSON, stdout, stderr)
		case errors.Is(err, store.ErrMergeNotFound):
			reason := native.rt.tr.T("msg.services_fusion.merge_not_found", core.StringParam("id", ref)) //nolint:misspell // internal message key
			return failCode(native, internal, "introuvable", reason, wantJSON, stdout, stderr)           //nolint:misspell // internal error code
		default:
			return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
		}
	}
	data := objectOf(
		fld("fusion", core.IntValue(result.FusionID)),
		fld("le", nullableTextValue(result.At)),
		fld("par", core.StringValue(result.By)),
		fld("a_sec", core.BoolValue(result.DryRun)),
		fld("garde", mergeBriefValuePtr(result.Garde)),
		fld("absorbe", mergeBriefValuePtr(result.Absorbe)),
		fld("alias_ajoutes", stringListValue(result.AliasAdded)), //nolint:misspell // internal key, translated at the boundary
		fld("actions", core.ObjectValue(result.Actions)),
		fld("comptes_avant", result.Before),
		fld("comptes_apres", result.After),
		fld("pour_defaire_a_la_main", core.StringValue( //nolint:misspell // internal key, translated at the boundary
			native.rt.tr.T("msg.services_fusion.undo_by_hand"))), //nolint:misspell // internal message key
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

func duplicatesVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	limit := 30
	if value := v.limitPtr("limite"); value != nil { //nolint:misspell // internal dest name
		limit = *value
	}
	result, err := native.db.PersonDuplicates(context.Background(), limit, native.rt.tr)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	candidates := make([]core.Value, 0, len(result.Candidates))
	for _, candidate := range result.Candidates {
		candidates = append(candidates, objectOf(
			fld("a", mergeBriefValue(candidate.A)),
			fld("b", mergeBriefValue(candidate.B)),
			fld("raisons", stringListValue(candidate.Reasons)),           //nolint:misspell // internal key, translated at the boundary
			fld("meme_nature", core.BoolValue(candidate.SameNature)),     //nolint:misspell // internal key, translated at the boundary
			fld("pour_reunir", core.StringValue(candidate.MergeCmd)),     //nolint:misspell // internal key, translated at the boundary
			fld("pour_ecarter", core.StringValue(candidate.DistinctCmd)), //nolint:misspell // internal key, translated at the boundary
		))
	}
	data := objectOf(
		fld("total", core.IntValue(int64(result.Total))),
		fld("affiches", core.IntValue(int64(result.Shown))),
		fld("candidats", core.ListValue(candidates)), //nolint:misspell // internal key, translated at the boundary
		fld("note", core.StringValue(result.Note)),
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

func distinctVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	first, code, ok := resolveWritePerson(native, v.pos(0), internal, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	second, code, ok := resolveWritePerson(native, v.pos(1), internal, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	if first.ID == second.ID {
		reason := native.rt.tr.T("msg.fusion.two_people_expected", core.IntParam("id", first.ID)) //nolint:misspell // internal message key
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	result, err := native.db.DistinctPersons(context.Background(), first.ID, second.ID, v.globals.actor)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	data := objectOf(
		fld("personnes", core.ListValue([]core.Value{mergeBriefValue(result.Persons[0]), mergeBriefValue(result.Persons[1])})),
		fld("deja_distinctes", core.BoolValue(result.Already)), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

func fusionCoverageFailure(native nativeRead, internal string, uncovered []string, rule string,
	wantJSON bool, stdout, stderr io.Writer) int {
	reason := native.rt.tr.T("msg.services_fusion.schema_not_covered", //nolint:misspell // internal message key
		core.StringParam("colonnes", strings.Join(uncovered, ", ")))
	return writeFailure(internal, core.NewRefusals(core.Refusal{
		Code: "schema_non_couvert", Reason: reason, Rule: rule, //nolint:misspell // internal error code
	}), native.now, native.rt.loc, native.rt.tr, wantJSON, stdout, stderr)
}

func fusionCheckOf(person store.PersonWriteRef) core.FusionCheckPerson {
	return core.FusionCheckPerson{
		ID: person.ID, Slug: person.Slug, Nature: person.Nature,
		IsOwner: person.IsOwner, MergedInto: person.MergedInto, Archived: person.Archived, Seal: person.Seal,
	}
}

// Null for a dry run.
func fusionIDValue(id *int64) core.Value {
	if id == nil {
		return core.NullValue()
	}
	return core.IntValue(*id)
}

func mergeBriefValue(brief store.MergeBrief) core.Value {
	return objectOf(
		fld("id", core.IntValue(brief.ID)),
		fld("slug", core.StringValue(brief.Slug)),
		fld("nom", core.StringValue(brief.Name)), //nolint:misspell // internal key, translated at the boundary
		fld("nature", core.StringValue(brief.Nature)),
	)
}

// Null when the row is gone.
func mergeBriefValuePtr(brief *store.MergeBrief) core.Value {
	if brief == nil {
		return core.NullValue()
	}
	return mergeBriefValue(*brief)
}

func fusionConflictsValue(conflicts []core.FusionAction) core.Value {
	items := make([]core.Value, 0, len(conflicts))
	for _, conflict := range conflicts {
		raison := core.NullValue()
		if conflict.Reason != nil {
			raison = core.StringValue(*conflict.Reason)
		}
		items = append(items, objectOf(
			fld("table", core.StringValue(conflict.Table)),
			fld("colonne", core.StringValue(conflict.Column)), //nolint:misspell // internal key, translated at the boundary
			fld("id", core.IntValue(conflict.ID)),
			fld("action", core.StringValue(conflict.Action)),
			fld("raison", raison),                        //nolint:misspell // internal key, translated at the boundary
			fld("reste", core.BoolValue(conflict.Reste)), //nolint:misspell // internal key, translated at the boundary
		))
	}
	return core.ListValue(items)
}

func fusionAliasNamesValue(aliases []core.FusionNewAlias) core.Value {
	texts := make([]core.Value, 0, len(aliases))
	for _, alias := range aliases {
		texts = append(texts, core.StringValue(alias.Alias))
	}
	return core.ListValue(texts)
}
