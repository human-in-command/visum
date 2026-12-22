// The warnings of an `assistant.ini` that holds a section or a key nothing reads: they are never a refusal and never
// on stdout, where a script parses the answer. `welcome` and `state` carry them in the `warnings` of their answer;
// every other command says them once on stderr, however many calls one process serves.
package main

import (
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
	return append(warnings, core.LegacyProviderWarnings(conf, platform.ConfigPath(), tr)...)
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
