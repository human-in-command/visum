package internal_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The literals kept are the ones the owner decided to leave (#830).
func TestRuleLiteralsAreKeys(t *testing.T) {
	kept := map[string]bool{"mail": true, "pre-flight": true, "[notification] mode": true}
	literal := regexp.MustCompile(`(?:\bRule:\s*|\brule\s*:?=\s*)"([^"]*)"`)
	settingLiteral := regexp.MustCompile(`"(reglage [^"]*)"`)
	root := moduleRoot(t)
	for _, rel := range goFiles(t, root) {
		if !strings.HasPrefix(rel, "internal/core/") || strings.HasSuffix(rel, "_test.go") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range literal.FindAllStringSubmatch(string(data), -1) {
			if !kept[m[1]] {
				t.Errorf("%s: rule label %q is a literal, want a rule_label locale key", rel, m[1])
			}
		}
		// A label passed as an argument (capRefusal) is not a Rule; a setting name written as a literal is.
		for _, m := range settingLiteral.FindAllStringSubmatch(string(data), -1) {
			t.Errorf("%s: setting label %q is a literal, want a rule_label locale key", rel, m[1])
		}
	}
}
