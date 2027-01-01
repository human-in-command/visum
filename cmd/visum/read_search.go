// Without the ONNX runtime, the model or an index, `search` degrades to FTS5 lexical results, with a warning.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/onnx"
	"github.com/human-in-command/visum/internal/store"
)

var searchSubcommands = map[string]bool{"index": true, "state": true, "install": true}

// A variable so that tests run offline.
var searchInstaller = onnx.DefaultInstaller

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
  --category CATEGORY    space category (personal|work|other)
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
		reason, warning := searchSemanticNotice(native, settings, answer, engineInitErr)
		answer.SemanticReason = &reason
		warnings = append(warnings, warning)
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

// A nil embedder without error (no stored vector, or a missing file) leaves the search lexical.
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

func searchSemanticNotice(native nativeRead, settings onnx.Settings, answer store.SearchAnswer, initErr error) (string, string) {
	count, countErr := native.db.SearchEmbeddingCount(context.Background(), settings.Model)
	return searchSemanticFallback(native.rt.tr, onnx.MissingFiles(settings), count, countErr, answer.SemanticReason, initErr)
}

func searchSemanticFallback(tr *core.Translator, missing []string, count int64, countErr error, answerReason *string, initErr error) (reason, warning string) {
	if len(missing) > 0 {
		return tr.T("msg.embeddings.not_installed"), tr.T("msg.services_recherche.lexical_optional") //nolint:misspell // internal message key
	}
	if initErr != nil {
		reason = initErr.Error()
		return reason, tr.T("msg.services_recherche.lexical_only", core.StringParam("raison", reason)) //nolint:misspell // internal message key
	}
	if countErr == nil && count == 0 {
		return tr.T("msg.services_recherche.empty_index"), tr.T("msg.services_recherche.lexical_not_indexed") //nolint:misspell // internal message key
	}
	if answerReason != nil && *answerReason != "" {
		reason = *answerReason
		return reason, tr.T("msg.services_recherche.lexical_only", core.StringParam("raison", reason)) //nolint:misspell // internal message key
	}
	return tr.T("msg.embeddings.not_installed"), tr.T("msg.services_recherche.lexical_optional") //nolint:misspell // internal message key
}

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
