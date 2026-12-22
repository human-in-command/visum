package main

import (
	"reflect"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/notifier"
	"github.com/human-in-command/visum/internal/core"
)

// wakeConf is a configuration holding the given `key = value` lines in [notification].
func wakeConf(t *testing.T, lines ...string) *core.INIFile {
	t.Helper()
	f := core.NewINI()
	for _, line := range lines {
		key, value, found := strings.Cut(line, " = ")
		if !found {
			continue
		}
		if err := f.Set("notification", key, value); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

// TestWakeHelpLinesAreReadByTheWakeCommand: every line of the page parses, the wake line last.
func TestWakeHelpLinesAreReadByTheWakeCommand(t *testing.T) {
	for lang, tr := range helpPageTranslators(t) {
		for _, line := range wakeCommandLines {
			argv, err := notifier.WakeArgv(wakeConf(t, line), core.WakeTestLine, tr)
			if err != nil || len(argv) < 2 || argv[len(argv)-1] != core.WakeTestLine {
				t.Errorf("%s: %q = %q, %v", lang, line, argv, err)
			}
		}
		page := renderWakeHelp(tr)
		for _, want := range []string{"detach = 1", "visum wakeup test --dry-run", "visum welcome --short",
			"visum wakeup show N --json"} {
			if !strings.Contains(page, want) {
				t.Errorf("%s: the page does not cite %q", lang, want)
			}
		}
		if strings.Contains(page, "help.wake.") {
			t.Errorf("%s: a key has no text", lang)
		}
	}
}

// TestWakeupTestPlanMatchesWakeArgv: the dry run shows the argument list a real wake-up runs, the line last.
func TestWakeupTestPlanMatchesWakeArgv(t *testing.T) {
	tr := helpPageTranslators(t)["en"]
	conf := wakeConf(t, "mode = command", `commande_reveil = my-agent --flag "two words; $x"`)
	plan, err := planWakeupTest(conf, nil, tr)
	if err != nil {
		t.Fatal(err)
	}
	want, err := notifier.WakeArgv(conf, core.WakeTestLine, tr)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(plan.argv, want) ||
		!reflect.DeepEqual(want, []string{"my-agent", "--flag", "two words; $x", core.WakeTestLine}) {
		t.Errorf("plan argv = %q, wake argv = %q", plan.argv, want)
	}
	if _, err := planWakeupTest(wakeConf(t, "mode = command"), nil, tr); err == nil ||
		!strings.Contains(err.Error(), "commande_reveil") {
		t.Errorf("missing command = %v", err)
	}
}

// TestWakeupTestTriesTheCommandWhateverTheMode: none or a wrong mode only warns.
func TestWakeupTestTriesTheCommandWhateverTheMode(t *testing.T) {
	tr := helpPageTranslators(t)["en"]
	for _, mode := range []string{"none", "nonsense"} {
		plan, err := planWakeupTest(wakeConf(t, "mode = "+mode, "commande_reveil = my-agent"), nil, tr)
		if err != nil || len(plan.argv) != 2 || len(plan.warnings) != 1 {
			t.Errorf("mode %s: %+v, %v", mode, plan, err)
		}
	}
}
