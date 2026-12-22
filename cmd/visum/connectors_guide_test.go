package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

// Pure: reads the connectors guide as text. No database, no server, no network.
// The Built-In Connectors table of AGENT_GUIDES/connectors.md must list every entry of core.ConnectorCatalog once, with
// the same name and label, and no other row.
func TestConnectorsGuideTableMatchesCatalog(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "AGENT_GUIDES", "connectors.md"))
	if err != nil {
		t.Fatalf("read connectors guide: %v", err)
	}
	rows := map[string]string{} // connector name -> label, as the guide's table gives them
	inTable := false
	for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "## ") {
			inTable = line == "## Built-In Connectors"
			continue
		}
		if !inTable || !strings.HasPrefix(line, "| `") {
			continue
		}
		cells := strings.Split(line, "|")
		if len(cells) < 4 {
			t.Errorf("connectors guide row has no Label column: %q", line)
			continue
		}
		name := strings.Trim(strings.TrimSpace(cells[1]), "`")
		if _, dup := rows[name]; dup {
			t.Errorf("connectors guide lists %q twice", name)
		}
		rows[name] = strings.TrimSpace(cells[2])
	}
	for _, d := range core.ConnectorCatalog {
		label, ok := rows[d.Name]
		if !ok {
			t.Errorf("connector %q is in core.ConnectorCatalog but has no row in AGENT_GUIDES/connectors.md", d.Name)
			continue
		}
		if label != d.Label {
			t.Errorf("connector %q: AGENT_GUIDES/connectors.md says label %q, core.ConnectorCatalog says %q", d.Name, label, d.Label)
		}
		delete(rows, d.Name)
	}
	for name := range rows {
		t.Errorf("AGENT_GUIDES/connectors.md lists %q, which is not in core.ConnectorCatalog", name)
	}
}
