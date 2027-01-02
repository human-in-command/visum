//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestSealedTableStatementsMaterializesPseudoChannelsOnce(t *testing.T) {
	stmts := sealedTableStatements()
	pseudo := stmts[len(stmts)-1]
	for _, want := range []string{
		"WITH pc AS MATERIALIZED (SELECT c.id, c.ref_externe FROM (SELECT 1 FROM temp." + reachSealedTable + " LIMIT 1) g CROSS JOIN main.canal c",
		"WHERE c.ref_externe LIKE '" + core.NewChatRefPrefix + "%' OR c.ref_externe LIKE '" + core.NewGroupRefPrefix + "%')",
		"INSERT OR IGNORE INTO temp." + reachSealedMemberTable + " (canal_id, le) SELECT c.id, s.le FROM temp." + reachSealedTable + " s CROSS JOIN pc c ON ",
		"c.ref_externe='" + core.NewChatRefPrefix + "'||s.id",
		"c.ref_externe LIKE '" + core.NewGroupRefPrefix + "%' AND instr(','||substr(c.ref_externe,length('" + core.NewGroupRefPrefix + "')+1)||',', ','||s.id||',')>0",
	} {
		if !strings.Contains(pseudo, want) {
			t.Errorf("missing %q in pseudo statement:\n%s", want, pseudo)
		}
	}
}
