// The native `search` reading (issue #402): the hybrid local search over the store — FTS5
// lexical candidates, with the semantic side when an embedder is installed and launches (the
// worker script belongs to the Python package, so an installed engine stays delegated to
// Python). The writing subcommands (index, state, install) and the space-filtered forms stay
// delegated. An absent engine degrades to the lexical answer with the reference's own reason
// and warning, exactly as Python answers.
package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/platform"
	"github.com/human-in-command/visum/internal/store"
)

// searchSubcommands are the writing forms of `search`, handed to Python.
var searchSubcommands = map[string]bool{"index": true, "state": true, "install": true}

// runSearch answers the bare `search` command.
func runSearch(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	before, invalidBefore := parseBeforeGlobals(argv, req.index)
	if invalidBefore != "" {
		return writeUsage(argv, nil, invalidActorReason(invalidBefore), stdout, stderr)
	}
	const internal = "recherche" //nolint:misspell // internal command name, translated at the boundary
	const public = "search"
	decl := verbDecl{
		internal: internal,
		decl: commandDecl{
			positionals: []posDecl{{name: "texte", variadic: true}}, //nolint:misspell // internal positional name
			options: []optDecl{
				{flag: "--types", dest: "types", kind: optText},
				{flag: "--limit", dest: "limite", kind: optInt},                                                      //nolint:misspell // internal dest name
				{flag: "--since", dest: "depuis", kind: optText},                                                     //nolint:misspell // internal dest name
				{flag: "--person", dest: "personne", kind: optText},                                                  //nolint:misspell // internal dest name
				{flag: "--space", dest: "espace", kind: optText},                                                     //nolint:misspell // internal dest name
				{flag: "--category", dest: "categorie", kind: optChoice, choices: []string{"perso", "pro", "autre"}}, //nolint:misspell // internal dest name and stored category values, shared with Python
				{flag: "--account", dest: "compte", kind: optText},                                                   //nolint:misspell // internal dest name
				{flag: "--tool", dest: "outil", kind: optText},                                                       //nolint:misspell // internal dest name
				{flag: "--with-automated", dest: "avec_automates", kind: optFlag},                                    //nolint:misspell // internal dest name
				{flag: "--budget-seconds", dest: "budget_secondes", kind: optText},                                   //nolint:misspell // internal dest name
				{flag: "--all", dest: "tout", kind: optFlag},                                                         //nolint:misspell // internal dest name
				{flag: "--dry-run", dest: "a_sec", kind: optFlag},                                                    //nolint:misspell // internal dest name
				{flag: "--force", dest: "forcer", kind: optFlag},                                                     //nolint:misspell // internal dest name
			},
		},
		native: searchVerb,
	}
	tokens := argv[req.index+1:]
	parsed := parseCommandArgs(tokens, before, decl.decl)
	if parsed.help {
		return pythonDelegate(argv, stdout, stderr)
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
	if len(parsed.positionals) == 1 && searchSubcommands[parsed.positionals[0]] {
		return pythonDelegate(argv, stdout, stderr)
	}
	if parsed.has("espace") || parsed.has("categorie") || parsed.has("compte") || parsed.has("outil") { //nolint:misspell // internal dest names
		return pythonDelegate(argv, stdout, stderr)
	}
	if searchEngineInstalled() {
		return pythonDelegate(argv, stdout, stderr)
	}
	wantJSON := parsed.globals.json
	native, code, ok := openNativeRead(prog0, internal, argv, parsed.globals, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	defer func() { _ = native.db.Close() }()
	return decl.native(native, &parsed, internal, wantJSON, stdout, stderr)
}

// searchWorkerSettings reads the [recherche] settings the way the reference builds its engine settings.
func searchWorkerSettings(conf *core.INIFile) (store.WorkerSettings, string) {
	venv := expandUser(orDefault(conf.Opt("recherche", "venv"), "~/.local/share/assistant/venv"))
	modelsDir := expandUser(orDefault(conf.Opt("recherche", "modeles"), "~/.local/share/assistant/modeles"))
	model := orDefault(strings.TrimSpace(conf.Opt("recherche", "modele")), core.DefaultSearchModel)
	threads := confIntValue(conf, "recherche", "threads", 2)
	nice := confIntValue(conf, "recherche", "nice", 15)
	settings := store.WorkerSettings{
		Python:   filepath.Join(venv, "bin", "python"),
		ModelDir: filepath.Join(modelsDir, model),
		Threads:  threads,
		Nice:     nice,
	}
	return settings, model
}

// searchEngineInstalled reports whether the semantic engine files stand installed (and the
// platform supports them): the installed engine itself stays with Python (its worker script).
func searchEngineInstalled() bool {
	if runtime.GOOS == "windows" {
		return false
	}
	conf, err := platform.LoadConfig()
	if err != nil {
		return false
	}
	settings, _ := searchWorkerSettings(conf)
	return len(store.MissingWorkerFiles(settings)) == 0
}

// searchVerb answers `search` natively (lexical side; see the file header for the semantic side).
func searchVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	query := strings.Join(v.positionals, " ")
	if strings.TrimSpace(query) == "" {
		reason := native.rt.tr.T("msg.services_recherche.usage") //nolint:misspell // internal message key
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	types, badTypes := searchTypesOf(v)
	if len(badTypes) > 0 {
		reason := native.rt.tr.T("msg.services_recherche.unknown_types", //nolint:misspell // internal message key
			core.StringParam("types", strings.Join(badTypes, ", ")),
			core.StringParam("allowed", strings.Join(core.SearchQueryTypes, ",")))
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	var personID *int64
	var warnings []string
	if v.has("personne") { //nolint:misspell // internal dest name
		ref := strings.TrimSpace(v.text("personne")) //nolint:misspell // internal dest name
		shown, err := native.db.PersonShow(context.Background(), ref, native.rt.loc)
		if err != nil {
			return personFailure(native, internal, ref, err, wantJSON, stdout, stderr)
		}
		id := shown.Profile.ID
		personID = &id
		if shown.ResolutionNote != "" {
			warnings = append(warnings, personResolvedWarning(native, ref, id, shown.Profile.Name, shown.Profile.Slug))
		}
	}
	var sinceISO *string
	if v.has("depuis") { //nolint:misspell // internal dest name
		bound, err := searchSinceBound(v.text("depuis"), native) //nolint:misspell // internal dest name
		if err != nil {
			return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
		}
		sinceISO = &bound
	}
	limit := 10
	if value := v.limitPtr("limite"); value != nil && *value != 0 { //nolint:misspell // internal dest name
		limit = *value
	}
	started := time.Now()
	answer, err := native.db.Search(context.Background(), store.SearchOptions{
		Query: query, Types: types, Limit: limit, Since: sinceISO, PersonID: personID,
		WithAutomated: v.flag("avec_automates"), //nolint:misspell // internal dest name
		Location:      native.rt.loc,
	})
	if err != nil {
		return searchFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	elapsed := time.Since(started).Seconds()
	if answer.Semantic == "unavailable" {
		reason := searchSemanticReason(native, answer)
		answer.SemanticReason = &reason
		warnings = append(warnings, native.rt.tr.T("msg.services_recherche.lexical_only", //nolint:misspell // internal message key
			core.StringParam("raison", reason)))
	}
	var coverage *store.CollectionCoverageBlock
	if len(types) == 0 || containsSearchType(types, "message") {
		coverage, err = native.db.CollectionCoverage(context.Background(), store.CoverageFilters{}, sinceISO, nowISO(native), native.rt.loc, native.rt.tr)
		if err != nil {
			return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
		}
		if coverage != nil {
			warnings = append(warnings, coverage.Warning)
		}
	}
	return succeed(native, internal, searchValue(answer, elapsed, coverage), warnings, wantJSON, stdout, stderr)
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

// searchSemanticReason is the reference's own reason for the lexical-only answer: the empty
// index first, then the not-installed sentence with what is missing.
func searchSemanticReason(native nativeRead, answer store.SearchAnswer) string {
	tr := native.rt.tr
	settings, model := searchWorkerSettings(native.rt.conf)
	count, err := native.db.SearchEmbeddingCount(context.Background(), model)
	if err == nil && count == 0 {
		return tr.T("msg.services_recherche.empty_index") //nolint:misspell // internal message key
	}
	missing := []string{}
	if runtime.GOOS == "windows" {
		missing = append(missing, tr.T("msg.embeddings.windows_unsupported")) //nolint:misspell // internal message key
	} else {
		if _, err := os.Stat(settings.Python); err != nil {
			venv := filepath.Dir(filepath.Dir(settings.Python))
			missing = append(missing, tr.T("msg.embeddings.missing_venv", core.StringParam("path", venv))) //nolint:misspell // internal message key and param name
		}
		for _, name := range []string{"model_quantized.onnx", "tokenizer.json"} {
			path := filepath.Join(settings.ModelDir, name)
			if _, err := os.Stat(path); err != nil {
				missing = append(missing, tr.T("msg.embeddings.missing_model", core.StringParam("path", path))) //nolint:misspell // internal message key and param name
			}
		}
	}
	if len(missing) == 0 {
		// Installed on this platform but no embedder stood: the engine failure the store saw.
		if answer.SemanticReason != nil {
			return *answer.SemanticReason
		}
		return tr.T("msg.embeddings.not_installed") //nolint:misspell // internal message key
	}
	return tr.T("msg.embeddings.not_installed_missing", core.StringParam("missing", strings.Join(missing, "; "))) //nolint:misspell // internal message key and param name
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
func searchValue(answer store.SearchAnswer, rankingSeconds float64, coverage *store.CollectionCoverageBlock) core.Value {
	obj := core.NewOrderedObject(
		fld("requete_chars", core.IntValue(int64(answer.QueryChars))), //nolint:misspell // internal key, translated at the boundary
		fld("types", strListValue(answer.Types)),
		fld("resultats", searchItemsValue(answer.Results)), //nolint:misspell // internal key, translated at the boundary
	)
	if len(answer.Automated) > 0 {
		obj.Set("automatiques", searchItemsValue(answer.Automated)) //nolint:misspell // internal key, translated at the boundary
	}
	if len(answer.Records) > 0 {
		obj.Set("fiches", searchItemsValue(answer.Records)) //nolint:misspell // internal key, translated at the boundary
	}
	people := make([]core.Value, len(answer.People))
	for i, person := range answer.People {
		// Python starts best_score at int 0 and keeps int until a positive float wins.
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
		fld("demarrage_et_embedding_requete_s", core.FloatValue(0)),                               //nolint:misspell // internal key, translated at the boundary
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
	if coverage != nil {
		obj.Set("couverture", coverageValue(coverage)) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ObjectValue(obj)
}

// searchItemsValue is one ranked list of a search answer.
func searchItemsValue(items []store.SearchResultItem) core.Value {
	values := make([]core.Value, len(items))
	for i, item := range items {
		values[i] = searchItemValue(item)
	}
	return core.ListValue(values)
}

// searchItemValue is one search result (`sortie` of `chercher`).
func searchItemValue(item store.SearchResultItem) core.Value {
	var score = core.NullValue()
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
	return core.ObjectValue(obj)
}
