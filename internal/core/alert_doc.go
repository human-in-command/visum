// The reference page of the pre-flight alerts (docs/reference/ALERTS.md), rendered from locales/alerts.json: the same
// shape of page as the error reference (errors_doc.go), so the two pages are tested the same way. Pure: the generator
// and its test read the file, not this code.

package core

import (
	"fmt"
	"strings"
)

// alertReferenceHead is the hand-written introduction of the alert page, above the table.
const alertReferenceHead = "# Pre-flight alerts\n\n" +
	"<!-- Generated from locales/alerts.json: run `go run ./tools/alerts_doc` -->\n\n" +
	"`visum --json preflight open` answers the alerts of a pre-flight, and the calendar preview answers the same ones. " +
	"Each alert has a `code`: its public English name, stable, which an agent looks up here as it does an `error.code`. " +
	"Its severity is `blocking` (the confirmation is refused), `attention` or `info`. A blocking alert refuses the " +
	"confirmation under `preflight_blocking_alert:<code>`.\n\n" +
	"| Code | Severity | Meaning |\n|---|---|---|\n"

// RenderAlertReference renders the alert page: the introduction, then one row per alert, in the order of the catalogue.
func RenderAlertReference(c AlertCatalogue) string {
	var b strings.Builder
	b.WriteString(alertReferenceHead)
	for _, a := range c.Alerts {
		fmt.Fprintf(&b, "| `%s` | %s | %s |\n", a.Public, a.Severity, a.Meaning)
	}
	return b.String()
}
