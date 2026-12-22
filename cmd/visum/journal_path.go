// The single resolution of the write journal path (`ecritures.log`) for a native call: the pure
// decision lives in the core (issue #723) and every writer and reader of the journal goes through
// it here — the writer of `send` and its twins, the reader of the collection passes, and the write
// audit of `visum state`.
package main

import (
	"context"
	"path/filepath"
	"runtime"

	"github.com/human-in-command/visum/internal/connectors/notifier"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/platform"
)

// journalPathFor is the journal of the M365 writes of one native call (`_chemin_journal`):
// `ASSISTANT_ECRITURES_LOG` when set, else the historical default journal when the database of the
// call is the default one, else `ecritures.log` in the folder of that database.
func journalPathFor(native nativeRead) string {
	dbPath := native.db.Path()
	if abs, err := filepath.Abs(dbPath); err == nil {
		dbPath = abs
	}
	return core.ResolveJournalPath(core.GoSystem(runtime.GOOS), environMap(), platform.HomeDir(), dbPath)
}

// wakeHost keeps the run marker and the log of the detached wake command in the state folder of the call: the one
// of the write journal, so a trial database never shares the marker of the real one.
func wakeHost(native nativeRead) *platform.WakeHost {
	return platform.NewWakeHost(filepath.Dir(journalPathFor(native)))
}

// withKeyChannels adds the client keys that have a wake command of their own to the main wake channel (visum#433),
// each with its own marker and log beside the main ones. main is nil when no channel is configured.
func withKeyChannels(ctx context.Context, native nativeRead, main core.WakeupNotifier) (core.WakeupNotifier, error) {
	commands, err := native.db.KeyWakeCommands(ctx)
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(journalPathFor(native))
	return notifier.WithKeys(main, native.conf, commands, nil,
		func(keyID int64) core.WakeHost { return platform.NewKeyWakeHost(dir, keyID) }, native.rt.tr), nil
}
