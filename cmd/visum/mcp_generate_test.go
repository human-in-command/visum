package main

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

// historicTools are the tools `visum mcp` listed before they were generated: scripts call them by these names.
var historicTools = []string{
	"agenda_block_remove", "agenda_create", "agenda_delete", "agenda_list", "agenda_meeting", "agenda_modify",
	"agenda_reply", "auto_suspend", "brief", "follow_list", "follow_priority", "follow_set", "mail_create",
	"mail_forward", "mail_reply", "mail_search", "message_show", "preflight_confirm", "preflight_open", "propose",
	"react", "search", "send", "space_list", "state", "to_handle", "wakeup_show", "welcome",
}

// leavesThatAreNotTools are the leaves flagged out. A leaf that joins them is a decision, written here.
var leavesThatAreNotTools = []string{
	"client-key create", "client-key list", "client-key revoke", "client-key role", "client-key scope", "connection", "demo", "help", "mcp",
	"serve", "watch",
}

func toolNames(specs []mcpToolSpec) []string {
	names := make([]string, len(specs))
	for i, spec := range specs {
		names[i] = spec.name
	}
	return names
}

func TestEveryLeafNotFlaggedOutIsATool(t *testing.T) {
	listed := toolNames(mcpToolSpecs(mcpListing{console: true, all: true}))
	var out []string
	for _, d := range commandTable() {
		if d.mcp == mcpNever {
			out = append(out, d.path)
			if slices.Contains(listed, d.toolName()) {
				t.Errorf("%s is flagged out and listed", d.path)
			}
		} else if !slices.Contains(listed, d.toolName()) {
			t.Errorf("%s: no tool %s", d.path, d.toolName())
		}
	}
	slices.Sort(out)
	if !slices.Equal(out, leavesThatAreNotTools) {
		t.Errorf("flagged out:\n got %q\nwant %q", out, leavesThatAreNotTools)
	}
	if len(listed)+len(out) != len(commandTable()) {
		t.Errorf("%d tools and %d leaves flagged out, %d leaves", len(listed), len(out), len(commandTable()))
	}
}

// The default list is short: the tools that existed before the list was generated, and message_claim.
func TestTheShortListIsTheHistoricToolsAndMessageClaim(t *testing.T) {
	want := append(slices.Clone(historicTools), "message_claim")
	slices.Sort(want)
	got := toolNames(mcpToolSpecs(mcpListing{}))
	slices.Sort(got)
	if len(want) != 29 || !slices.Equal(got, want) {
		t.Errorf("short list:\n got %q\nwant %q", got, want)
	}
}

// Without the console role, the only governance tools are the three that were tools before roles (#800), in both
// lists.
func TestGovernanceIsNotListedWithoutTheConsoleRole(t *testing.T) {
	for _, listing := range []mcpListing{{}, {all: true}} {
		var governance []string
		for _, spec := range mcpToolSpecs(listing) {
			if d, ok := commandOf(spec.catalogueKey); ok && d.effect == effectGovernance {
				governance = append(governance, spec.name)
			}
		}
		slices.Sort(governance)
		if want := []string{"auto_suspend", "follow_priority", "follow_set"}; !slices.Equal(governance, want) {
			t.Errorf("%+v: governance tools listed: got %q, want %q", listing, governance, want)
		}
	}
}

// Every tool has a schema a client accepts, and every argument it declares reaches the parser of its command as what
// it is: no unknown token, no value left out, every positional in place.
func TestEveryToolCallReadsBackThroughTheParser(t *testing.T) {
	cat, err := loadHelpCatalogue()
	if err != nil {
		t.Fatal(err)
	}
	tr, err := core.NewTranslator(core.DefaultLanguage)
	if err != nil {
		t.Fatal(err)
	}
	tools, err := compileMCPTools(cat, tr, mcpListing{console: true, all: true})
	if err != nil {
		t.Fatal(err)
	}
	valid := regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,64}$`)
	for _, tool := range tools {
		if !valid.MatchString(tool.spec.name) || tool.description == "" {
			t.Errorf("%s: invalid name or no description", tool.spec.name)
		}
		if len(tool.byName) != len(tool.options)+len(tool.positionals) {
			t.Errorf("%s: two arguments share a property name", tool.spec.name)
		}
		args := map[string]any{}
		for name, prop := range tool.byName {
			if !valid.MatchString(name) {
				t.Errorf("%s: invalid property name %q", tool.spec.name, name)
			}
			args[name] = sampleValue(prop)
		}
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		argv, err := buildToolArgv(tool, "", "", raw)
		if err != nil {
			t.Errorf("%s: %v", tool.spec.name, err)
			continue
		}
		decl, ok := leafCommandDecl(tool.spec.catalogueKey)
		if !ok {
			t.Fatalf("%s: no declaration", tool.spec.name)
		}
		read := parseCommandArgs(argv[1+len(tool.spec.command):], globalOpts{}, decl)
		if len(read.unknown) > 0 || read.missingOpt != "" || read.errReason != "" ||
			len(read.positionals) != len(tool.positionals) {
			t.Errorf("%s: %s reads unknown %q, missing %q, refusal %q, %d positionals of %d", tool.spec.name,
				strings.Join(argv, " "), read.unknown, read.missingOpt, read.errReason, len(read.positionals),
				len(tool.positionals))
		}
	}
}

// sampleValue is one acceptable value of a property; "1" also reads as a number where the parser converts a text.
func sampleValue(prop mcpCompiledProp) any {
	text := "1"
	if len(prop.choices) > 0 {
		text = prop.choices[0]
	}
	switch prop.kind {
	case propBool:
		return true
	case propInt:
		return 1
	case propStringArray:
		return []string{text}
	case propIntArray:
		return []int{1}
	case propString:
	}
	return text
}
