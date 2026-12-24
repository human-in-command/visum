// Native Go `search` CLI entry point (issues #402 and #486): hybrid local semantic + FTS5 lexical
// search, scoped reads (`--space`, `--category`, `--account`, `--tool`), and the `index`, `state`,
// and `install` subcommands — zero Python runtime, zero virtualenv, and zero Python hand-over.
// When the native ONNX runtime or model is not installed (or the index is empty), `search` degrades
// cleanly to FTS5 lexical results with the reference reason and warning.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/onnx"
	"github.com/human-in-command/visum/internal/store"
)

// searchSubcommands are the native subcommands of `search`.
var searchSubcommands = map[string]bool{"index": true, "state": true, "install": true}

// searchInstaller is the installer used by `search install` (replaced by tests for offline runs).
var searchInstaller = onnx.DefaultInstaller

// runSearch answers the `search` command and its `index`, `state`, and `install` subcommands
// entirely in Go without delegating to Python.
func runSearch(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	before, invalidBefore := parseBeforeGlobals(argv, req.index)
	if invalidBefore != "" {
		return writeUsage(argv, nil, invalidActorReason(invalidBefore), stdout, stderr)
	}
	const internal = "recherche" //nolint:misspell // internal command name, translated at the boundary
	const public = "search"
	decl := searchCommandDecl()
	tokens := argv[req.index+1:]
	parsed := parseCommandArgs(tokens, before, decl)
	if parsed.help {
		return writeSearchHelp(prog0, stdout)
	}
	if parsed.missingOpt != "" {
		return writeUsage(argv, stringPointer(public), "argument "+parsed.missingOpt+": expected one argument", stdout, stderr)
	}
	if parsed.invalidAs != "" {
		return writeUsage(argv, stringPointer(public), invalidActorReason(parsed.invalidAs), stdout, stderr)
	}
	if parsed.errReason != "" {
		return writeUsage(argv, stringPointer(public), parsed.errReason, stdout, stderr)
	}
	if len(parsed.unknown) > 0 {
		return writeUsage(argv, nil, unrecognizedReason(parsed.unknown), stdout, stderr)
	}
	wantJSON := parsed.globals.json
	native, code, ok := openNativeRead(prog0, internal, argv, parsed.globals, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	defer func() { _ = native.db.Close() }()
	if len(parsed.positionals) == 1 && searchSubcommands[parsed.positionals[0]] {
		if code, done := requireFormRole(native, internal, public, parsed.positionals[0], wantJSON,
			stdout, stderr); done {
			return code
		}
		if native.db.Reach() != nil {
			// the index covers every record: not cut to a reach (#721)
			return writeAppFailure(native, internal, core.OutsideReachError(
				"`search "+parsed.positionals[0]+"` is not cut to a reach: run it with an unrestricted key"),
				wantJSON, stdout, stderr)
		}
		switch parsed.positionals[0] {
		case "index":
			return searchIndexVerb(native, &parsed, internal, wantJSON, stdout, stderr)
		case "state":
			return searchStateVerb(native, &parsed, internal, wantJSON, stdout, stderr)
		case "install":
			return searchInstallVerb(native, &parsed, internal, wantJSON, stdout, stderr)
		}
	}
	return searchVerb(native, &parsed, internal, wantJSON, stdout, stderr)
}

func searchCommandDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "texte", variadic: true, public: "text", help: "arg.recherche.texte"}}, //nolint:misspell // internal positional name
		options: []optDecl{
			{flag: "--types", dest: "types", kind: optText, help: "arg.recherche.types"},
			{flag: "--limit", dest: "limite", kind: optInt, help: "arg.limite"},                                                         //nolint:misspell // internal dest name
			{flag: "--since", dest: "depuis", kind: optText, help: "arg.recherche.depuis"},                                              //nolint:misspell // internal dest name
			{flag: "--person", dest: "personne", kind: optText, help: "arg.recherche.personne"},                                         //nolint:misspell // internal dest name
			{flag: "--space", dest: "espace", kind: optText, help: "arg.espace"},                                                        //nolint:misspell // internal dest name
			{flag: "--category", dest: "categorie", kind: optChoice, choices: []string{"perso", "pro", "autre"}, help: "arg.categorie"}, //nolint:misspell // internal dest name and stored category values, shared with Python
			{flag: "--account", dest: "compte", kind: optText, help: "arg.compte"},                                                      //nolint:misspell // internal dest name
			{flag: "--tool", dest: "outil", kind: optText, help: "arg.outil"},                                                           //nolint:misspell // internal dest name
			{flag: "--with-automated", dest: "avec_automates", kind: optFlag, help: "arg.recherche.avec-automates"},                     //nolint:misspell // internal dest name
			{flag: "--budget-seconds", dest: "budget_secondes", kind: optText, help: "arg.recherche.budget-secondes"},                   //nolint:misspell // internal dest name
			{flag: "--all", dest: "tout", kind: optFlag, help: "arg.toutes"},                                                            //nolint:misspell // internal dest name
			{flag: "--dry-run", dest: "a_sec", kind: optFlag, help: "arg.simuler"},                                                      //nolint:misspell // internal dest name
			{flag: "--force", dest: "forcer", kind: optFlag, help: "arg.recherche.forcer"},                                              //nolint:misspell // internal dest name
		},
	}
}

// writeSearchHelp prints native Go help for `visum search --help`.
func writeSearchHelp(prog0 string, stdout io.Writer) int {
	tr, err := core.NewTranslator(os.Getenv("VISUM_LANG"))
	if err != nil {
		tr, _ = core.NewTranslator(core.DefaultLanguage)
	}
	text := fmt.Sprintf(`usage: %s search [options] [query | index | state | install]

%s

positional arguments:
  query                  %s

options:
  -h, --help             show this help message and exit
  --types TYPES          %s
  --limit LIMIT          maximum number of results (default: 10)
  --since SINCE          %s
  --person PERSON        %s
  --space SPACE          target or filter space (slug or name)
  --category CATEGORY    space category (perso|pro|autre)
  --account ACCOUNT      target or filter account (slug or identifier)
  --tool TOOL            target or filter tool (e.g. outlook, teams, gmail, gcal)
  --with-automated       %s
  --budget-seconds S     %s
  --all                  %s
  --dry-run              %s
  --force                %s
`,
		prog0,
		tr.T("cmd.recherche"),
		tr.T("arg.recherche.texte"),
		tr.T("arg.recherche.types"),
		tr.T("arg.recherche.depuis"),
		tr.T("arg.recherche.personne"),
		tr.T("arg.recherche.avec-automates"),
		tr.T("arg.recherche.budget-secondes"),
		tr.T("arg.recherche.tout"),
		tr.T("arg.recherche.a-sec"),
		tr.T("arg.recherche.forcer"),
	)
	_, err = io.WriteString(stdout, text)
	return outcome(exitOK, err)
}

// searchONNXSettings reads the `[recherche]` section of assistant.ini for the native Go ONNX engine.
func searchONNXSettings(conf *core.INIFile) onnx.Settings {
	runtimeDir := expandUser(orDefault(conf.Opt("recherche", "runtime"), "~/.local/share/assistant/onnxruntime"))
	modelsDir := expandUser(orDefault(conf.Opt("recherche", "modeles"), "~/.local/share/assistant/modeles"))
	model := orDefault(strings.TrimSpace(conf.Opt("recherche", "modele")), core.DefaultSearchModel)
	threads := confIntValue(conf, "recherche", "threads", 2)
	nice := confIntValue(conf, "recherche", "nice", 15)
	batchSize := confIntValue(conf, "recherche", "lot", 8)
	pauseMS := confIntValue(conf, "recherche", "pause_ms", 100)
	budgetPass := confFloatValue(conf, "recherche", "budget_passe_s", 20.0)
	timeoutS := confFloatValue(conf, "recherche", "timeout_s", 120.0)
	activeRaw := strings.ToLower(strings.TrimSpace(conf.Opt("recherche", "actif")))
	active := activeRaw != "0" && activeRaw != "non" && activeRaw != "false"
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

// searchVerb answers `search "<query>"` natively: hybrid semantic (via native Go ONNX when
// installed and indexed) + FTS5 lexical search, with full channel scoping, echo annotations,
// partial-reading hint, and collection coverage.
func searchVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ctx := context.Background()
	q, code, ok := resolveSearchQuery(ctx, native, v, internal, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	if native.db.Reach() != nil {
		// a key with a reach searches only what the reach cuts (#721)
		if q.types = core.ReachSearchTypesOf(q.types); len(q.types) == 0 {
			return writeAppFailure(native, internal, core.OutsideReachError(
				"a client key with a reach searches messages, events and proposals only"), wantJSON, stdout, stderr)
		}
	}
	settings := searchONNXSettings(native.conf)
	embedder, closer, startupSeconds, engineInitErr := openSearchEmbedderForQuery(ctx, native, settings)
	if closer != nil {
		defer func() { _ = closer() }()
	}
	started := time.Now()
	answer, err := native.db.Search(ctx, store.SearchOptions{
		Query: q.query, Types: q.types, Limit: q.limit, Since: q.sinceISO, PersonID: q.personID,
		WithAutomated: v.flag("avec_automates"), //nolint:misspell // internal dest name
		Embedder:      embedder, Model: settings.Model, Location: native.rt.loc, Exclude: q.exclude,
	})
	if err != nil {
		return searchFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	rankingSeconds := math.Round(time.Since(started).Seconds()*100) / 100
	warnings := q.warnings
	if answer.Semantic == "unavailable" {
		reason := searchSemanticReason(native, settings, answer, engineInitErr)
		answer.SemanticReason = &reason
		warnings = append(warnings, native.rt.tr.T("msg.services_recherche.lexical_only", //nolint:misspell // internal message key
			core.StringParam("raison", reason)))
	}
	echoes, err := searchEchoesForResults(ctx, native.db, answer.Results)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	partialReading, err := searchPartialReadingOf(ctx, native, q)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	var coverage *store.CollectionCoverageBlock
	if len(q.types) == 0 || containsSearchType(q.types, "message") {
		coverage, err = native.db.CollectionCoverage(ctx, q.filters, q.sinceISO, nowISO(native), native.rt.loc, native.rt.tr)
		if err != nil {
			return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
		}
		if coverage != nil {
			warnings = append(warnings, coverage.Warning)
		}
	}
	if len(answer.Results) == 0 {
		warnings = append(warnings, native.rt.tr.T("msg.services_recherche.nothing_found", //nolint:misspell // internal message key
			core.StringParam("prog", native.rt.prog)))
	}
	return succeed(native, internal, searchValue(answer, startupSeconds, rankingSeconds, echoes, partialReading, coverage),
		warnings, wantJSON, stdout, stderr)
}

func searchPartialReadingOf(ctx context.Context, native nativeRead, q resolvedSearchQuery) (string, error) {
	if q.personID == nil || q.personProfile == nil || len(q.exclude) == 0 {
		return "", nil
	}
	partial, err := native.db.SearchPartialReading(ctx, *q.personID, q.personProfile.Nature, q.sinceISO, q.exclude, native.rt.loc)
	if err != nil || partial == nil {
		return "", err
	}
	return partialReadingSentence(partial, q.personProfile.Name, q.personProfile.Slug, native), nil
}

// openSearchEmbedderForQuery opens the native ONNX embedder only when the index has stored vectors
// and all runtime/model files are present on disk.
func openSearchEmbedderForQuery(ctx context.Context, native nativeRead, settings onnx.Settings) (core.Embedder, func() error, float64, error) {
	count, err := native.db.SearchEmbeddingCount(ctx, settings.Model)
	if err != nil {
		return nil, nil, 0, err
	}
	if count == 0 || len(onnx.MissingFiles(settings)) > 0 {
		return nil, nil, 0, nil
	}
	t0 := time.Now()
	emb, err := onnx.NewEmbedder(settings)
	elapsed := math.Round(time.Since(t0).Seconds()*100) / 100
	if err != nil {
		return nil, nil, elapsed, err
	}
	return emb, emb.Close, elapsed, nil
}

func searchEchoesForResults(ctx context.Context, db *store.DB, results []store.SearchResultItem) (map[int64]int64, error) {
	msgIDs := []int64{}
	for _, item := range results {
		if item.Type == "message" {
			msgIDs = append(msgIDs, item.ID)
		}
	}
	return db.SearchMessageEchoes(ctx, msgIDs)
}

// containsSearchType reports whether an internal search type stands in the list.
func containsSearchType(types []string, table string) bool {
	for _, candidate := range types {
		if candidate == table {
			return true
		}
	}
	return false
}

// searchTypesOf is the --types reading: English names to internal tables, the invalid ones named.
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

// searchSinceBound is `_parse_depuis`: DD/MM[/YYYY] in local time, else the human date reading.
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

// parseSlashDate reads DD/MM or DD/MM/YYYY, answering ok=false for anything else.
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

// searchSemanticReason is the lexical-only degradation reason: empty index first, then missing
// native ONNX runtime / model files, then any runtime failure.
func searchSemanticReason(native nativeRead, settings onnx.Settings, answer store.SearchAnswer, initErr error) string {
	tr := native.rt.tr
	count, err := native.db.SearchEmbeddingCount(context.Background(), settings.Model)
	if err == nil && count == 0 {
		return tr.T("msg.services_recherche.empty_index") //nolint:misspell // internal message key
	}
	if missing := onnx.MissingFiles(settings); len(missing) > 0 {
		return tr.T("msg.embeddings.not_installed_missing", core.StringParam("missing", strings.Join(missing, "; "))) //nolint:misspell // internal message key and param name
	}
	if initErr != nil {
		return initErr.Error()
	}
	if answer.SemanticReason != nil {
		return *answer.SemanticReason
	}
	return tr.T("msg.embeddings.not_installed") //nolint:misspell // internal message key
}

// searchFailure maps a search refusal of the store to its catalogue refusal.
func searchFailure(native nativeRead, internal string, err error, wantJSON bool, stdout, stderr io.Writer) int {
	switch {
	case errors.Is(err, store.ErrEmptySearchQuery):
		reason := native.rt.tr.T("msg.services_recherche.empty_query") //nolint:misspell // internal message key
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	case errors.Is(err, store.ErrNoValidSearchType):
		reason := native.rt.tr.T("msg.services_recherche.no_valid_type", //nolint:misspell // internal message key
			core.StringParam("types", strings.Join(core.SearchQueryTypes, ",")))
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	default:
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
}

// searchValue is the answer of `search` (`chercher`).
func searchValue(answer store.SearchAnswer, startupSeconds, rankingSeconds float64,
	echoes map[int64]int64, partialReading string, coverage *store.CollectionCoverageBlock) core.Value {
	obj := core.NewOrderedObject(
		fld("requete_chars", core.IntValue(int64(answer.QueryChars))), //nolint:misspell // internal key, translated at the boundary
		fld("types", strListValue(answer.Types)),
		fld("resultats", searchItemsValue(answer.Results, echoes)), //nolint:misspell // internal key, translated at the boundary
	)
	if len(answer.Automated) > 0 {
		obj.Set("automatiques", searchItemsValue(answer.Automated, nil)) //nolint:misspell // internal key, translated at the boundary
	}
	if len(answer.Records) > 0 {
		obj.Set("fiches", searchItemsValue(answer.Records, nil)) //nolint:misspell // internal key, translated at the boundary
	}
	people := make([]core.Value, len(answer.People))
	for i, person := range answer.People {
		bestScore := core.FloatValue(person.BestScore)
		if person.BestScore == 0 {
			bestScore = core.IntValue(0)
		}
		entry := core.NewOrderedObject(
			fld("personne_id", core.IntValue(person.PersonID)), //nolint:misspell // internal key, translated at the boundary
			fld("nom", nullableTextValue(person.Name)),         //nolint:misspell // internal key, translated at the boundary
			fld("messages", core.IntValue(int64(person.Messages))),
			fld("meilleur_score", bestScore), //nolint:misspell // internal key, translated at the boundary
		)
		if person.Card {
			entry.Set("fiche", core.BoolValue(true)) //nolint:misspell // internal key, translated at the boundary
		}
		people[i] = core.ObjectValue(entry)
	}
	obj.Set("personnes", core.ListValue(people)) //nolint:misspell // internal key, translated at the boundary
	obj.Set("mesures", objectOf(                 //nolint:misspell // internal key, translated at the boundary
		fld("candidats_classes", core.IntValue(int64(answer.Measures.RankedCandidates))),          //nolint:misspell // internal key, translated at the boundary
		fld("demarrage_et_embedding_requete_s", core.FloatValue(startupSeconds)),                  //nolint:misspell // internal key, translated at the boundary
		fld("classement_s", core.FloatValue(rankingSeconds)),                                      //nolint:misspell // internal key, translated at the boundary
		fld("automates_declasses", core.IntValue(int64(answer.Measures.DemotedAutomatedSenders))), //nolint:misspell // internal key, translated at the boundary
	))
	obj.Set("indicatif", core.BoolValue(answer.Indicative)) //nolint:misspell // internal key, translated at the boundary
	semantic := "disponible"                                //nolint:misspell // internal semantic values, shared with Python
	if answer.Semantic != "available" {
		semantic = "indisponible" //nolint:misspell // internal semantic values, shared with Python
	}
	obj.Set("semantique", core.StringValue(semantic)) //nolint:misspell // internal key, translated at the boundary
	if answer.SemanticReason != nil {
		obj.Set("raison_semantique", core.StringValue(*answer.SemanticReason)) //nolint:misspell // internal key, translated at the boundary
	}
	if partialReading != "" {
		obj.Set("lecture_partielle", core.StringValue(partialReading)) //nolint:misspell // internal key, translated at the boundary
	}
	if coverage != nil {
		obj.Set("couverture", coverageValue(coverage)) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ObjectValue(obj)
}

// searchItemsValue is one ranked list of a search answer.
func searchItemsValue(items []store.SearchResultItem, echoes map[int64]int64) core.Value {
	values := make([]core.Value, len(items))
	for i, item := range items {
		values[i] = searchItemValue(item, echoes)
	}
	return core.ListValue(values)
}

// searchItemValue is one search result (`sortie` of `chercher`).
func searchItemValue(item store.SearchResultItem, echoes map[int64]int64) core.Value {
	score := core.NullValue()
	if item.Score != nil {
		score = core.FloatValue(*item.Score)
	}
	obj := core.NewOrderedObject(
		fld("type", core.StringValue(item.Type)),
		fld("id", core.IntValue(item.ID)),
		fld("score", score),
		fld("lexical", core.BoolValue(item.Lexical)),
	)
	if item.Automated {
		obj.Set("automate", core.BoolValue(true)) //nolint:misspell // internal key, shared with Python
	}
	if item.Date != nil {
		obj.Set("date", core.StringValue(*item.Date))
	}
	if item.Person != nil {
		obj.Set("personne", core.StringValue(*item.Person)) //nolint:misspell // internal key, translated at the boundary
	}
	if item.PersonID != nil {
		obj.Set("personne_id", core.IntValue(*item.PersonID)) //nolint:misspell // internal key, translated at the boundary
	}
	if item.Channel != nil {
		obj.Set("canal", core.StringValue(*item.Channel)) //nolint:misspell // internal key, translated at the boundary
	}
	if item.Sender != nil {
		obj.Set("emetteur", core.StringValue(*item.Sender)) //nolint:misspell // internal key, translated at the boundary
	}
	if item.Type == "message" {
		obj.Set("agent", core.BoolValue(item.Agent))
	}
	if item.State != nil {
		obj.Set("etat", core.StringValue(*item.State)) //nolint:misspell // internal key, translated at the boundary
	}
	if item.Answer != nil {
		obj.Set("reponse", core.StringValue(*item.Answer)) //nolint:misspell // internal key, translated at the boundary
	}
	if item.Attachment != nil {
		obj.Set("piece", core.StringValue(*item.Attachment)) //nolint:misspell // internal key, translated at the boundary
	}
	if item.MessageID != nil {
		obj.Set("message_id", core.IntValue(*item.MessageID))
	}
	if item.Author != nil {
		obj.Set("auteur", core.StringValue(*item.Author)) //nolint:misspell // internal key, translated at the boundary
	}
	if item.Excerpt != nil {
		obj.Set("extrait", core.StringValue(*item.Excerpt)) //nolint:misspell // internal key, translated at the boundary
	}
	if item.Link != nil {
		obj.Set("lien", core.StringValue(*item.Link)) //nolint:misspell // internal key, translated at the boundary
	}
	if item.Type == "message" && echoes != nil {
		if orig, ok := echoes[item.ID]; ok {
			obj.Set("echo_de", core.IntValue(orig)) //nolint:misspell // internal key, translated at the boundary
		}
	}
	return core.ObjectValue(obj)
}
