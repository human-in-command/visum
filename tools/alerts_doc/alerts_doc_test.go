// The generator owns the page; this test only compares it with the render.

package main

import (
	"os"
	"testing"

	"github.com/human-in-command/visum"
	"github.com/human-in-command/visum/internal/core"
)

const alertPage = "../../docs/reference/ALERTS.md"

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
