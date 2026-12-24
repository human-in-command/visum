// The warnings of an `assistant.ini` that holds a section or a key nothing reads: they are never a refusal and never
// on stdout, where a script parses the answer. `welcome` and `state` carry them in the `warnings` of their answer;
// every other command says them once on stderr, however many calls one process serves. They name accounts and spaces of
// the whole installation: a call with a key that has a reach (#799), or that the client-key gate refuses, is told none.
package main

import (
	"errors"
	"io"
	"sync"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/platform"
)

// confWarningsHeld are the commands whose own answer carries the warnings, so stderr does not repeat them.
var confWarningsHeld = map[string]bool{"accueil": true, "etat": true}

// confWarned remembers what stderr already said in this process.
var confWarned sync.Map

// confWarningsOf words what the loaded configuration holds that nothing reads (pure check, then the language's words).
func confWarningsOf(conf *core.INIFile, tr *core.Translator) []string {
	warnings := core.UnknownSettingWarnings(core.UnknownSettings(conf), platform.ConfigPath(), tr)
	warnings = append(warnings, core.LegacyProviderWarnings(conf, platform.ConfigPath(), tr)...)
	return append(warnings, core.DifferingPartsWarnings(conf, platform.ConfigPath(), tr)...)
}

// confWarningsAfterGate are the warnings a call may be told once the client-key gate answered err: none when it refused
// the call. Pure.
func confWarningsAfterGate(warnings []string, err error) []string {
	var refusal *core.AppError
	if errors.As(err, &refusal) && refusal.Exit() == core.ExitAuth {
		return nil
	}
	if isRoleRefusal(err) {
		return nil
	}
	return warnings
}

// isRoleRefusal says err is the gate refusing a key for its role (#795), or a call that is not the
// console's (visum#433). Pure.
func isRoleRefusal(err error) bool {
	var failure core.Failure
	return errors.As(err, &failure) &&
		(failure.Block().Code == core.CodeRoleRefused || failure.Block().Code == core.CodeConsoleOnly)
}

// confWarningsInReach are the warnings a call may be told under a reach: none, all of them without one. Pure.
func confWarningsInReach(warnings []string, reach *core.Reach) []string {
	if reach != nil {
		return nil
	}
	return warnings
}

// sayConfWarnings writes the warnings of a command that does not carry them, each once per process.
func sayConfWarnings(commandInternal string, warnings []string, stderr io.Writer) {
	if confWarningsHeld[commandInternal] {
		return
	}
	for _, warning := range warnings {
		if _, seen := confWarned.LoadOrStore(warning, true); seen {
			continue
		}
		_, _ = io.WriteString(stderr, "! "+warning+"\n")
	}
}
