// The guides' presets (#810) are read from both languages, so the English and French texts cannot drift.
// Each one is checked against the core validation, with no database.
package internal_test

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

var followPresetGuides = []string{"docs/guides/ASSISTANT.md", "docs/fr/ASSISTANT.fr.md"}

var followPresetPattern = regexp.MustCompile("`(\\{\"when\":[^`]*\\})`")

func followPresetsIn(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(moduleRoot(t), path))
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, match := range followPresetPattern.FindAllStringSubmatch(string(raw), -1) {
		found = append(found, match[1])
	}
	return found
}

func TestFollowPresetsAreTheSameInBothGuidesAndValid(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	// The presets name no person, group or conversation: nothing to resolve.
	resolve := func(core.FollowFact, core.FollowRuleRef) (int64, error) {
		return 0, errors.New("a preset names a row")
	}
	var reference []string
	for _, path := range followPresetGuides {
		presets := followPresetsIn(t, path)
		if len(presets) != 3 {
			t.Fatalf("%s: %d presets, want 3", path, len(presets))
		}
		for _, text := range presets {
			rule, err := core.ParseFollowRule(text, resolve, tr)
			if err == nil {
				err = core.ValidateFollowConditionRule(rule, core.FollowRuleContext{}, tr)
			}
			if err != nil {
				t.Errorf("%s: preset %s: %v", path, text, err)
			}
		}
		sorted := slices.Clone(presets)
		slices.Sort(sorted)
		if reference == nil {
			reference = sorted
		} else if !slices.Equal(reference, sorted) {
			t.Fatalf("%s differs from the English guide:\n%s\n%s", path, strings.Join(reference, "\n"), strings.Join(sorted, "\n"))
		}
	}
}
