package store

import (
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

// The trust level the collection writes is opened by its reason, written out in the query: a translation retouched
// alone would hide every new person from a key with a reach.
func TestElementRowsNameTheReasonTheCollectionWrites(t *testing.T) {
	for _, lang := range []string{"en", "fr"} {
		tr, err := core.NewTranslator(lang)
		if err != nil {
			t.Fatal(err)
		}
		reason := tr.T("msg.collecte.created_unknown_author")
		if !strings.Contains(elementRows[elementTrust], "'"+strings.ReplaceAll(reason, "'", "''")+"'") {
			t.Errorf("%s: the trust query does not name %q", lang, reason)
		}
	}
}
