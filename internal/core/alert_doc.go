package core

import (
	"fmt"
	"strings"
)

const alertReferenceHead = "# Pre-flight alerts\n\n" +
	"<!-- Generated from locales/alerts.json: run `go run ./tools/alerts_doc` -->\n\n" +
	"`visum --json preflight open` answers the alerts of a pre-flight, and the calendar preview answers the same ones. " +
	"Each alert has a `code`: its public English name, stable, which an agent looks up here as it does an `error.code`. " +
	"Its severity is `blocking` (the confirmation is refused), `attention` or `info`. A blocking alert refuses the " +
	"confirmation under `preflight_blocking_alert:<code>`.\n\n" +
	"| Code | Severity | Meaning |\n|---|---|---|\n"

func RenderAlertReference(c AlertCatalogue) string {
	var b strings.Builder
	b.WriteString(alertReferenceHead)
	for _, a := range c.Alerts {
		fmt.Fprintf(&b, "| `%s` | %s | %s |\n", a.Public, a.Severity, a.Meaning)
	}
	return b.String()
}
