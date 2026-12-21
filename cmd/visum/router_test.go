// Tests of the shared command-line reading: the global options after the command, the value options
// of the native commands, and the Python interpreter resolution.
package main

import (
	"testing"
)

func TestParseLeafReadsGlobalsAfterTheCommand(t *testing.T) {
	before, invalid := parseBeforeGlobals([]string{"--json", "--db", "before.db", "--as", "owner"}, 5)
	if invalid != "" || !before.json || before.db != "before.db" || before.actor != "titulaire" {
		t.Fatalf("before globals: %+v invalid %q", before, invalid)
	}
	parsed := parseLeaf([]string{"--db", "after.db", "--as=code", "--json", "name", "value"},
		before, leafSpec{allowSpace: true})
	if parsed.globals.db != "after.db" || parsed.globals.actor != "code" || !parsed.globals.json {
		t.Errorf("after globals win: %+v", parsed.globals)
	}
	if len(parsed.positionals) != 2 || parsed.positionals[0] != "name" {
		t.Errorf("positionals: %v", parsed.positionals)
	}
}

func TestParseLeafValueOptionsAreConsumed(t *testing.T) {
	parsed := parseLeaf([]string{"--dir", "somewhere", "--force"},
		globalOpts{actor: "assistant"}, leafSpec{allowDir: true, allowForce: true})
	if parsed.missingOpt != "" || parsed.dir != "somewhere" || !parsed.dirSet || !parsed.force {
		t.Errorf("demo options: %+v", parsed)
	}
	if len(parsed.positionals) != 0 {
		t.Errorf("the dir value was taken as a positional: %v", parsed.positionals)
	}
	parsed = parseLeaf([]string{"--space"}, globalOpts{actor: "assistant"},
		leafSpec{allowSpace: true})
	if parsed.missingOpt != "--space" {
		t.Errorf("missing space value: %+v", parsed)
	}
	parsed = parseLeaf([]string{"--space", "--json"}, globalOpts{actor: "assistant"},
		leafSpec{allowSpace: true})
	if parsed.missingOpt != "--space" {
		t.Errorf("an option is not a value: %+v", parsed)
	}
}

func TestClientKeyReadBeforeAndAfterTheCommand(t *testing.T) {
	r := scan([]string{"--client-key", "vk_key", "state"})
	if r.command != "state" || r.missing != "" {
		t.Errorf("scan: the key value was taken for the command: %+v", r)
	}
	before, invalid := parseBeforeGlobals([]string{"--client-key=vk_key", "--json"}, 2)
	if invalid != "" || before.clientKey != "vk_key" || !before.json {
		t.Errorf("before globals: %+v", before)
	}
	parsed := parseLeaf([]string{"--client-key", "vk_after", "name"}, before, leafSpec{})
	if parsed.globals.clientKey != "vk_after" {
		t.Errorf("parseLeaf after the command: %+v", parsed.globals)
	}
	if parsed.missingOpt != "" {
		t.Errorf("the key was read as a missing option: %+v", parsed)
	}
	parsed = parseLeaf([]string{"--client-key"}, before, leafSpec{})
	if parsed.missingOpt != "--client-key" {
		t.Errorf("a key without a value: %+v", parsed)
	}
}

func TestClientKeyReadByTheGroupAndDeclarativeParsers(t *testing.T) {
	group := readGroupVerb([]string{"--client-key=vk_group", "create", "--label", "one"},
		globalOpts{actor: "assistant"})
	if group.globals.clientKey != "vk_group" || group.verb != "create" || group.missingOpt != "" {
		t.Errorf("readGroupVerb: %+v", group)
	}
	group = readGroupVerb([]string{"--client-key", "vk_group2", "list"}, globalOpts{actor: "assistant"})
	if group.globals.clientKey != "vk_group2" || group.verb != "list" {
		t.Errorf("readGroupVerb, spaced form: %+v", group)
	}
	values := parseCommandArgs([]string{"--client-key", "vk_leaf"}, globalOpts{actor: "assistant"}, commandDecl{})
	if values.globals.clientKey != "vk_leaf" || values.missingOpt != "" {
		t.Errorf("parseCommandArgs: %+v", values.globals)
	}
	values = parseCommandArgs([]string{"--client-key=vk_leaf"}, globalOpts{actor: "assistant"}, commandDecl{})
	if values.globals.clientKey != "vk_leaf" {
		t.Errorf("parseCommandArgs, inline form: %+v", values.globals)
	}
	values = parseCommandArgs([]string{"--client-key"}, globalOpts{actor: "assistant"}, commandDecl{})
	if values.missingOpt != "--client-key" {
		t.Errorf("a key without a value: %+v", values)
	}
	if !isSettingGlobal("--client-key", nil, 0) || !isSettingGlobal("--client-key=x", nil, 0) {
		t.Errorf("isSettingGlobal refuses the client-key option")
	}
	globals := globalOpts{actor: "assistant"}
	applySettingGlobal(&globals, "--client-key", "vk_setting")
	if globals.clientKey != "vk_setting" {
		t.Errorf("applySettingGlobal: %+v", globals)
	}
}
