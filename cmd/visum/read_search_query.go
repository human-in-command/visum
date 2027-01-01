package main

import (
	"context"
	"io"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/onnx"
	"github.com/human-in-command/visum/internal/store"
)

func searchONNXSettings(conf *core.INIFile) onnx.Settings {
	runtimeDir := expandUser(orDefault(conf.Opt(core.SectionSearch, "runtime"), "~/.local/share/assistant/onnxruntime"))
	modelsDir := expandUser(orDefault(conf.Opt(core.SectionSearch, core.KeyModelsDir), "~/.local/share/assistant/modeles"))
	model := orDefault(strings.TrimSpace(conf.Opt(core.SectionSearch, core.KeyModel)), core.DefaultSearchModel)
	threads := confIntValue(conf, core.SectionSearch, "threads", 2)
	nice := confIntValue(conf, core.SectionSearch, "nice", 15)
	batchSize := confIntValue(conf, core.SectionSearch, core.KeyBatch, 8)
	pauseMS := confIntValue(conf, core.SectionSearch, "pause_ms", 100)
	budgetPass := confFloatValue(conf, core.SectionSearch, core.KeyPassBudgetS, 20.0)
	timeoutS := confFloatValue(conf, core.SectionSearch, "timeout_s", 120.0)
	active := core.BoolINI(conf.Opt(core.SectionSearch, core.KeyActive), true)
	return onnx.Settings{
		RuntimeDir:  runtimeDir,
		ModelDir:    filepath.Join(modelsDir, model),
		Model:       model,
		Threads:     threads,
		Nice:        nice,
		BatchSize:   batchSize,
		PauseMS:     pauseMS,
		BudgetPassS: budgetPass,
		TimeoutS:    timeoutS,
		Active:      active,
		GOOS:        runtime.GOOS,
		GOARCH:      runtime.GOARCH,
	}
}

func confFloatValue(conf *core.INIFile, section, key string, fallback float64) float64 {
	raw := strings.TrimSpace(conf.Opt(section, key))
	if raw == "" {
		return fallback
	}
	val, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return fallback
	}
	return val
}

type resolvedSearchQuery struct {
	query         string
	types         []string
	personID      *int64
	personProfile *store.PersonProfile
	sinceISO      *string
	filters       store.CoverageFilters
	exclude       map[core.SearchKey]bool
	limit         int
	warnings      []string
}

func resolveSearchQuery(ctx context.Context, native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) (resolvedSearchQuery, int, bool) {
	query := strings.Join(v.positionals, " ")
	if strings.TrimSpace(query) == "" {
		reason := native.rt.tr.T("msg.services_recherche.usage") //nolint:misspell // internal message key
		return resolvedSearchQuery{}, failUsage(native, internal, reason, wantJSON, stdout, stderr), false
	}
	types, badTypes := searchTypesOf(v)
	if len(badTypes) > 0 {
		reason := native.rt.tr.T("msg.services_recherche.unknown_types", //nolint:misspell // internal message key
			core.StringParam("types", strings.Join(badTypes, ", ")),
			core.StringParam("allowed", strings.Join(core.SearchQueryTypes, ",")))
		return resolvedSearchQuery{}, failUsage(native, internal, reason, wantJSON, stdout, stderr), false
	}
	res := resolvedSearchQuery{query: query, types: types, filters: coverageFiltersOf(v), limit: 10}
	if v.has("personne") { //nolint:misspell // internal dest name
		ref := strings.TrimSpace(v.text("personne")) //nolint:misspell // internal dest name
		shown, err := native.db.PersonShow(ctx, ref, native.rt.loc)
		if err != nil {
			return resolvedSearchQuery{}, personFailure(native, internal, ref, err, wantJSON, stdout, stderr), false
		}
		id := shown.Profile.ID
		res.personID = &id
		profileCopy := shown.Profile
		res.personProfile = &profileCopy
		if shown.ResolutionNote != "" {
			res.warnings = append(res.warnings, personResolvedWarning(native, ref, id, shown.Profile.Name, shown.Profile.Slug))
		}
	}
	if v.has("depuis") { //nolint:misspell // internal dest name
		bound, err := searchSinceBound(v.text("depuis"), native) //nolint:misspell // internal dest name
		if err != nil {
			return resolvedSearchQuery{}, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), false
		}
		res.sinceISO = &bound
	}
	exclude, err := native.db.SearchScopeExclude(ctx, res.filters)
	if err != nil {
		return resolvedSearchQuery{}, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), false
	}
	res.exclude = exclude
	if value := v.limitPtr("limite"); value != nil && *value != 0 { //nolint:misspell // internal dest name
		res.limit = *value
	}
	return res, 0, true
}

func containsSearchType(types []string, table string) bool {
	for _, candidate := range types {
		if candidate == table {
			return true
		}
	}
	return false
}

func searchTypesOf(v *leafValues) ([]string, []string) {
	raw := v.text("types")
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	types := []string{}
	bad := []string{}
	for _, token := range strings.Split(raw, ",") {
		token = strings.TrimSpace(token)
		if token == "" {
			continue
		}
		if token == "regle" { //nolint:misspell // internal table name, shared with Python
			token = "rule"
		}
		if internal, ok := choiceInternal(core.SearchQueryTypes, token); ok {
			types = append(types, internal)
		} else {
			bad = append(bad, token)
		}
	}
	return types, bad
}

func searchSinceBound(text string, native nativeRead) (string, error) {
	trimmed := strings.TrimSpace(text)
	if day, month, year, ok := parseSlashDate(trimmed); ok {
		if year == 0 {
			year = native.now.In(native.rt.loc).Year()
		}
		at := time.Date(year, time.Month(month), day, 0, 0, 0, 0, native.rt.loc)
		return core.ToUTCISO(at), nil
	}
	at, err := core.ParseHuman(trimmed, native.rt.loc)
	if err != nil {
		reason := native.rt.tr.T("msg.services_memoire.bad_date", core.StringParam("texte", text)) //nolint:misspell // internal message key and param name
		return "", &core.AppError{Code: "usage", Reason: reason}
	}
	return core.ToUTCISO(at), nil
}

func parseSlashDate(text string) (int, int, int, bool) {
	parts := strings.Split(text, "/")
	if len(parts) != 2 && len(parts) != 3 {
		return 0, 0, 0, false
	}
	values := []int{}
	for _, part := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || n <= 0 {
			return 0, 0, 0, false
		}
		values = append(values, n)
	}
	year := 0
	if len(values) == 3 {
		year = values[2]
	}
	if values[0] > 31 || values[1] > 12 {
		return 0, 0, 0, false
	}
	return values[0], values[1], year, true
}
