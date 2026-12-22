package main

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

// helpPageTranslators are the translators of the two languages every page is written in.
func helpPageTranslators(t *testing.T) map[string]*core.Translator {
	t.Helper()
	out := map[string]*core.Translator{}
	for _, lang := range []string{"en", "fr"} {
		tr, err := core.NewTranslator(lang)
		if err != nil {
			t.Fatal(err)
		}
		out[lang] = tr
	}
	return out
}

// numberedKeys are prefix.1 … prefix.n.
func numberedKeys(prefix string, n int) []string {
	keys := make([]string, n)
	for i := range keys {
		keys[i] = prefix + strconv.Itoa(i+1)
	}
	return keys
}

// helpPageKeys are the locale keys each page of the binary reads, by topic.
func helpPageKeys() map[string][]string {
	return map[string][]string{
		"role":  prosePageKeys("role", roleSections),
		"write": prosePageKeys("write", writeSections),
		"errors": {"help.errors.title", "help.errors.intro", "help.errors.exits_title", "help.errors.exit_ok",
			"help.errors.exit_crash", "help.errors.fix", "help.errors.more"},
		"json": append([]string{"help.json.title", "help.json.intro", "help.json.success", "help.json.refusal",
			"help.json.failure", "help.json.rules_title", "help.json.more"}, numberedKeys("help.json.rule.", jsonHelpRules)...),
		"mcp": append([]string{"help.mcp.title", "help.mcp.intro", "help.mcp.config_title", "help.mcp.tools_title",
			"help.mcp.cli_only"}, numberedKeys("help.mcp.item.", mcpHelpItems)...),
		"wake": {"help.wake.title", "help.wake.intro", "help.wake.config_title", "help.wake.lines", "help.wake.detach",
			"help.wake.one_at_a_time", "help.wake.waiting", "help.wake.try", "help.wake.agent"},
	}
}

// TestHelpPagesAreWrittenInBothLanguages: every key a page reads, and every topic summary, is written in English and
// in French, so no page falls back to another language or to a key name.
func TestHelpPagesAreWrittenInBothLanguages(t *testing.T) {
	for lang, tr := range helpPageTranslators(t) {
		texts, ok := tr.Catalog(lang)
		if !ok {
			t.Fatalf("%s: no catalogue", lang)
		}
		for topic, keys := range helpPageKeys() {
			for _, key := range append(keys, helpTopics()[topic].summaryKey) {
				if strings.TrimSpace(texts[key]) == "" {
					t.Errorf("%s: %s misses %q", lang, topic, key)
				}
			}
		}
	}
	for topic := range helpTopics() {
		if _, listed := helpPageKeys()[topic]; !listed && topic != "bridge" {
			t.Errorf("topic %s has no key list in this test", topic)
		}
	}
}

// isSampleLine says whether a line belongs to a JSON or configuration sample, which is never wrapped.
func isSampleLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	return strings.HasPrefix(trimmed, `"`) || strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "}") ||
		strings.HasPrefix(trimmed, "[") || strings.HasPrefix(trimmed, "]") || strings.HasPrefix(trimmed, "stdin:") ||
		strings.HasPrefix(trimmed, "stdout:")
}

// TestHelpPagesRenderWithinTheWidth renders every topic in both languages: no text key is shown as is, the program
// name is filled in, and no line but a sample runs past the help width.
func TestHelpPagesRenderWithinTheWidth(t *testing.T) {
	for lang, tr := range helpPageTranslators(t) {
		tr.Prog = "visum"
		for _, topic := range helpTopicNames() {
			page := helpTopics()[topic].render(tr)
			if !strings.HasPrefix(page, "visum help "+topic) {
				t.Errorf("%s %s: the page does not open on its name: %q", lang, topic, strings.SplitN(page, "\n", 2)[0])
			}
			for _, line := range strings.Split(page, "\n") {
				if strings.HasPrefix(strings.TrimSpace(line), "help.") || strings.Contains(line, "{prog}") {
					t.Errorf("%s %s: a text key or a placeholder is shown as is: %q", lang, topic, line)
				}
				if len([]rune(line)) > helpWidth+8 && !isSampleLine(line) {
					t.Errorf("%s %s: line over the width: %q", lang, topic, line)
				}
			}
		}
		if list := renderHelpTopics(tr); !strings.Contains(list, "role") || !strings.Contains(list, "errors") {
			t.Errorf("%s: the topic list misses a page: %q", lang, list)
		}
	}
}

// TestErrorsHelpListsTheWholeCatalogue: every family and every public code of the catalogue is on the page.
func TestErrorsHelpListsTheWholeCatalogue(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	page := renderErrorsHelp(tr)
	codes := core.ErrorCatalogue()
	for _, family := range codes.Families {
		if !strings.Contains(page, family.Name+" (exit "+strconv.Itoa(family.Exit)+")") {
			t.Errorf("the page misses the family %s", family.Name)
		}
	}
	for _, code := range codes.Codes {
		if !strings.Contains(page, "- "+code.Public+": ") {
			t.Errorf("the page misses the code %s", code.Public)
		}
	}
}

// TestJSONHelpSamplesAreTheEnvelopes: the three samples are JSON, with the keys and codes the page describes.
func TestJSONHelpSamplesAreTheEnvelopes(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	keysOf := func(text string) (map[string]any, []string) {
		var obj map[string]any
		if err := json.Unmarshal([]byte(text), &obj); err != nil {
			t.Fatalf("sample %q is not JSON: %v", text, err)
		}
		keys := []string{}
		for _, line := range strings.Split(text, "\n") {
			if strings.HasPrefix(line, ` "`) {
				keys = append(keys, strings.SplitN(strings.TrimSpace(line), `"`, 3)[1])
			}
		}
		return obj, keys
	}
	success, refusal, failure := jsonHelpSamples(tr)
	if _, keys := keysOf(success); !reflect.DeepEqual(keys, []string{"ok", "command", "local_time", "data", "warnings"}) {
		t.Errorf("success keys: %v", keys)
	}
	obj, keys := keysOf(refusal)
	if !reflect.DeepEqual(keys, []string{"ok", "command", "local_time", "error", "refusal", "refusals"}) {
		t.Errorf("refusal keys: %v", keys)
	}
	if block, _ := obj["error"].(map[string]any); block["code"] != "proposal_missing" || block["exit"] != float64(3) {
		t.Errorf("refusal error: %v", block)
	}
	obj, keys = keysOf(failure)
	if !reflect.DeepEqual(keys, []string{"ok", "command", "error"}) {
		t.Errorf("failure keys: %v", keys)
	}
	if block, _ := obj["error"].(map[string]any); block["code"] != "message_not_found" || block["exit"] != float64(5) {
		t.Errorf("failure error: %v", block)
	}
}

// TestMCPHelpIsTheServedCatalogue: the configuration block runs `visum mcp`, and every tool the server registers is
// on the page with its command.
func TestMCPHelpIsTheServedCatalogue(t *testing.T) {
	var conf struct {
		MCPServers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(mcpClientConfigExample), &conf); err != nil {
		t.Fatal(err)
	}
	if server := conf.MCPServers["visum"]; server.Command != "visum" || !reflect.DeepEqual(server.Args, []string{"mcp"}) {
		t.Errorf("the sample does not run visum mcp: %+v", server)
	}
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	tr.Prog = "visum"
	page := renderMCPHelp(tr)
	for _, spec := range mcpToolSpecs(mcpListing{}) {
		if !strings.Contains(page, spec.name) || !strings.Contains(page, "visum "+strings.Join(spec.command, " ")) {
			t.Errorf("the page misses the tool %s", spec.name)
		}
	}
}

// TestWelcomeRolePointsToTheBinaryManual: the role lines send the agent to the help pages, never to a link.
func TestWelcomeRolePointsToTheBinaryManual(t *testing.T) {
	for lang, tr := range helpPageTranslators(t) {
		tr.Prog = "visum"
		role := strings.Join(welcomeRoleLines("Owner", tr), "\n")
		for _, topic := range []string{"role", "write", "errors", "json", "mcp", "bridge"} {
			if !strings.Contains(role, "visum help "+topic) {
				t.Errorf("%s: the role lines do not cite visum help %s", lang, topic)
			}
		}
		if strings.Contains(role, "://") || strings.Contains(role, ".md") {
			t.Errorf("%s: the role lines cite a document: %q", lang, role)
		}
	}
}
