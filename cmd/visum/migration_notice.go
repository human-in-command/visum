// What a long upgrade of the database says, on stderr only: stdout stays one document under --json.

package main

import (
	"fmt"
	"io"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// sayMigrationProgress writes on stderr where a long upgrade stands, in the language of the call.
func sayMigrationProgress(tr *core.Translator, stderr io.Writer) {
	store.SetMigrationProgress(func(step, total int) {
		line := tr.T("msg.migration.step", core.IntParam("step", int64(step)), core.IntParam("total", int64(total)))
		if step > total {
			line = tr.T("msg.migration.check")
		}
		_, _ = fmt.Fprintln(stderr, line)
	})
}
