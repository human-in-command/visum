package main

import (
	"errors"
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
		if failure.Exit() != exitUsage || failure.Fix != "visum config migrate --write" {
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
