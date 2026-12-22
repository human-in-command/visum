// Test of the alert reference page: the committed docs/reference/ALERTS.md must be the render of locales/alerts.json.
// It lives beside the generator, which owns the file.

package main

import (
	"os"
	"testing"

	"github.com/human-in-command/visum"
	"github.com/human-in-command/visum/internal/core"
)

// alertPage is the committed alert page, read from the repository.
const alertPage = "../../docs/reference/ALERTS.md"

// TestAlertPageIsTheRender fails when the committed page differs from the render of locales/alerts.json: the message
// gives the command that regenerates it.
func TestAlertPageIsTheRender(t *testing.T) {
	data, err := os.ReadFile(alertPage)
	if err != nil {
		t.Fatal(err)
	}
	cat, err := core.LoadAlertCatalogue(visum.AlertsJSON)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != core.RenderAlertReference(*cat) {
		t.Errorf("%s is not the render of locales/alerts.json: run `go run ./tools/alerts_doc`", alertPage)
	}
}
