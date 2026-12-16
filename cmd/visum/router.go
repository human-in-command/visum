// The shared reading of one command line for the native commands: the global options --json, --db and
// --as before or after the command (before any --), the value options of setting and demo, and the
// failures the Python parser would print for a malformed call. The environment and the configuration
// file are read here, once, for setting and demo alike; pure decisions stay in the core.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/platform"
)

// globalOpts are the global options of one call, before and after the command.
type globalOpts struct {
	json  bool
	db    string
	actor string // internal actor name ("assistant", "titulaire" or "code")
}

var actorByEnglish = map[string]string{
	"assistant": "assistant",
	"owner":     "titulaire", //nolint:misspell // the internal actor name, as Python stores it
	"code":      "code",
}

// invalidActorReason is the parser refusal of an --as value outside the closed list.
func invalidActorReason(value string) string {
	return fmt.Sprintf("argument --as: invalid value %s (choose from: assistant, owner, code)",
		core.PythonRepr(value))
}

// parseBeforeGlobals reads the global options standing before the command word at index. The second
// result is the refusal of an invalid --as value (a top-level parser failure, no command).
func parseBeforeGlobals(argv []string, index int) (globalOpts, string) {
	opts := globalOpts{actor: "assistant"}
	invalid := ""
	for i := 0; i < index && i < len(argv); i++ {
		arg := argv[i]
		switch {
		case arg == "--json":
			opts.json = true
		case arg == "--db":
			if i+1 < index {
				opts.db = argv[i+1]
				i++
			}
		case strings.HasPrefix(arg, "--db="):
			opts.db = strings.TrimPrefix(arg, "--db=")
		case arg == "--as":
			if i+1 < index {
				if internal, ok := actorByEnglish[argv[i+1]]; ok {
					opts.actor = internal
				} else {
					invalid = argv[i+1]
				}
				i++
			}
		case strings.HasPrefix(arg, "--as="):
			value := strings.TrimPrefix(arg, "--as=")
			if internal, ok := actorByEnglish[value]; ok {
				opts.actor = internal
			} else {
				invalid = value
			}
		}
	}
	return opts, invalid
}

// looksLikeOption reports whether a token reads as an option rather than a value: it starts with - and
// is not a negative number, which the Python parser still takes as a positional value.
func looksLikeOption(token string) bool {
	return strings.HasPrefix(token, "-") && token != "-" && !isNegativeNumber(token)
}

// isNegativeNumber reports whether a token is a plain negative number (-5, -1.5).
func isNegativeNumber(token string) bool {
	if len(token) < 2 || token[0] != '-' {
		return false
	}
	seenDigit, seenDot := false, false
	for _, ch := range token[1:] {
		switch {
		case ch >= '0' && ch <= '9':
			seenDigit = true
		case ch == '.' && !seenDot:
			seenDot = true
		default:
			return false
		}
	}
	return seenDigit
}

// leafSpec declares the value options one native command accepts after its verb.
type leafSpec struct {
	allowSpace      bool
	allowDir        bool
	allowForce      bool
	allowAll        bool
	allowLimit      bool
	allowCheckpoint bool // --checkpoint with an optional value
	allowWhy        bool // --why with one or more values
	allowMessages   bool // --messages flag
	allowAwaiting   bool // --awaiting-reply flag
	allowSince      bool // --since with a value
	allowShort      bool // --short flag
}

// leafParse is the reading of the tokens after a native command word.
type leafParse struct {
	globals       globalOpts
	positionals   []string
	unknown       []string // option-like tokens the command does not accept
	space         string
	dir           string
	dirSet        bool
	force         bool
	all           bool
	limit         string
	limitSet      bool
	checkpoint    string
	checkpointSet bool
	why           []string
	whyMissing    bool // --why stood with no value at all
	messages      bool
	awaiting      bool
	since         string
	sinceSet      bool
	short         bool
	help          bool   // -h or --help stood in option position: the caller hands the line to Python
	missingOpt    string // a value option left without its value ("--space", "--db", ...)
	invalidAs     string // an --as value outside the closed list
}

// parseLeaf reads tokens (after the command word, or after the verb of setting) against spec. before
// holds the globals read before the command; the same globals are accepted again here and win.
func parseLeaf(tokens []string, before globalOpts, spec leafSpec) leafParse {
	parsed := leafParse{globals: before}
	afterDash := false
	for i := 0; i < len(tokens); i++ {
		token := tokens[i]
		if afterDash {
			parsed.positionals = append(parsed.positionals, token)
			continue
		}
		switch {
		case token == "--":
			afterDash = true
		case token == "-h" || token == "--help":
			parsed.help = true
			return parsed
		case token == "--json":
			parsed.globals.json = true
		case spec.allowCheckpoint && token == "--checkpoint":
			parsed.checkpoint = "current"
			parsed.checkpointSet = true
			if value, consumed := optionValue(tokens, i); consumed {
				parsed.checkpoint = value
				i++
			}
		case spec.allowWhy && token == "--why":
			parsed.whyMissing = true
			for i+1 < len(tokens) && !looksLikeOption(tokens[i+1]) {
				i++
				parsed.why = append(parsed.why, tokens[i])
				parsed.whyMissing = false
			}
		case spec.allowMessages && token == "--messages":
			parsed.messages = true
		case spec.allowAwaiting && token == "--awaiting-reply":
			parsed.awaiting = true
		case spec.allowShort && token == "--short":
			parsed.short = true
		case token == "--db" || token == "--as" ||
			(spec.allowSpace && token == "--space") ||
			(spec.allowDir && token == "--dir") ||
			(spec.allowSince && token == "--since") ||
			(spec.allowLimit && token == "--limit"):
			value, consumed := optionValue(tokens, i)
			if !consumed {
				parsed.missingOpt = token
				return parsed
			}
			i++ // the value is consumed: the loop step moves past it
			applyValueOption(&parsed, token, value)
		case strings.HasPrefix(token, "--db="):
			parsed.globals.db = strings.TrimPrefix(token, "--db=")
		case strings.HasPrefix(token, "--as="):
			applyActor(&parsed, strings.TrimPrefix(token, "--as="))
		case spec.allowSpace && strings.HasPrefix(token, "--space="):
			parsed.space = strings.TrimPrefix(token, "--space=")
		case spec.allowDir && strings.HasPrefix(token, "--dir="):
			parsed.dir = strings.TrimPrefix(token, "--dir=")
			parsed.dirSet = true
		case spec.allowForce && token == "--force":
			parsed.force = true
		case spec.allowAll && token == "--all":
			parsed.all = true
		case spec.allowLimit && strings.HasPrefix(token, "--limit="):
			parsed.limit = strings.TrimPrefix(token, "--limit=")
			parsed.limitSet = true
		case spec.allowCheckpoint && strings.HasPrefix(token, "--checkpoint="):
			parsed.checkpoint = strings.TrimPrefix(token, "--checkpoint=")
			parsed.checkpointSet = true
		case spec.allowSince && strings.HasPrefix(token, "--since="):
			parsed.since = strings.TrimPrefix(token, "--since=")
			parsed.sinceSet = true
		case looksLikeOption(token):
			parsed.unknown = append(parsed.unknown, token)
		default:
			parsed.positionals = append(parsed.positionals, token)
		}
	}
	return parsed
}

// optionValue is the value of the option at index i: the next token, unless there is none or it reads
// as an option. The second result is false when the value is absent.
func optionValue(tokens []string, i int) (string, bool) {
	if i+1 >= len(tokens) || looksLikeOption(tokens[i+1]) {
		return "", false
	}
	return tokens[i+1], true
}

// applyValueOption stores the value of --db, --as, --space or --dir.
func applyValueOption(parsed *leafParse, option, value string) {
	switch option {
	case "--db":
		parsed.globals.db = value
	case "--as":
		applyActor(parsed, value)
	case "--space":
		parsed.space = value
	case "--dir":
		parsed.dir = value
		parsed.dirSet = true
	case "--limit":
		parsed.limit = value
		parsed.limitSet = true
	case "--since":
		parsed.since = value
		parsed.sinceSet = true
	}
}

// applyActor records an --as value, or its refusal.
func applyActor(parsed *leafParse, value string) {
	if internal, ok := actorByEnglish[value]; ok {
		parsed.globals.actor = internal
	} else {
		parsed.invalidAs = value
	}
}

// unrecognizedReason joins the tokens a call carries beyond what its command accepts.
func unrecognizedReason(tokens []string) string {
	return "unrecognized arguments: " + strings.Join(tokens, " ")
}

// findPython is the configured Python interpreter: VISUM_PYTHON when set (never another), else python3,
// else python, by the PATH of this process.
func findPython() (string, error) {
	if configured := os.Getenv("VISUM_PYTHON"); configured != "" {
		path, err := exec.LookPath(configured)
		if err != nil {
			return "", fmt.Errorf("the VISUM_PYTHON interpreter %q was not found: %w", configured, err)
		}
		return path, nil
	}
	var lastErr error
	for _, name := range []string{"python3", "python"} {
		path, err := exec.LookPath(name)
		if err == nil {
			return path, nil
		}
		lastErr = err
	}
	return "", fmt.Errorf("no Python interpreter (python3 or python) on the PATH: %w", lastErr)
}

// expandUser is os.path.expanduser: a leading ~ or ~name is that account's home directory.
func expandUser(path string) string {
	if path == "" || path[0] != '~' {
		return path
	}
	rest := path[1:]
	name, tail := rest, ""
	if cut := strings.IndexByte(rest, '/'); cut >= 0 {
		name, tail = rest[:cut], rest[cut:]
	}
	if name == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return home + tail
		}
		return path
	}
	if account, err := user.Lookup(name); err == nil {
		return account.HomeDir + tail
	}
	return path
}

// environMap is the environment as a map, for the pure path rules of the core.
func environMap() map[string]string {
	out := map[string]string{}
	for _, entry := range os.Environ() {
		key, value, found := strings.Cut(entry, "=")
		if found {
			out[key] = value
		}
	}
	return out
}

// resolveDBPath is the database of a call: --db, else ASSISTANT_DB, else [base] chemin expanded.
func resolveDBPath(conf *core.INIFile, opts globalOpts) string {
	if opts.db != "" {
		return opts.db
	}
	if fromEnv := os.Getenv("ASSISTANT_DB"); fromEnv != "" {
		return fromEnv
	}
	return expandUser(conf.Opt("base", "chemin"))
}

// runtimeConfig carries what setting and demo read from the machine: the configuration file laid over
// the built-in defaults, the translator of the resolved language, and the configured zone.
type runtimeConfig struct {
	conf *core.INIFile
	tr   *core.Translator
	loc  *time.Location
	lang string
	prog string
}

// loadRuntime loads that configuration. On failure it has written the answer and answers ok=false with
// the exit code to return.
func loadRuntime(prog0 string, commandInternal string, argv []string, wantJSON bool,
	stdout, stderr io.Writer) (runtimeConfig, int, bool) {
	conf, err := platform.LoadConfig()
	if err != nil {
		tr, _ := core.NewTranslator(core.DefaultLanguage)
		if lang, lerr := core.ResolveLanguage(os.Getenv(core.EnvVisumLang), os.Getenv(core.EnvAssistantLang), ""); lerr == nil {
			if created, cerr := core.NewTranslator(lang); cerr == nil {
				tr = created
			}
		}
		tr.Prog = core.ProgramName(prog0)
		code := writeFailure(commandInternal, &core.AppError{Code: "config_invalide", Reason: err.Error()},
			time.Now(), time.Local, tr, wantJSON, stdout, stderr)
		return runtimeConfig{}, code, false
	}
	lang, err := core.ResolveLanguage(os.Getenv(core.EnvVisumLang), os.Getenv(core.EnvAssistantLang),
		conf.Opt("general", "langue"))
	if err != nil {
		tr, _ := core.NewTranslator(core.DefaultLanguage)
		tr.Prog = core.ProgramName(prog0)
		reason := tr.T("erreur.config.langue", core.StringParam("detail", err.Error()))
		code := writeFailure(commandInternal, &core.AppError{Code: "config_invalide", Reason: reason},
			time.Now(), time.Local, tr, wantJSON, stdout, stderr)
		return runtimeConfig{}, code, false
	}
	tr, err := core.NewTranslator(lang)
	if err != nil { // cannot happen: lang just normalized
		tr, _ = core.NewTranslator(core.DefaultLanguage)
	}
	tr.Prog = core.ProgramName(prog0)
	loc, err := core.LoadLocation(conf.Opt("general", "fuseau"))
	if err != nil {
		reason := tr.T("erreur.config.fuseau", core.StringParam("detail", err.Error()))
		code := writeFailure(commandInternal, &core.AppError{Code: "config_invalide", Reason: reason},
			time.Now(), time.Local, tr, wantJSON, stdout, stderr)
		return runtimeConfig{}, code, false
	}
	return runtimeConfig{conf: conf, tr: tr, loc: loc, lang: lang, prog: tr.Prog}, 0, true
}

// writeFailure writes one failed native call: the envelope with --json, the error lines without.
func writeFailure(commandInternal string, failure core.Failure, now time.Time, loc *time.Location,
	tr *core.Translator, wantJSON bool, stdout, stderr io.Writer) int {
	if wantJSON {
		env := core.FailureEnvelope(commandInternal, failure, now, loc, tr)
		text, err := core.EncodeJSON(core.ObjectValue(env), true)
		if err != nil {
			return exitCrash
		}
		return outcome(failure.Exit(), writeText(stdout, text+"\n"))
	}
	block := failure.Block()
	var refusals *core.RefusalsError
	if errors.As(failure, &refusals) {
		code := exitOK
		for _, refusal := range refusals.Refusals {
			label := core.PublicCode(refusal.Code)
			if label == "usage" || label == "external" {
				label = "error"
			}
			if _, err := io.WriteString(stderr, label+": "+refusal.Reason+"\n"); err != nil {
				return exitCrash
			}
			code = failure.Exit()
		}
		if block.Fix != nil {
			if _, err := io.WriteString(stderr, "  fix: "+*block.Fix+"\n"); err != nil {
				return exitCrash
			}
		}
		return code
	}
	label := block.Code
	if label == "usage" || label == "external" {
		label = "error"
	}
	text := label + ": " + block.Reason + "\n"
	if block.Fix != nil {
		text += "  fix: " + *block.Fix + "\n"
	}
	if _, err := io.WriteString(stderr, text); err != nil {
		return exitCrash
	}
	return failure.Exit()
}

// writeSuccess writes one successful native call: the envelope with --json, the plain rendering without.
func writeSuccess(commandInternal string, data core.Value, warnings []string, now time.Time,
	loc *time.Location, tr *core.Translator, lang string, wantJSON bool, stdout, stderr io.Writer) int {
	if wantJSON {
		env := core.SuccessEnvelope(commandInternal, data, warnings, now, loc, tr)
		text, err := core.EncodeJSON(core.ObjectValue(env), true)
		if err != nil {
			return exitCrash
		}
		return outcome(exitOK, writeText(stdout, text+"\n"))
	}
	if err := writeTextErr(stdout, core.RenderText(data, lang)+"\n"); err != nil {
		return exitCrash
	}
	for _, warning := range warnings {
		if _, err := io.WriteString(stderr, "! "+warning+"\n"); err != nil {
			return exitCrash
		}
	}
	return exitOK
}

// writeText writes text and answers its error.
func writeText(w io.Writer, text string) error {
	_, err := io.WriteString(w, text)
	return err
}

// writeTextErr is writeText, named for the success path.
func writeTextErr(w io.Writer, text string) error { return writeText(w, text) }

// exitFromRun is the exit code of a finished Python subprocess.
func exitFromRun(err error, stderr io.Writer) int {
	if err == nil {
		return exitOK
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	_, _ = fmt.Fprintf(stderr, "visum: error: cannot start the Python implementation: %v\n", err)
	return exitExternal
}

// groupVerb is the reading of the tokens between a group command word and its verb.
type groupVerb struct {
	verb       string
	at         int // index of the verb in the tokens, -1 when there is none
	globals    globalOpts
	unknown    []string // option-like tokens before the verb the group does not accept
	help       bool     // -h or --help stood before the verb: the caller hands the line to Python
	missingOpt string   // a value option left without its value ("--db", "--as", ...)
	invalidAs  string   // an --as value outside the closed list
}

// readGroupVerb reads up to the verb of a group command: global options stand there too, -h hands
// the line to Python, and anything else option-like is collected for the caller to refuse.
func readGroupVerb(rest []string, before globalOpts) groupVerb {
	parsed := groupVerb{at: -1, globals: before}
	afterDash := false
	for i := 0; i < len(rest); i++ {
		token := rest[i]
		if !afterDash && token == "--" {
			afterDash = true
			continue
		}
		if !afterDash && (token == "-h" || token == "--help") {
			parsed.help = true
			return parsed
		}
		if !afterDash && isGroupGlobal(token) {
			value, consumed, missing := groupGlobalValue(token, rest, i)
			if missing != "" {
				parsed.missingOpt = token
				return parsed
			}
			if consumed {
				i++
			}
			applyGroupGlobal(&parsed.globals, token, value)
			if token == "--as" || strings.HasPrefix(token, "--as=") {
				candidate := value
				if strings.HasPrefix(token, "--as=") {
					candidate = strings.TrimPrefix(token, "--as=")
				}
				if _, ok := actorByEnglish[candidate]; !ok {
					parsed.invalidAs = candidate
				}
			}
			continue
		}
		if !afterDash && looksLikeOption(token) {
			parsed.unknown = append(parsed.unknown, token)
			continue
		}
		parsed.verb = token
		parsed.at = i
		return parsed
	}
	return parsed
}

// isGroupGlobal reports whether token is a global option read before a verb.
func isGroupGlobal(token string) bool {
	switch token {
	case "--json", "--db", "--as":
		return true
	}
	return strings.HasPrefix(token, "--db=") || strings.HasPrefix(token, "--as=")
}

// groupGlobalValue reads the value of a global option before a verb.
func groupGlobalValue(token string, tokens []string, i int) (string, bool, string) {
	if strings.HasPrefix(token, "--db=") {
		return strings.TrimPrefix(token, "--db="), false, ""
	}
	if strings.HasPrefix(token, "--as=") {
		return strings.TrimPrefix(token, "--as="), false, ""
	}
	if token == "--json" {
		return "", false, ""
	}
	value, ok := optionValue(tokens, i)
	if !ok {
		return "", false, token
	}
	return value, true, ""
}

// applyGroupGlobal records one global option read before a verb.
func applyGroupGlobal(opts *globalOpts, token, value string) {
	switch {
	case token == "--json":
		opts.json = true
	case token == "--db" || strings.HasPrefix(token, "--db="):
		opts.db = value
	case token == "--as" || strings.HasPrefix(token, "--as="):
		if internal, ok := actorByEnglish[value]; ok {
			opts.actor = internal
		}
	}
}

// absolutePath is filepath.Abs, keeping the path as written when the working directory is unreadable.
func absolutePath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	return abs
}
