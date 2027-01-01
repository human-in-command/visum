package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/platform"
)

func TestUnmigratedConfigAnswer(t *testing.T) {
	t.Setenv(core.EnvVisumLang, "")
	t.Setenv(core.EnvAssistantLang, "")
	migration, err := core.PlanConfigMigration([]byte("[espace.marker]\nactif = 1\n"))
	if err != nil {
		t.Fatal(err)
	}
	refusal := &core.ConfigUnmigratedError{Path: "/marker/assistant.ini", Migration: migration}
	for _, served := range []bool{false, true} {
		tr, err := core.NewTranslator(core.DefaultLanguage)
		if err != nil {
			t.Fatal(err)
		}
		tr.Prog = "visum"
		failure := configLoadFailure(refusal, served, tr)
		if failure.Exit() != exitUsage || failure.Fix != "visum config migrate" {
			t.Errorf("served %v: exit %d, fix %q", served, failure.Exit(), failure.Fix)
		}
		if named := strings.Contains(failure.Reason, "marker"); named == served {
			t.Errorf("served %v: reason %q", served, failure.Reason)
		}
	}
	tr, _ := core.NewTranslator(core.DefaultLanguage)
	if failure := configLoadFailure(errors.New("/marker/line"), true, tr); strings.Contains(failure.Reason, "marker") {
		t.Errorf("a served call names no path nor line: %q", failure.Reason)
	}
}

func TestUnmigratedConfigAnswerStaysShort(t *testing.T) {
	t.Setenv(core.EnvVisumLang, "")
	t.Setenv(core.EnvAssistantLang, "")
	changes := func(n int) []core.ConfigChange {
		out := make([]core.ConfigChange, n)
		for i := range out {
			out[i] = core.ConfigChange{Kind: core.ConfigSectionChange, Old: fmt.Sprintf("old%d", i+1), New: "new"}
		}
		return out
	}
	conflict := []core.ConfigConflict{{Old: "first", New: "second"}}
	for name, c := range map[string]struct {
		migration core.ConfigMigration
		want      string
	}{
		"none": {core.ConfigMigration{}, "(0 to change, only after the owner's yes): "},
		"five": {core.ConfigMigration{Changes: changes(5)},
			"(5 to change, only after the owner's yes): old1 -> new; old2 -> new; old3 -> new; old4 -> new; old5 -> new"},
		"six": {core.ConfigMigration{Changes: changes(6)},
			"(6 to change, only after the owner's yes): old1 -> new; old2 -> new; old3 -> new; old4 -> new; old5 -> new; and 1 more"},
		"a conflict leads": {core.ConfigMigration{Changes: changes(6), Conflicts: conflict},
			"(7 to change, only after the owner's yes): first / second; old1 -> new; old2 -> new; old3 -> new; old4 -> new; and 2 more"},
	} {
		tr, err := core.NewTranslator(core.DefaultLanguage)
		if err != nil {
			t.Fatal(err)
		}
		failure := configLoadFailure(&core.ConfigUnmigratedError{Migration: c.migration}, false, tr)
		if !strings.HasSuffix(failure.Reason, c.want) {
			t.Errorf("%s: %q", name, failure.Reason)
		}
	}
}

func TestMCPRefusesAnUnmigratedConfigOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "assistant.ini")
	if err := os.WriteFile(path, []byte("[espace.marker]\nactif = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(platform.ConfEnvVar, path)
	t.Setenv(core.EnvVisumLang, "")
	t.Setenv(core.EnvAssistantLang, "")
	t.Setenv(envSocket, "")
	t.Setenv(envServedBySocket, "")
	for _, argv := range [][]string{{"mcp"}, {"--json", "mcp"}} {
		var out, errs strings.Builder
		code := runMCP(argv, scan(argv), "visum", &out, &errs)
		told, silent := errs.String(), out.String()
		if wantsJSON(argv) {
			told, silent = silent, told
		}
		if code != exitUsage || silent != "" || strings.Count(told, "config_invalid") != 1 ||
			!strings.Contains(told, "visum config migrate") || strings.Contains(told, "retry later") {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", argv, code, out.String(), errs.String())
		}
	}
}

func TestServedConfigErrorOfAValueNamesNoPathNorValue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "marker-dir.ini")
	t.Setenv(platform.ConfEnvVar, path)
	t.Setenv(core.EnvVisumLang, "")
	t.Setenv(core.EnvAssistantLang, "")
	for name, content := range map[string]string{
		"syntax":   "marker-line\n",
		"timezone": "[general]\ntimezone = Nowhere/marker-line\n",
		"language": "[general]\nlanguage = marker-line\n",
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, served := range []string{"", "1"} {
			t.Setenv(envServedBySocket, served)
			var out, errs strings.Builder
			_, code, ok := loadRuntime("visum", "etat", []string{"--json", "state"}, true, &out, &errs)
			answer := out.String() + errs.String()
			told := strings.Contains(answer, "marker-line") || strings.Contains(answer, "marker-dir")
			if ok || code != exitUsage || told == (served == "1") || !strings.Contains(answer, `"config_invalid"`) {
				t.Errorf("%s, served %q: exit %d, %s", name, served, code, answer)
			}
		}
	}
}
