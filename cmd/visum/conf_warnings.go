// Never on stdout, where a script parses the answer. The warnings name accounts and spaces of the whole
// installation: a call under a reach (#799), or refused by the client-key gate, is told none.
package main

import (
	"errors"
	"io"
	"sync"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/platform"
)

// Their own answer carries the warnings, so stderr does not repeat them.
var confWarningsHeld = map[string]bool{"accueil": true, "etat": true}

var confWarned sync.Map

func confWarningsOf(conf *core.INIFile, tr *core.Translator) []string {
	warnings := core.UnknownSettingWarnings(core.UnknownSettings(conf), platform.ConfigPath(), tr)
	return append(warnings, core.LegacyProviderWarnings(conf, platform.ConfigPath(), tr)...)
}

// None for a call the client-key gate refused.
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

// Also true for a call that is not the console's (visum#433).
func isRoleRefusal(err error) bool {
	var failure core.Failure
	return errors.As(err, &failure) &&
		(failure.Block().Code == core.CodeRoleRefused || failure.Block().Code == core.CodeConsoleOnly)
}

func confWarningsInReach(warnings []string, reach *core.Reach) []string {
	if reach != nil {
		return nil
	}
	return warnings
}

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
