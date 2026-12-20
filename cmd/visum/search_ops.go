// Native Go handlers for `search index`, `search state`, and `search install` (issue #486):
// zero Python runtime, zero virtualenv, native ONNX Runtime + quantized model management and
// budgeted local vector indexing.
package main

import (
	"context"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/onnx"
	"github.com/human-in-command/visum/internal/store"
)

// searchIndexVerb answers `visum search index [--budget-seconds S] [--all] [--dry-run]`.
func searchIndexVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	settings := searchONNXSettings(native.rt.conf)
	var budget *float64
	if v.has("budget_secondes") { //nolint:misspell // internal dest name
		raw := strings.TrimSpace(v.text("budget_secondes")) //nolint:misspell // internal dest name
		parsed, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return failUsage(native, internal, "argument --budget-seconds: invalid float value: '"+raw+"'", wantJSON, stdout, stderr)
		}
		budget = &parsed
	} else if !v.flag("tout") { //nolint:misspell // internal dest name
		val := settings.BudgetPassS
		budget = &val
	}
	report, err := native.db.SearchIndex(context.Background(), store.SearchIndexOptions{
		Model:         settings.Model,
		BatchSize:     settings.BatchSize,
		PauseMS:       settings.PauseMS,
		BudgetSeconds: budget,
		All:           v.flag("tout"),  //nolint:misspell // internal dest name
		DryRun:        v.flag("a_sec"), //nolint:misspell // internal dest name
		Active:        settings.Active,
		Force:         true,
		Now:           nowISO(native),
		EmbedderFactory: func() (core.Embedder, func() error, error) {
			emb, err := onnx.NewEmbedder(settings)
			if err != nil {
				return nil, nil, err
			}
			return emb, emb.Close, nil
		},
	})
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	return succeed(native, internal, searchIndexValue(native, report), nil, wantJSON, stdout, stderr)
}

func searchIndexValue(native nativeRead, report store.SearchIndexReport) core.Value {
	reasonVal := core.NullValue()
	switch report.ReasonKind {
	case "disabled":
		reasonVal = core.StringValue(native.rt.tr.T("msg.services_recherche.disabled")) //nolint:misspell // internal message key
	case "zero_budget":
		reasonVal = core.StringValue(native.rt.tr.T("msg.services_recherche.zero_budget")) //nolint:misspell // internal message key
	case "recent_failure":
		reasonVal = core.StringValue(native.rt.tr.T("msg.services_recherche.recent_failure", //nolint:misspell // internal message key
			core.StringParam("detail", report.ReasonDetail)))
	default:
		if report.Reason != nil {
			reasonVal = core.StringValue(*report.Reason)
		}
	}
	obj := core.NewOrderedObject(
		fld("modele", core.StringValue(report.Model)),                            //nolint:misspell // internal key, translated at the boundary
		fld("indexes_cette_passe", core.IntValue(int64(report.IndexedThisPass))), //nolint:misspell // internal key, translated at the boundary
		fld("reporte", core.BoolValue(report.Postponed)),                         //nolint:misspell // internal key, translated at the boundary
		fld("raison", reasonVal),                                                 //nolint:misspell // internal key, translated at the boundary
	)
	if report.HasCounts {
		obj.Set("documents", core.IntValue(int64(report.Documents)))
		obj.Set("nouveaux", core.IntValue(int64(report.New)))                   //nolint:misspell // internal key, translated at the boundary
		obj.Set("modifies", core.IntValue(int64(report.Modified)))              //nolint:misspell // internal key, translated at the boundary
		obj.Set("inchanges", core.IntValue(int64(report.Unchanged)))            //nolint:misspell // internal key, translated at the boundary
		obj.Set("orphelins", core.IntValue(int64(report.Orphans)))              //nolint:misspell // internal key, translated at the boundary
		obj.Set("en_attente_avant", core.IntValue(int64(report.PendingBefore))) //nolint:misspell // internal key, translated at the boundary
		obj.Set("a_decouper_avant", core.IntValue(int64(report.ToSplitBefore))) //nolint:misspell // internal key, translated at the boundary
	}
	if report.DryRun {
		obj.Set("a_sec", core.BoolValue(true)) //nolint:misspell // internal key, translated at the boundary
		return core.ObjectValue(obj)
	}
	if report.HasTiming {
		obj.Set("duree_s", core.FloatValue(report.DurationS)) //nolint:misspell // internal key, translated at the boundary
		if report.ThroughputPerS != nil {
			obj.Set("debit_par_s", core.FloatValue(*report.ThroughputPerS)) //nolint:misspell // internal key, translated at the boundary
		} else {
			obj.Set("debit_par_s", core.NullValue()) //nolint:misspell // internal key, translated at the boundary
		}
		obj.Set("en_attente_apres", core.IntValue(int64(report.PendingAfter)))      //nolint:misspell // internal key, translated at the boundary
		obj.Set("decoupes_cette_passe", core.IntValue(int64(report.SplitThisPass))) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ObjectValue(obj)
}

// searchStateVerb answers `visum search state`.
func searchStateVerb(native nativeRead, _ *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	settings := searchONNXSettings(native.rt.conf)
	instStatus := onnx.InspectInstallation(settings)
	state, err := native.db.SearchState(context.Background(), settings.Model, native.rt.loc)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	return succeed(native, internal, searchStateValue(instStatus, state), nil, wantJSON, stdout, stderr)
}

func searchStateValue(inst onnx.InstallStatus, state store.SearchStateReport) core.Value {
	byType := core.NewOrderedObject()
	for _, table := range state.ByTypeOrder {
		c := state.ByType[table]
		byType.Set(table, objectOf(
			fld("documents", core.IntValue(int64(c.Documents))),
			fld("indexes", core.IntValue(int64(c.Indexed))),    //nolint:misspell // internal key, translated at the boundary
			fld("en_attente", core.IntValue(int64(c.Pending))), //nolint:misspell // internal key, translated at the boundary
		))
	}
	lastBatch := core.NullValue()
	if state.LastBatch != nil {
		tp := core.NullValue()
		if state.LastBatch.ThroughputPerS != nil {
			tp = core.FloatValue(*state.LastBatch.ThroughputPerS)
		}
		lastBatch = objectOf(
			fld("le", core.StringValue(state.LastBatch.At)),
			fld("documents", core.IntValue(int64(state.LastBatch.Documents))),
			fld("duree_s", core.FloatValue(state.LastBatch.DurationS)), //nolint:misspell // internal key, translated at the boundary
			fld("debit_par_s", tp), //nolint:misspell // internal key, translated at the boundary
			fld("en_attente_apres", core.IntValue(int64(state.LastBatch.PendingAfter))), //nolint:misspell // internal key, translated at the boundary
			fld("le_paris", nullableTextValue(state.LastBatch.AtLocal)),                 //nolint:misspell // internal key, translated at the boundary
		)
	}
	obj := core.NewOrderedObject(
		fld("installation", installStatusValue(inst)),
		fld("modele", core.StringValue(state.Model)), //nolint:misspell // internal key, translated at the boundary
		fld("documents", core.IntValue(int64(state.Documents))),
		fld("indexes", core.IntValue(int64(state.Indexed))),                        //nolint:misspell // internal key, translated at the boundary
		fld("en_attente", core.IntValue(int64(state.Pending))),                     //nolint:misspell // internal key, translated at the boundary
		fld("a_decouper", core.IntValue(int64(state.ToSplit))),                     //nolint:misspell // internal key, translated at the boundary
		fld("modifies_a_reindexer", core.IntValue(int64(state.ModifiedToReindex))), //nolint:misspell // internal key, translated at the boundary
		fld("orphelins", core.IntValue(int64(state.Orphans))),                      //nolint:misspell // internal key, translated at the boundary
		fld("par_type", core.ObjectValue(byType)),                                  //nolint:misspell // internal key, translated at the boundary
		fld("octets_vecteurs", core.IntValue(state.VectorBytes)),                   //nolint:misspell // internal key, translated at the boundary
		fld("dernier_lot", lastBatch),                                              //nolint:misspell // internal key, translated at the boundary
	)
	if state.LastFailure != nil {
		obj.Set("dernier_echec", objectOf( //nolint:misspell // internal key, translated at the boundary
			fld("raison", core.StringValue(state.LastFailure.Reason)),     //nolint:misspell // internal key, translated at the boundary
			fld("le_paris", nullableTextValue(state.LastFailure.AtLocal)), //nolint:misspell // internal key, translated at the boundary
		))
	}
	return core.ObjectValue(obj)
}

func installStatusValue(status onnx.InstallStatus) core.Value {
	var rtVer = core.NullValue()
	if status.RuntimeVersion != "" {
		rtVer = core.StringValue(status.RuntimeVersion)
	}
	shaVal := core.NullValue()
	if len(status.SHA256) > 0 {
		shaObj := core.NewOrderedObject()
		keys := make([]string, 0, len(status.SHA256))
		for k := range status.SHA256 {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			shaObj.Set(k, core.StringValue(status.SHA256[k]))
		}
		shaVal = core.ObjectValue(shaObj)
	}
	return objectOf(
		fld("installe", core.BoolValue(status.Installed)), //nolint:misspell // internal key, translated at the boundary
		fld("manque", strListValue(status.Missing)),       //nolint:misspell // internal key, translated at the boundary
		fld("runtime_dir", core.StringValue(status.RuntimeDir)),
		fld("runtime_lib", core.StringValue(status.RuntimeLib)),
		fld("runtime_version", rtVer),
		fld("runtime_size_mb", core.FloatValue(status.RuntimeSizeMB)),
		fld("dossier_modele", core.StringValue(status.ModelDir)),     //nolint:misspell // internal key, translated at the boundary
		fld("taille_modele_mo", core.FloatValue(status.ModelSizeMB)), //nolint:misspell // internal key, translated at the boundary
		fld("sha256", shaVal),
		fld("modele", core.StringValue(status.Model)), //nolint:misspell // internal key, translated at the boundary
	)
}

// searchInstallVerb answers `visum search install [--dry-run] [--force]`.
func searchInstallVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	settings := searchONNXSettings(native.rt.conf)
	inst := searchInstaller()
	res, err := inst.Install(context.Background(), settings, v.flag("a_sec"), v.flag("forcer")) //nolint:misspell // internal dest names
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	if res.DryRun {
		data := objectOf(
			fld("a_sec", core.BoolValue(true)),                         //nolint:misspell // internal key, translated at the boundary
			fld("deja_installe", core.BoolValue(res.AlreadyInstalled)), //nolint:misspell // internal key, translated at the boundary
			fld("plan", strListValue(res.Plan)),
			fld("etat", installStatusValue(res.State)), //nolint:misspell // internal key, translated at the boundary
		)
		return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
	}
	smokeVal := core.NullValue()
	if res.SmokeTest != nil {
		smokeVal = objectOf(
			fld("fr_en", core.FloatValue(res.SmokeTest.FrEn)),
			fld("fr_sans_rapport", core.FloatValue(res.SmokeTest.FrUnrelated)), //nolint:misspell // internal key, translated at the boundary
			fld("ok", core.BoolValue(res.SmokeTest.OK)),
			fld("dim", core.IntValue(int64(res.SmokeTest.Dim))),
		)
	}
	data := objectOf(
		fld("installe", core.BoolValue(res.Installed)), //nolint:misspell // internal key, translated at the boundary
		fld("test_de_fumee", smokeVal),                 //nolint:misspell // internal key, translated at the boundary
		fld("duree_s", core.FloatValue(res.DurationS)), //nolint:misspell // internal key, translated at the boundary
		fld("journal", strListValue(res.Log)),          //nolint:misspell // internal key, translated at the boundary
		fld("etat", installStatusValue(res.State)),     //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}
