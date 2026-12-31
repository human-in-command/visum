package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/platform"
	"github.com/human-in-command/visum/internal/store"
)

// These open no data of the owner, and `client-key wake` is refused to every key before the roles (visum#433).
var roleExemptLeaves = []string{"client-key wake", "config migrate", "demo", "help", "mcp", "serve"}

func leavesOfClass(class core.CommandClass) []string {
	out := []string{}
	for _, d := range commandTable() {
		if d.class == class {
			out = append(out, d.path)
		}
	}
	slices.Sort(out)
	return out
}

func roleCheck(t *testing.T, role, leaf string) error {
	t.Helper()
	rt := runtimeConfig{tr: bootstrapTranslator(func(string) string { return "en" }, "visum"), prog: "visum"}
	return checkClientKeyRole(rt, &store.ClientKeyRecord{ID: 7, Label: "agent", Role: role}, leaf)
}

func TestConsoleAndKeyLeavesAreClosedLists(t *testing.T) {
	if got := strings.Join(leavesOfClass(core.ClassConsole), ", "); got != "client-key wake, config migrate, demo, mcp, serve" {
		t.Errorf("console leaves: %s", got)
	}
	want := "client-key caps, client-key create, client-key list, client-key revoke, client-key role, client-key scope, " +
		"client-key subscribe, client-key unsubscribe"
	if got := strings.Join(leavesOfClass(core.ClassKeyAdmin), ", "); got != want {
		t.Errorf("key administration leaves: %s", got)
	}
}

// Every existing key migrates to `owner` and must lose nothing: all it could call before the roles,
// but the key management, which the socket refused then.
func TestOwnerAllowsEveryLeafAKeyCouldCall(t *testing.T) {
	for _, d := range commandTable() {
		if slices.Contains(roleExemptLeaves, d.path) || d.class == core.ClassKeyAdmin {
			continue
		}
		if err := roleCheck(t, core.RoleOwner, d.path); err != nil {
			t.Errorf("owner on %s: %v", d.path, err)
		}
	}
}

func TestEveryLeafThatLeavesTheMachineNeedsASender(t *testing.T) {
	// `propose` puts a text before the owner and sends nothing to anyone else; `auto suspend` only stops.
	lower := []string{"propose"}
	for _, d := range commandTable() {
		if d.effect == effectExternal && !slices.Contains(lower, d.path) && d.class < core.ClassSend {
			t.Errorf("%s writes outside and has a class below send", d.path)
		}
		if d.class == core.ClassRead && d.effect != effectRead &&
			d.path != "attachment list" && d.path != "attachment read" {
			t.Errorf("%s writes and a reader may run it", d.path)
		}
	}
}

func TestRoleWitnessLeaves(t *testing.T) {
	for _, c := range []struct {
		role, leaf string
		allowed    bool
	}{
		{core.RoleReader, "message show", true},
		{core.RoleReader, "to-handle", true},
		{core.RoleReader, "propose", false},
		{core.RoleReader, "note add", false},
		{core.RoleDrafter, "propose", true},
		{core.RoleDrafter, "proposal show", true},
		{core.RoleDrafter, "case open", true},
		{core.RoleDrafter, "proposal decide", false},
		{core.RoleDrafter, "send", false},
		{core.RoleDrafter, "preflight open", false},
		{core.RoleDrafter, "person alias", false},
		{core.RoleSender, "send", true},
		{core.RoleSender, "proposal decide", true},
		{core.RoleSender, "rule add", false},
		{core.RoleSender, "mandate set", false},
		{core.RoleSender, "setting set", false},
		{core.RoleSender, "auto resume", false},
		{core.RoleSender, "person merge", false},
		{core.RoleSender, "group member", false},
		{core.RoleSender, "follow set", false},
		{core.RoleOwner, "proposal decide", true},
		{core.RoleOwner, "client-key role", false},
		{core.RoleOwner, "client-key create", false},
		{core.RoleOwner, "client-key list", false},
		{core.RoleAdmin, "client-key role", true},
		{core.RoleOwner, "client-key caps", false},
		{core.RoleAdmin, "client-key caps", true},
		{core.RoleReader, "auto suspend", false},
		{core.RoleDrafter, "auto suspend", true},
		{core.RoleAdmin, "client-key create", true},
		{core.RoleAdmin, "send", true},
		{"", "state", false},
		{"root", "state", false},
		{core.RoleAdmin, "", false},
		{core.RoleAdmin, "no such leaf", false},
	} {
		err := roleCheck(t, c.role, c.leaf)
		if c.allowed != (err == nil) {
			t.Errorf("role %q on %q: %v, allowed want %v", c.role, c.leaf, err, c.allowed)
		}
	}
}

// A key's wake command is a program Visum runs: no key writes it, `admin` included, nor any socket call,
// and the refusal names no role that would do (visum#433).
func TestConsoleLeafIsRefusedToEveryKeyAndTheSocket(t *testing.T) {
	rt := runtimeConfig{tr: bootstrapTranslator(func(string) string { return "en" }, "visum"), prog: "visum"}
	for _, c := range []struct {
		leaf, presented string
		served, refused bool
	}{
		{"client-key wake", "", false, false},
		{"client-key wake", "vk_admin", false, true},
		{"client-key wake", "", true, true},
		{"client-key wake", "vk_admin", true, true},
		{"client-key subscribe", "vk_admin", true, false},
	} {
		err := refuseOutsideConsole(rt, c.leaf, c.presented, c.served)
		if (err != nil) != c.refused {
			t.Errorf("%+v: %v", c, err)
		}
		if err != nil && nativeFailure(err).Block().Code != core.CodeConsoleOnly {
			t.Errorf("%+v: code %s", c, nativeFailure(err).Block().Code)
		}
	}
}

func TestRoleRefusalNamesTheRoleNeeded(t *testing.T) {
	err := roleCheck(t, core.RoleReader, "propose")
	failure := nativeFailure(err)
	if failure.Block().Code != core.CodeRoleRefused || failure.Exit() != core.ExitGuardrail {
		t.Errorf("code %q exit %d", failure.Block().Code, failure.Exit())
	}
	block := failure.Block()
	if block.Fix == nil || !strings.Contains(block.Reason, "drafter") ||
		!strings.Contains(*block.Fix, "ask the owner to run `visum propose`") {
		t.Errorf("reason %q fix %v", block.Reason, block.Fix)
	}
	if !isRoleRefusal(err) || confWarningsAfterGate([]string{"w"}, err) != nil {
		t.Error("a role refusal tells no configuration warning")
	}
}

// Two leaves must not share an internal name: the gate finds the class by it.
func TestEveryInternalNameFindsItsOwnLeaf(t *testing.T) {
	for _, d := range commandTable() {
		if got := catalogueLeafOf(d.internalName()); got != d.path {
			t.Errorf("%s: its internal name %q finds %q", d.path, d.internalName(), got)
		}
	}
}

func TestRoleAgainstTheStrongerForms(t *testing.T) {
	rt := runtimeConfig{tr: bootstrapTranslator(func(string) string { return "en" }, "visum"), prog: "visum"}
	for _, c := range []struct {
		leaf, form string
		allowed    []bool // reader, drafter, sender, owner, admin
	}{
		{"search", "state", []bool{true, true, true, true, true}},
		{"search", "a plain query", []bool{true, true, true, true, true}},
		{"search", "index", []bool{false, true, true, true, true}},
		{"search", "install", []bool{false, false, false, true, true}},
		{"agenda list", "--read-source", []bool{false, true, true, true, true}},
		{"agenda decisions", "--event", []bool{false, true, true, true, true}},
	} {
		for i, role := range core.ClientRoles {
			err := checkClientKeyForm(rt, &store.ClientKeyRecord{ID: 7, Label: "agent", Role: role}, c.leaf, c.form)
			if c.allowed[i] != (err == nil) {
				t.Errorf("role %q on %s %s: %v, allowed want %v", role, c.leaf, c.form, err, c.allowed[i])
			}
			if err != nil && !strings.Contains(err.Error(), c.leaf+" "+c.form) {
				t.Errorf("the refusal names %s %s: %v", c.leaf, c.form, err)
			}
		}
	}
	if err := checkClientKeyForm(rt, nil, "search", "install"); err != nil {
		t.Errorf("no key asked (open mode): %v", err)
	}
}

func TestStrongerFormsAreAboveTheirLeaf(t *testing.T) {
	for _, d := range commandTable() {
		for form, class := range d.forms {
			if class <= d.class {
				t.Errorf("%s %s: not above the class of the leaf", d.path, form)
			}
		}
	}
	search, _ := commandOf("search")
	for sub := range searchSubcommands {
		if _, stronger := search.forms[sub]; stronger == (sub == "state") {
			t.Errorf("search %s: stronger form %v", sub, stronger)
		}
	}
}

func TestConfigMigrateIsRefusedToEveryKeyAndTheSocket(t *testing.T) {
	t.Setenv(platform.ConfEnvVar, t.TempDir()+"/assistant.ini")
	for _, c := range []struct{ key, env, served string }{
		{key: "vk_owner"}, {env: "vk_owner"}, {served: "1"},
	} {
		t.Setenv(envClientKey, c.env)
		t.Setenv(envServedBySocket, c.served)
		argv := []string{"--json", "config", "migrate", "--write"}
		if c.key != "" {
			argv = append(argv, "--client-key", c.key)
		}
		var out, errs strings.Builder
		code := runConfigMigrate(argv, request{index: 1}, "visum", &out, &errs)
		if code != core.ExitGuardrail || !strings.Contains(out.String(), `"console_only"`) ||
			!strings.Contains(out.String(), "config migrate rewrites") {
			t.Errorf("%+v: exit %d, %s%s", c, code, out.String(), errs.String())
		}
	}
}
