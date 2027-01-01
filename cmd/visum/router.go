package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/platform"
)

type globalOpts struct {
	json      bool
	db        string
	dbSet     bool
	actor     string // internal actor name ("assistant", "titulaire" or "code")
	clientKey string
}

var actorByEnglish = map[string]string{
	"assistant": "assistant",
	"owner":     "titulaire", //nolint:misspell // the internal actor name, as Python stores it
	"code":      "code",
}

func invalidActorReason(value string) string {
	return fmt.Sprintf("argument --as: invalid value %s (choose from: assistant, owner, code)",
		core.PythonRepr(value))
}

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
				opts.db, opts.dbSet = argv[i+1], true
				i++
			}
		case strings.HasPrefix(arg, "--db="):
			opts.db, opts.dbSet = strings.TrimPrefix(arg, "--db="), true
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
		case arg == "--client-key":
			if i+1 < index {
				opts.clientKey = argv[i+1]
				i++
			}
		case strings.HasPrefix(arg, "--client-key="):
			opts.clientKey = strings.TrimPrefix(arg, "--client-key=")
		}
	}
	return opts, invalid
}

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

func regularFileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func resolveDBPath(conf *core.INIFile, opts globalOpts, tr *core.Translator) (string, error) {
	sys := core.GoSystem(runtime.GOOS)
	resolved, err := core.ResolveDatabasePath(sys, environMap(), platform.HomeDir(), conf, opts.db, expandUser, tr)
	if err != nil {
		return "", err
	}
	if resolved.IsDefault && sys == core.SystemWindows {
		if _, statErr := os.Stat(resolved.Path); errors.Is(statErr, os.ErrNotExist) {
			found := core.FindWindowsLegacyDatabases(sys, resolved.Path, platform.FixedDrives(), regularFileExists)
			if legacyErr := core.WindowsLegacyDatabaseError(resolved.Path, found, tr); legacyErr != nil {
				return "", legacyErr
			}
		}
	}
	return resolved.Path, nil
}

type runtimeConfig struct {
	conf         *core.INIFile
	tr           *core.Translator
	loc          *time.Location
	lang         string
	prog         string
	confWarnings []string
}

// The caller says the configuration warnings only once the client-key gate passed (sayConfWarnings).
// On failure the answer is already written: ok is false, with the exit code to return.
func loadRuntime(prog0 string, commandInternal string, argv []string, wantJSON bool,
	stdout, stderr io.Writer) (runtimeConfig, int, bool) {
	conf, err := platform.LoadConfig()
	servedBySocket, _ := servedIdentity(os.Getenv)
	if err != nil {
		tr, _ := core.NewTranslator(core.DefaultLanguage)
		if lang, lerr := core.ResolveLanguage(os.Getenv(core.EnvVisumLang), os.Getenv(core.EnvAssistantLang), ""); lerr == nil {
			if created, cerr := core.NewTranslator(lang); cerr == nil {
				tr = created
			}
		}
		tr.Prog = core.ProgramName(prog0)
		failure := configLoadFailure(err, servedBySocket, tr)
		code := writeFailure(commandInternal, failure,
			time.Now(), time.Local, tr, wantJSON, stdout, stderr)
		return runtimeConfig{}, code, false
	}
	lang, err := core.ResolveLanguage(os.Getenv(core.EnvVisumLang), os.Getenv(core.EnvAssistantLang),
		conf.Opt("general", core.KeyLanguage))
	if err != nil {
		tr, _ := core.NewTranslator(core.DefaultLanguage)
		tr.Prog = core.ProgramName(prog0)
		reason := tr.T("erreur.config.langue", core.StringParam("detail", err.Error()))
		_, envErr := core.ResolveLanguage(os.Getenv(core.EnvVisumLang), os.Getenv(core.EnvAssistantLang), "")
		if servedBySocket && envErr == nil {
			reason = tr.T("erreur.config.served")
		}
		code := writeFailure(commandInternal, &core.AppError{Code: "config_invalide", Reason: reason},
			time.Now(), time.Local, tr, wantJSON, stdout, stderr)
		return runtimeConfig{}, code, false
	}
	tr, err := core.NewTranslator(lang)
	if err != nil { // cannot happen: lang just normalized
		tr, _ = core.NewTranslator(core.DefaultLanguage)
	}
	tr.Prog = core.ProgramName(prog0)
	loc, err := core.LoadLocation(conf.Opt("general", core.KeyTimezone))
	if err != nil {
		reason := tr.T("erreur.config.fuseau", core.StringParam("detail", err.Error()))
		if servedBySocket {
			reason = tr.T("erreur.config.served")
		}
		code := writeFailure(commandInternal, &core.AppError{Code: "config_invalide", Reason: reason},
			time.Now(), time.Local, tr, wantJSON, stdout, stderr)
		return runtimeConfig{}, code, false
	}
	warnings := confWarningsOf(conf, tr)
	sayMigrationProgress(tr, stderr)
	return runtimeConfig{conf: conf, tr: tr, loc: loc, lang: lang, prog: tr.Prog, confWarnings: warnings}, 0, true
}

const unmigratedNamesShown = 5

func configLoadFailure(err error, servedBySocket bool, tr *core.Translator) *core.AppError {
	failure := &core.AppError{Code: "config_invalide", Reason: err.Error()}
	var unmigrated *core.ConfigUnmigratedError
	if !errors.As(err, &unmigrated) {
		if servedBySocket {
			failure.Reason = tr.T("erreur.config.served")
		}
		return failure
	}
	if lang, lerr := core.ResolveLanguage(os.Getenv(core.EnvVisumLang), os.Getenv(core.EnvAssistantLang),
		unmigrated.Language); lerr == nil {
		if created, cerr := core.NewTranslator(lang); cerr == nil {
			created.Prog = tr.Prog
			*tr = *created
		}
	}
	failure.Fix = tr.Prog + " " + configMigrateCommand
	if servedBySocket {
		failure.Reason = tr.T("erreur.config.served_unmigrated")
		return failure
	}
	names := unmigrated.Names()
	listed := strings.Join(names[:min(len(names), unmigratedNamesShown)], "; ")
	if more := len(names) - unmigratedNamesShown; more > 0 {
		listed = tr.T("erreur.config.unmigrated_more", core.StringParam("noms", listed), core.IntParam("reste", int64(more)))
	}
	failure.Reason = tr.T("erreur.config.unmigrated", core.StringParam("chemin", unmigrated.Path),
		core.IntParam("total", int64(len(names))), core.StringParam("noms", listed))
	return failure
}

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
	block := core.AdvisedBlock(failure, tr)
	var refusals *core.RefusalsError
	if errors.As(failure, &refusals) {
		code := failure.Exit()
		for _, refusal := range refusals.Refusals {
			label := core.PublicCode(refusal.Code)
			if label == "usage" || label == "external" {
				label = "error"
			}
			if err := writeScreenText(stderr, label+": "+refusal.Reason+"\n"); err != nil {
				return exitCrash
			}
		}
		if block.Fix != nil {
			if err := writeScreenText(stderr, "  fix: "+*block.Fix+"\n"); err != nil {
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
	if err := writeScreenText(stderr, text); err != nil {
		return exitCrash
	}
	return failure.Exit()
}

func writeSuccess(commandInternal string, data core.Value, warnings []string, now time.Time,
	loc *time.Location, tr *core.Translator, lang string, wantJSON bool, stdout, stderr io.Writer) int {
	advised := make([]string, len(warnings))
	for i, warning := range warnings {
		advised[i] = tr.AdviseText(warning)
	}
	warnings = advised
	if wantJSON {
		env := core.SuccessEnvelope(commandInternal, data, warnings, now, loc, tr)
		text, err := core.EncodeJSON(core.ObjectValue(env), true)
		if err != nil {
			return exitCrash
		}
		return outcome(exitOK, writeText(stdout, text+"\n"))
	}
	if err := writeScreenText(stdout, core.RenderText(data, lang)+"\n"); err != nil {
		return exitCrash
	}
	for _, warning := range warnings {
		if err := writeScreenText(stderr, "! "+warning+"\n"); err != nil {
			return exitCrash
		}
	}
	return exitOK
}

func writeText(w io.Writer, text string) error {
	_, err := io.WriteString(w, text)
	return err
}

func writeScreenText(w io.Writer, text string) error { return writeText(w, core.DisplayText(text)) }

// absolutePath is filepath.Abs, keeping the path as written when the working directory is unreadable.
func absolutePath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	return abs
}
