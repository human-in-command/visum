// Command errors_doc regenerates the error reference page (docs/reference/ERRORS.md) from the error catalogue
// (locales/errors.json), keeping the hand-written introduction of the page. Run it from the repository root:
//
//	go run ./tools/errors_doc
//
// It is the only writer of the generated part of the page; internal/core's errors_doc_test fails when the committed
// page differs from the render.
package main

import (
	"fmt"
	"os"

	"github.com/human-in-command/visum"
	"github.com/human-in-command/visum/internal/core"
)

const page = "docs/reference/ERRORS.md"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "errors_doc:", err)
		os.Exit(1)
	}
}

func run() error {
	cat, err := core.LoadCatalogue(visum.ErrorsJSON)
	if err != nil {
		return err
	}
	old, err := os.ReadFile(page)
	if err != nil {
		return err
	}
	head, ok := core.SplitReference(string(old))
	if !ok {
		return fmt.Errorf("%s holds no %q section", page, core.ReferenceSection)
	}
	return os.WriteFile(page, []byte(head+core.RenderReference(*cat, core.ReferenceLeadingExits...)), 0o644)
}
