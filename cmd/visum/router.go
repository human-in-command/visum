// The shared reading of one command line for the native commands: the global options --json, --db and
// --as before or after the command (before any --), and the hand-over to the Python implementation.
// The leaf parsers live in flags.go and dispatch_read.go. The environment and the configuration
// file are read here, once, for every native command alike; pure decisions stay in the core.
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
// result is the refusal of an --as value outside the closed list.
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

// runtimeConfig carries what the native commands read from the machine: the configuration file laid
// over the built-in defaults, the translator of the resolved language, and the configured zone.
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

// absolutePath is filepath.Abs, keeping the path as written when the working directory is unreadable.
func absolutePath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	return abs
}
