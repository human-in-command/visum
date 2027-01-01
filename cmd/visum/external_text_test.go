package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestExternalTextSentenceIsWhereAnAgentStarts(t *testing.T) {
	flat := func(text string) string { return strings.Join(strings.Fields(text), " ") }
	for lang, tr := range helpPageTranslators(t) {
		sentence := tr.T(externalTextKey)
		if !strings.Contains(flat(renderRoleHelp(tr)), sentence) {
			t.Errorf("%s: help role misses %q", lang, sentence)
		}
		if !strings.Contains(strings.Join(welcomeRoleLines("Alex", tr)[:4], "\n"), sentence) {
			t.Errorf("%s: welcome --short misses %q", lang, sentence)
		}
	}
	skill, err := os.ReadFile(filepath.Join("..", "..", "skills", "visum", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	sentence := mustCmdTranslator(t, core.LangEnglish).T(externalTextKey)
	if !strings.Contains(string(skill), sentence[1:]) {
		t.Errorf("the skill misses %q", sentence)
	}
}
