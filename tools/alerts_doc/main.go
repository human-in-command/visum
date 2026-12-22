// Command alerts_doc regenerates the pre-flight alert page (docs/reference/ALERTS.md) from the alert catalogue
// (locales/alerts.json). Run it from the repository root:
//
//	go run ./tools/alerts_doc
//
// It is the only writer of the page; tools/alerts_doc's test fails when the committed page differs from the render.
package main

import (
	"fmt"
	"os"

	"github.com/human-in-command/visum"
	"github.com/human-in-command/visum/internal/core"
)

const page = "docs/reference/ALERTS.md"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "alerts_doc:", err)
		os.Exit(1)
	}
}

func run() error {
	cat, err := core.LoadAlertCatalogue(visum.AlertsJSON)
	if err != nil {
		return err
	}
	return os.WriteFile(page, []byte(core.RenderAlertReference(*cat)), 0o644)
}
