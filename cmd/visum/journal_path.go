// The single resolution of the write journal path (`ecritures.log`) for a native call: the pure
// decision lives in the core (issue #723) and every writer and reader of the journal goes through
// it here — the writer of `send` and its twins, the reader of the collection passes, and the write
// audit of `visum state`.
package main

import (
	"path/filepath"
	"runtime"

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
