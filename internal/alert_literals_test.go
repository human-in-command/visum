package internal_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// literalAlertCode matches an alert code written as a literal in an emitter: `list.add("code",` or a PreflightAlert
// literal whose Code is a string. Every emitted alert must use a constant of internal/core/alert_codes.go, so that the
// catalogue sees it (locales/alerts.json).
var literalAlertCode = regexp.MustCompile(`list\.add\("|PreflightAlert\{\{?\s*Code:\s*"`)

// TestAlertEmittersUseConstants walks the production sources of internal/ and cmd/visum and refuses a literal alert code
// in an emitter. The constants of alert_codes.go are the only way to name one. Reads the source, not the database.
func TestAlertEmittersUseConstants(t *testing.T) {
	for _, root := range []string{"core", "../cmd/visum"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, loc := range literalAlertCode.FindAllIndex(data, -1) {
				line := 1 + strings.Count(string(data[:loc[0]]), "\n")
				t.Errorf("%s:%d: alert code written as a literal, use a constant of internal/core/alert_codes.go", path, line)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
